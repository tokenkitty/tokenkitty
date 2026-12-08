package api

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/tokenkitty/tokenkitty/pkg/event"
	"github.com/tokenkitty/tokenkitty/server/internal/store"
)

// IngestStore stores events sent by collectors.
type IngestStore interface {
	Ingest(ctx context.Context, d store.Device, events []event.UsageEvent) (store.IngestResult, error)
}

const (
	maxIngestBody     = 2 << 20  // bytes on the wire
	maxIngestUnzipped = 16 << 20 // bytes after gzip, so a small zip bomb cannot exhaust memory
	maxIngestEvents   = 1000
)

type rejected struct {
	Index  int    `json:"index"`
	Reason string `json:"reason"`
}

type ingestResponse struct {
	Accepted   int        `json:"accepted"`
	Duplicates int        `json:"duplicates"`
	Rejected   []rejected `json:"rejected"`
}

func ingestHandler(o Options) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body := io.Reader(http.MaxBytesReader(w, r.Body, maxIngestBody))
		if strings.EqualFold(r.Header.Get("Content-Encoding"), "gzip") {
			zr, err := gzip.NewReader(body)
			if err != nil {
				writeError(w, http.StatusBadRequest, "invalid_gzip", "request body is not valid gzip")
				return
			}
			defer func() { _ = zr.Close() }()
			body = &limitedReader{r: zr, left: maxIngestUnzipped}
		}

		var envelope struct {
			Events []json.RawMessage `json:"events"`
		}
		dec := json.NewDecoder(body)
		dec.DisallowUnknownFields()
		err := dec.Decode(&envelope)
		if err == nil && dec.More() {
			err = errors.New("unexpected data after the JSON object")
		}
		if err != nil {
			var tooBig *http.MaxBytesError
			switch m := unknownFn.FindStringSubmatch(err.Error()); {
			case errors.As(err, &tooBig) || errors.Is(err, errUnzippedTooLarge):
				writeError(w, http.StatusRequestEntityTooLarge, "too_large", "request body is too large")
			case m != nil:
				writeFieldError(w, m[1], "unknown field")
			default:
				writeError(w, http.StatusBadRequest, "invalid_json", `request body must be a JSON object like {"events": [...]}`)
			}
			return
		}
		if len(envelope.Events) > maxIngestEvents {
			writeError(w, http.StatusRequestEntityTooLarge, "too_large", fmt.Sprintf("at most %d events per request", maxIngestEvents))
			return
		}

		resp := ingestResponse{Rejected: []rejected{}}
		valid := make([]event.UsageEvent, 0, len(envelope.Events))
		for i, raw := range envelope.Events {
			e, err := event.Decode(raw)
			if m := unknownFn.FindStringSubmatch(errString(err)); m != nil {
				// a field outside the schema is the privacy guard: refuse the whole request
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{
					"code":    "invalid_field",
					"message": fmt.Sprintf("unknown field %q in events[%d]", m[1], i),
					"details": map[string]any{"field": m[1], "index": i},
				}})
				return
			}
			if err != nil {
				resp.Rejected = append(resp.Rejected, rejected{Index: i, Reason: rejectReason(err)})
				continue
			}
			if e.Origin != event.OriginLocal {
				resp.Rejected = append(resp.Rejected, rejected{Index: i, Reason: "origin: only local events can be sent; api events are imported by the server"})
				continue
			}
			// raw events this old are deleted, so storing it could count it twice (D65)
			if o.RawRetention > 0 && e.OccurredAt.Before(time.Now().Add(-o.RawRetention)) {
				resp.Rejected = append(resp.Rejected, rejected{Index: i, Reason: fmt.Sprintf("occurred_at: older than the %d days of raw usage this server keeps", int(o.RawRetention.Hours()/24))})
				continue
			}
			valid = append(valid, e)
		}

		res, err := o.Ingest.Ingest(r.Context(), deviceFrom(r.Context()), valid)
		if err != nil {
			o.Logger.Error("ingest failed", "err", err)
			writeError(w, http.StatusInternalServerError, "internal", "ingest failed; retry the same batch")
			return
		}
		resp.Accepted, resp.Duplicates = res.Accepted, res.Duplicates
		writeJSON(w, http.StatusOK, resp)
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// rejectReason describes why an event was rejected without echoing its content.
func rejectReason(err error) string {
	var fe *event.FieldError
	if errors.As(err, &fe) {
		return fe.Error()
	}
	var syntax *json.SyntaxError
	var typeErr *json.UnmarshalTypeError
	switch {
	case errors.As(err, &syntax):
		return "not valid JSON"
	case errors.As(err, &typeErr):
		return typeErr.Field + ": wrong type"
	default:
		return "invalid event"
	}
}

var errUnzippedTooLarge = errors.New("unzipped body is too large")

// limitedReader fails, instead of silently stopping, once more than left bytes are read.
type limitedReader struct {
	r    io.Reader
	left int64
}

func (l *limitedReader) Read(p []byte) (int, error) {
	if l.left <= 0 {
		return 0, errUnzippedTooLarge
	}
	if int64(len(p)) > l.left {
		p = p[:l.left]
	}
	n, err := l.r.Read(p)
	l.left -= int64(n)
	return n, err
}
