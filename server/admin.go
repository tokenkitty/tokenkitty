package server

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/tokenkitty/tokenkitty/pricing"
	"github.com/tokenkitty/tokenkitty/server/internal/auth"
	"github.com/tokenkitty/tokenkitty/server/internal/config"
	"github.com/tokenkitty/tokenkitty/server/internal/store"
)

const adminUsage = `Manage enrollment codes and devices. Uses the same environment as the server.

Usage:
  tokenkitty-server admin create-enroll-code [--uses 1] [--expires 7d] [--label text]
      Create a code that lets collectors enroll. --uses 0 means unlimited until it expires.
  tokenkitty-server admin list-devices
  tokenkitty-server admin revoke-device <device-id>
`

func admin(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprint(stdout, adminUsage)
		return 0
	}
	cmds := map[string]func(context.Context, *store.Store, []string, io.Writer) error{
		"create-enroll-code": createEnrollCode,
		"list-devices":       listDevices,
		"revoke-device":      revokeDevice,
	}
	cmd, ok := cmds[args[0]]
	if !ok {
		fmt.Fprintf(stderr, "tokenkitty-server admin: unknown command %q\n\n%s", args[0], adminUsage)
		return 2
	}

	s, closeDB, err := openStore(ctx, getenv)
	if err != nil {
		fmt.Fprintln(stderr, "tokenkitty-server admin:", err)
		return 1
	}
	defer closeDB()
	if err := cmd(ctx, s, args[1:], stdout); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintf(stderr, "tokenkitty-server admin %s: %v\n", args[0], err)
		return 1
	}
	return 0
}

// openStore connects, migrates and finds the organization, like the server does at startup.
func openStore(ctx context.Context, getenv func(string) string) (*store.Store, func(), error) {
	cfg, err := config.Load(getenv)
	if err != nil {
		return nil, nil, fmt.Errorf("invalid configuration:\n%w", err)
	}
	connectCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	db, err := store.Open(connectCtx, cfg.DatabaseURL)
	if err != nil {
		return nil, nil, err
	}
	if err := store.MigrateUp(cfg.DatabaseURL); err != nil {
		db.Close()
		return nil, nil, err
	}
	org, _, err := store.EnsureOrg(ctx, db, cfg.OrgName, cfg.ReportingTZ)
	if err != nil {
		db.Close()
		return nil, nil, err
	}
	return store.New(db, org.ID, pricing.Default()), db.Close, nil
}

func createEnrollCode(ctx context.Context, s *store.Store, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("create-enroll-code", flag.ContinueOnError)
	fs.SetOutput(out)
	uses := fs.Int("uses", 1, "how many devices may enroll with it; 0 means unlimited until it expires")
	expires := fs.String("expires", "7d", "lifetime: Nd (days) or Nh (hours)")
	label := fs.String("label", "", "a note to recognize the code later, e.g. \"laptop rollout\"")
	if err := fs.Parse(args); err != nil {
		return err
	}
	ttl, err := parseLifetime(*expires)
	if err != nil {
		return err
	}
	if *uses < 0 {
		return errors.New("--uses cannot be negative")
	}

	code := auth.NewEnrollCode()
	c, err := s.CreateEnrollCode(ctx, auth.Hash(code), *label, *uses, ttl)
	if err != nil {
		return err
	}
	usesText := strconv.Itoa(*uses) + " device(s)"
	if *uses == 0 {
		usesText = "unlimited devices"
	}
	fmt.Fprintf(out, "Enrollment code: %s\n\nValid for %s until %s. It is shown only once; store it safely.\n"+
		"Enroll a machine with:\n  tokenkitty enroll --server <server URL> --code %s --email <their email>\n",
		code, usesText, c.ExpiresAt.Format(time.RFC3339), code)
	return nil
}

func listDevices(ctx context.Context, s *store.Store, _ []string, out io.Writer) error {
	devices, err := s.ListDevices(ctx)
	if err != nil {
		return err
	}
	if len(devices) == 0 {
		fmt.Fprintln(out, "No devices enrolled yet.")
		return nil
	}
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "DEVICE ID\tEMAIL\tOS\tENROLLED\tLAST SEEN\tSTATUS")
	for _, d := range devices {
		last, status := "never", "active"
		if d.LastSeenAt != nil {
			last = d.LastSeenAt.UTC().Format(time.DateTime)
		}
		if d.RevokedAt != nil {
			status = "revoked"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", d.ID, d.Email, d.OS, d.EnrolledAt.UTC().Format(time.DateTime), last, status)
	}
	return tw.Flush()
}

func revokeDevice(ctx context.Context, s *store.Store, args []string, out io.Writer) error {
	if len(args) != 1 {
		return errors.New("usage: tokenkitty-server admin revoke-device <device-id>")
	}
	if err := s.RevokeDevice(ctx, args[0]); errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("no active device %s", args[0])
	} else if err != nil {
		return err
	}
	fmt.Fprintf(out, "Revoked device %s. Its token no longer works.\n", args[0])
	return nil
}

// parseLifetime reads "7d" or "12h".
func parseLifetime(s string) (time.Duration, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if len(s) >= 2 {
		if n, err := strconv.Atoi(s[:len(s)-1]); err == nil && n > 0 && n <= 3650 {
			switch s[len(s)-1] {
			case 'd':
				return time.Duration(n) * 24 * time.Hour, nil
			case 'h':
				return time.Duration(n) * time.Hour, nil
			}
		}
	}
	return 0, fmt.Errorf("invalid --expires %q: use Nd or Nh, e.g. 7d", s)
}
