// Command tokenkitty is the collector that reads local AI coding agent usage.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/tokenkitty/tokenkitty/collector"
	"github.com/tokenkitty/tokenkitty/collector/report"
	"github.com/tokenkitty/tokenkitty/collector/sources"
	"github.com/tokenkitty/tokenkitty/internal/buildinfo"
	"github.com/tokenkitty/tokenkitty/pricing"
)

const usage = `tokenkitty reads the usage that AI coding agents record on this machine.

Usage:
  tokenkitty local [--since 7d] [--pricing file]   print a usage and cost report, offline
  tokenkitty enroll --server URL --code CODE --email EMAIL [--no-service]
                                                    connect this machine to a Tokenkitty server and
                                                    start sending usage in the background
  tokenkitty scan [--since 30d] [--dry-run] [--rescan]
                                                    read new usage and send it once
  tokenkitty daemon [--interval 10m]                scan and send on a timer
  tokenkitty status [--offline]                     show the server, last sync, queue and sources
  tokenkitty install-service                        run the daemon in the background at login
  tokenkitty uninstall-service                      stop and remove the background service
  tokenkitty version                                print the version
`

// deps are the parts of the outside world a command may use, so tests can replace them.
type deps struct {
	env       sources.Env
	now       func() time.Time
	loc       *time.Location
	configDir string                 // os.UserConfigDir()
	hostname  func() (string, error) // os.Hostname
	// installService sets up the background service and says what it did. nil
	// (tests) skips it, so tests never touch the machine's login items.
	installService func(d deps) (string, error)
	stdout         io.Writer
	stderr         io.Writer
}

func main() {
	home, err := os.UserHomeDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, "tokenkitty: cannot find the home directory:", err)
		os.Exit(1)
	}
	configDir, err := os.UserConfigDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, "tokenkitty: cannot find the config directory:", err)
		os.Exit(1)
	}
	d := deps{
		env:            sources.Env{Home: home, Getenv: os.Getenv},
		now:            time.Now,
		loc:            time.Local,
		configDir:      configDir,
		hostname:       os.Hostname,
		installService: installService,
		stdout:         os.Stdout,
		stderr:         os.Stderr,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], d)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, d deps) int {
	if len(args) == 0 {
		fmt.Fprint(d.stderr, usage)
		return 2
	}
	switch args[0] {
	case "version", "--version", "-version":
		fmt.Fprintln(d.stdout, buildinfo.String("tokenkitty"))
		return 0
	case "local":
		if err := runLocal(ctx, args[1:], d); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return 0
			}
			fmt.Fprintln(d.stderr, "tokenkitty local:", err)
			return 1
		}
		return 0
	case "enroll":
		if err := runEnroll(ctx, args[1:], d); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return 0
			}
			fmt.Fprintln(d.stderr, "tokenkitty enroll:", err)
			return 1
		}
		return 0
	case "scan", "daemon", "status", "install-service", "uninstall-service":
		cmds := map[string]func(context.Context, []string, deps) error{
			"scan": runScan, "daemon": runDaemon, "status": runStatus,
			"install-service": runInstallService, "uninstall-service": runUninstallService,
		}
		if err := cmds[args[0]](ctx, args[1:], d); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return 0
			}
			fmt.Fprintf(d.stderr, "tokenkitty %s: %v\n", args[0], err)
			return 1
		}
		return 0
	case "help", "-h", "--help":
		fmt.Fprint(d.stdout, usage)
		return 0
	default:
		fmt.Fprintf(d.stderr, "tokenkitty: unknown command %q\n\n%s", args[0], usage)
		return 2
	}
}

func runLocal(ctx context.Context, args []string, d deps) error {
	fs := flag.NewFlagSet("local", flag.ContinueOnError)
	fs.SetOutput(d.stderr)
	sinceFlag := fs.String("since", "7d", "how far back to report: Nd (days, including today), Nh (hours) or a date YYYY-MM-DD")
	pricingFile := fs.String("pricing", "", "price table to use instead of the built-in one")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}

	since, err := parseSince(*sinceFlag, d.now(), d.loc)
	if err != nil {
		return err
	}
	table := pricing.Default()
	if *pricingFile != "" {
		data, err := os.ReadFile(*pricingFile)
		if err != nil {
			return fmt.Errorf("read price table: %w", err)
		}
		if table, err = pricing.Parse(data); err != nil {
			return err
		}
	}

	events, err := collector.Collect(ctx, d.env, collector.Sources(buildinfo.Version), since)
	if err != nil {
		return err
	}
	fmt.Fprintf(d.stdout, "Usage since %s\n\n", since.In(d.loc).Format("2006-01-02 15:04 MST"))
	return report.Build(events, table, d.loc).Render(d.stdout)
}

// parseSince turns "7d", "24h" or "2026-11-01" into a start time. "Nd" means the
// last N calendar days including today, starting at local midnight.
func parseSince(s string, now time.Time, loc *time.Location) (time.Time, error) {
	now = now.In(loc)
	if t, err := time.ParseInLocation(time.DateOnly, s, loc); err == nil {
		return t, nil
	}
	if len(s) >= 2 {
		n, err := strconv.Atoi(s[:len(s)-1])
		if err == nil && n > 0 {
			switch strings.ToLower(s[len(s)-1:]) {
			case "d":
				y, m, day := now.Date()
				return time.Date(y, m, day-(n-1), 0, 0, 0, 0, loc), nil
			case "h":
				return now.Add(-time.Duration(n) * time.Hour), nil
			}
		}
	}
	return time.Time{}, fmt.Errorf("invalid --since %q: use Nd, Nh or YYYY-MM-DD", s)
}
