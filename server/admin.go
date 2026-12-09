package server

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/tokenkitty/tokenkitty/pricing"
	"github.com/tokenkitty/tokenkitty/server/internal/auth"
	"github.com/tokenkitty/tokenkitty/server/internal/config"
	"github.com/tokenkitty/tokenkitty/server/internal/demo"
	"github.com/tokenkitty/tokenkitty/server/internal/store"
)

const adminUsage = `Manage enrollment codes, devices and dashboard users. Uses the same environment as the server.

Usage:
  tokenkitty-server admin create-enroll-code [--uses 1] [--expires 7d] [--label text]
      Create a code that lets collectors enroll. --uses 0 means unlimited until it expires.
  tokenkitty-server admin list-devices
  tokenkitty-server admin revoke-device <device-id>
  tokenkitty-server admin create-user --email <email> [--role viewer] [--sso | --password-stdin]
      Create a dashboard account and print its password. Roles: admin, viewer, self.
      With --sso it has no password and signs in through the identity provider.
      With --password-stdin it uses the password read from standard input and prints nothing secret.
  tokenkitty-server admin reset-password --email <email>
      Set a new password, print it, and sign the account out everywhere.
  tokenkitty-server admin list-users
  tokenkitty-server admin seed-demo --yes [--days 60] [--seed 1]
      Fill an EMPTY database with invented usage for a made-up company, to try the dashboard.
      It refuses a database that already has people, teams or devices.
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
		"create-user":        createUser,
		"reset-password":     resetPassword,
		"list-users":         listUsers,
		"seed-demo":          seedDemo,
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

// adminStdin is where --password-stdin reads from; tests replace it.
var adminStdin io.Reader = os.Stdin

// readPassword reads one line from r, without its line ending, and checks it
// against the password policy.
func readPassword(r io.Reader) (string, error) {
	line, err := bufio.NewReader(io.LimitReader(r, 1024)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("read the password: %w", err)
	}
	pw := strings.TrimRight(line, "\r\n")
	if pw == "" {
		return "", errors.New("--password-stdin needs a password on standard input")
	}
	if err := auth.CheckPasswordPolicy(pw); err != nil {
		return "", err
	}
	return pw, nil
}

func createUser(ctx context.Context, s *store.Store, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("create-user", flag.ContinueOnError)
	fs.SetOutput(out)
	email := fs.String("email", "", "the account's email address (required)")
	role := fs.String("role", store.RoleViewer, "admin (everything), viewer (all reports) or self (only their own usage)")
	sso := fs.Bool("sso", false, "no password: the account signs in only through the identity provider (OIDC)")
	fromStdin := fs.Bool("password-stdin", false, "read the password from standard input instead of generating one")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *sso && *fromStdin {
		return errors.New("--sso creates an account without a password: use it without --password-stdin")
	}
	addr, err := adminEmail(*email)
	if err != nil {
		return err
	}
	if !store.ValidRole(*role) {
		return fmt.Errorf("invalid --role %q: use admin, viewer or self", *role)
	}
	pw, hash := "", ""
	switch {
	case *fromStdin:
		if pw, err = readPassword(adminStdin); err != nil {
			return err
		}
		hash = auth.HashPassword(pw)
	case !*sso:
		pw = auth.NewPassword()
		hash = auth.HashPassword(pw)
	}
	if _, err := s.CreateUser(ctx, addr, *role, hash); errors.Is(err, store.ErrExists) {
		return fmt.Errorf("an account for %s already exists; use reset-password to give it a new password", addr)
	} else if err != nil {
		return err
	}
	if *sso {
		fmt.Fprintf(out, "Created %s account %s without a password.\nIt signs in through the identity provider, with the same verified email.\n", *role, addr)
		return nil
	}
	if *fromStdin {
		fmt.Fprintf(out, "Created %s account %s with the password you gave.\n", *role, addr) // never echoed
		return nil
	}
	fmt.Fprintf(out, "Created %s account %s.\nPassword: %s\n\nIt is shown only once; pass it on safely.\n", *role, addr, pw)
	return nil
}

func resetPassword(ctx context.Context, s *store.Store, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("reset-password", flag.ContinueOnError)
	fs.SetOutput(out)
	email := fs.String("email", "", "the account's email address (required)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	addr, err := adminEmail(*email)
	if err != nil {
		return err
	}
	pw := auth.NewPassword()
	if err := s.SetPassword(ctx, addr, auth.HashPassword(pw)); errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("no account for %s", addr)
	} else if err != nil {
		return err
	}
	fmt.Fprintf(out, "New password for %s: %s\n\nIt is shown only once. The account was signed out everywhere.\n", addr, pw)
	return nil
}

func listUsers(ctx context.Context, s *store.Store, _ []string, out io.Writer) error {
	users, err := s.ListUsers(ctx)
	if err != nil {
		return err
	}
	if len(users) == 0 {
		fmt.Fprintln(out, "No dashboard accounts yet. Create one with: tokenkitty-server admin create-user --email <email> --role admin")
		return nil
	}
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "EMAIL\tROLE\tLINKED PERSON")
	for _, u := range users {
		linked := "no"
		if u.PersonID != "" {
			linked = "yes"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\n", u.Email, u.Role, linked)
	}
	return tw.Flush()
}

// adminEmail checks and lowercases an --email value.
func adminEmail(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return "", errors.New("--email is required")
	}
	if local, domain, ok := strings.Cut(s, "@"); !ok || local == "" || !strings.Contains(domain, ".") || strings.ContainsAny(s, " \t\r\n") {
		return "", fmt.Errorf("--email %q is not an email address", s)
	}
	return s, nil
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

func seedDemo(ctx context.Context, s *store.Store, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("seed-demo", flag.ContinueOnError)
	fs.SetOutput(out)
	days := fs.Int("days", 60, "how many days of usage to generate")
	seed := fs.Uint64("seed", 1, "random seed; the same seed on the same day gives the same data")
	yes := fs.Bool("yes", false, "confirm that this database may be filled with invented data")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if !*yes {
		return errors.New("this fills the database with INVENTED data for a made-up company (12 developers, 3 teams, vendor usage, budgets); " +
			"it refuses a database that already has people, teams or devices. Pass --yes to go ahead")
	}
	if *days < 7 || *days > 365 {
		return errors.New("--days must be from 7 to 365")
	}
	sum, err := demo.Seed(ctx, s, demo.Options{Days: *days, Seed: *seed, Out: out})
	if errors.Is(err, demo.ErrNotEmpty) {
		return fmt.Errorf("%w; use a fresh database to try the demo", err)
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "\nDemo data is ready: %d teams, %d people, %d devices, %d local events, %d vendor rows, %d merged pull requests, %d budgets.\n",
		sum.Teams, sum.People, sum.Devices, sum.LocalEvents, sum.ImportedEvents, sum.PullRequests, sum.Budgets)
	fmt.Fprintf(out, "One session cost about $%s and breaks the runaway rule ($%s); its alert appears after the server's next alert check.\n",
		sum.RunawaySessionUSD, demo.RunawayRuleUSD)
	fmt.Fprintln(out, "All of it is invented. Sign in to the dashboard to look around.")
	return nil
}
