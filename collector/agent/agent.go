// Package agent scans local usage into the offline buffer and sends it to the
// server. `tokenkitty scan` runs it once; `tokenkitty daemon` runs it on a timer.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"time"

	"github.com/tokenkitty/tokenkitty/collector/client"
	"github.com/tokenkitty/tokenkitty/collector/sources"
	"github.com/tokenkitty/tokenkitty/collector/state"
)

// BatchSize is the most events sent in one request (the server's limit).
const BatchSize = 1000

// ErrRevoked means the server no longer accepts this device's token.
var ErrRevoked = errors.New("the server rejected this device's token (revoked?); run `tokenkitty enroll --force` to enroll again")

// Agent moves usage from local sources to the server.
type Agent struct {
	Sources []sources.Source
	Env     sources.Env
	State   *state.DB
	Client  *client.Client // nil when not enrolled (scan only)
	Log     *slog.Logger
	Now     func() time.Time
	// Rescan reads every file from the start instead of from its saved
	// cursor, so events already sent are sent again with what the collector
	// knows now (such as a plan). The server merges them; nothing is counted twice.
	Rescan bool
}

// ScanResult counts what a scan found.
type ScanResult struct {
	Files   int
	Events  int
	Dropped int // oldest queued events dropped because the buffer was full
	Errors  int
}

// Scan reads new usage from every source into the buffer. Events that
// occurred before since are skipped (their lines still count as read).
func (a *Agent) Scan(ctx context.Context, since time.Time) (ScanResult, error) {
	var res ScanResult
	for _, src := range a.Sources {
		files, err := src.Detect(a.Env)
		if err != nil {
			res.Errors++
			a.Log.Warn("detect failed", "source", src.Name(), "err", err)
			_ = a.State.RecordScan(ctx, src.Name(), 0, err, a.Now())
			continue
		}
		var lastErr error
		for _, f := range files {
			if err := ctx.Err(); err != nil {
				return res, err
			}
			n, dropped, err := a.scanFile(ctx, src, f, since)
			res.Events += n
			res.Dropped += dropped
			if err != nil {
				res.Errors++
				lastErr = err
				a.Log.Warn("read failed", "source", src.Name(), "err", err)
			}
		}
		res.Files += len(files)
		if err := a.State.RecordScan(ctx, src.Name(), len(files), lastErr, a.Now()); err != nil {
			return res, err
		}
	}
	if res.Dropped > 0 {
		a.Log.Warn("offline buffer full; dropped the oldest events", "dropped", res.Dropped)
	}
	return res, nil
}

func (a *Agent) scanFile(ctx context.Context, src sources.Source, path string, since time.Time) (events, dropped int, err error) {
	cur, err := a.State.Cursor(ctx, src.Name(), path)
	if err != nil {
		return 0, 0, err
	}
	if a.Rescan {
		cur = sources.Cursor{}
	}
	evs, next, err := src.Read(ctx, path, cur)
	if err != nil {
		return 0, 0, err
	}
	if next == cur && !a.Rescan {
		return 0, 0, nil
	}
	kept := evs[:0]
	for _, e := range evs {
		if !e.OccurredAt.Before(since) {
			kept = append(kept, e)
		}
	}
	dropped, err = a.State.Commit(ctx, src.Name(), path, next, kept, a.Now())
	return len(kept), dropped, err
}

// DryRun prints, one JSON object per line, the events the next scan would
// send, without changing any state.
func (a *Agent) DryRun(ctx context.Context, since time.Time, w io.Writer) (int, error) {
	enc := json.NewEncoder(w)
	n := 0
	for _, src := range a.Sources {
		files, err := src.Detect(a.Env)
		if err != nil {
			return n, err
		}
		for _, f := range files {
			cur, err := a.State.Cursor(ctx, src.Name(), f)
			if err != nil {
				return n, err
			}
			evs, _, err := src.Read(ctx, f, cur)
			if err != nil {
				return n, err
			}
			for _, e := range evs {
				if e.OccurredAt.Before(since) {
					continue
				}
				if err := enc.Encode(e); err != nil {
					return n, err
				}
				n++
			}
		}
	}
	return n, nil
}

// FlushResult counts what a flush sent.
type FlushResult struct {
	Accepted   int
	Duplicates int
	Rejected   int // events the server refused individually
	Discarded  int // events in batches the server refused as a whole
}

// Flush sends buffered events, oldest first, until the buffer is empty or a
// request fails. Sent events leave the buffer only after the server confirms.
func (a *Agent) Flush(ctx context.Context) (FlushResult, error) {
	var res FlushResult
	if a.Client == nil {
		return res, errors.New("not enrolled")
	}
	for {
		queued, err := a.State.Pending(ctx, BatchSize)
		if err != nil || len(queued) == 0 {
			return res, err
		}
		payloads := make([]json.RawMessage, len(queued))
		ids := make([]int64, len(queued))
		for i, q := range queued {
			payloads[i], ids[i] = q.Payload, q.ID
		}

		out, err := a.Client.SendEvents(ctx, payloads)
		var apiErr *client.APIError
		switch {
		case err == nil:
			res.Accepted += out.Accepted
			res.Duplicates += out.Duplicates
			res.Rejected += len(out.Rejected)
			for _, r := range out.Rejected {
				a.Log.Warn("server rejected an event", "reason", r.Reason)
			}
		case errors.As(err, &apiErr) && apiErr.Status == http.StatusUnauthorized:
			return res, ErrRevoked
		case errors.As(err, &apiErr) && (apiErr.Status == http.StatusBadRequest || apiErr.Status == http.StatusRequestEntityTooLarge):
			// the server will never accept this batch; keeping it would block the queue forever
			res.Discarded += len(queued)
			a.Log.Error("server refused a batch; discarding it", "events", len(queued), "err", err)
		default:
			return res, fmt.Errorf("send events: %w", err)
		}
		if err := a.State.Remove(ctx, ids); err != nil {
			return res, err
		}
	}
}

// Sync flushes if the backoff allows it and records the outcome. force
// ignores the backoff (an explicit `tokenkitty scan`).
func (a *Agent) Sync(ctx context.Context, force bool) (FlushResult, error) {
	st, err := a.State.LoadSync(ctx)
	if err != nil {
		return FlushResult{}, err
	}
	now := a.Now()
	if !force && now.Before(st.NextAttemptAt) {
		return FlushResult{}, nil
	}
	res, flushErr := a.Flush(ctx)
	st.LastAttemptAt = now
	st.Sent += int64(res.Accepted + res.Duplicates)
	st.Dropped += int64(res.Discarded)
	if flushErr != nil {
		st.Failures++
		st.LastError = flushErr.Error()
		st.NextAttemptAt = now.Add(Backoff(st.Failures))
	} else {
		st.Failures, st.LastError, st.NextAttemptAt = 0, "", time.Time{}
		st.LastSuccessAt = now
	}
	if err := a.State.SaveSync(ctx, st); err != nil {
		return res, err
	}
	return res, flushErr
}

// Backoff is the wait after the nth consecutive failure: 30s doubling up to
// 30 minutes, with up to 20% random jitter so many machines don't retry in step.
func Backoff(failures int) time.Duration {
	d := 30 * time.Second
	for i := 1; i < failures && d < 30*time.Minute; i++ {
		d *= 2
	}
	d = min(d, 30*time.Minute)
	jitter := time.Duration(rand.Int64N(int64(d) / 5)) // #nosec G404 -- jitter, not security
	return d - d/10 + jitter
}
