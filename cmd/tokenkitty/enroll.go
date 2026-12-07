package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"runtime"
	"strings"

	"github.com/tokenkitty/tokenkitty/collector/client"
	"github.com/tokenkitty/tokenkitty/collector/config"
	"github.com/tokenkitty/tokenkitty/internal/buildinfo"
)

func runEnroll(ctx context.Context, args []string, d deps) error {
	flags := flag.NewFlagSet("enroll", flag.ContinueOnError)
	flags.SetOutput(d.stderr)
	server := flags.String("server", "", "the Tokenkitty server URL, e.g. https://tokenkitty.example.com")
	code := flags.String("code", "", "the enrollment code from your admin")
	email := flags.String("email", "", "your work email; usage from this machine is attributed to it")
	force := flags.Bool("force", false, "enroll again even if this machine is already enrolled")
	noService := flags.Bool("no-service", false, "only enroll; do not start sending usage in the background")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	if *server == "" || *code == "" || *email == "" {
		return errors.New("--server, --code and --email are all required")
	}

	baseURL, insecure, err := client.NormalizeServerURL(*server)
	if err != nil {
		return err
	}
	if insecure {
		fmt.Fprintln(d.stderr, "warning: the server URL uses plain http, so your device token travels unencrypted. Use https outside a test setup.")
	}

	path := config.Path(d.configDir)
	if existing, err := config.Load(path); err == nil && !*force {
		return fmt.Errorf("this machine is already enrolled with %s as device %s; use --force to enroll again", existing.Server, existing.DeviceID)
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) && !*force {
		return err
	}

	res, err := client.New(baseURL, "").Enroll(ctx, client.EnrollRequest{
		EnrollCode:       *code,
		Email:            *email,
		HostnameHash:     hostnameHash(d.hostname),
		OS:               runtime.GOOS,
		CollectorVersion: buildinfo.Version,
	})
	if err != nil {
		return err
	}
	if err := config.Save(path, config.Config{Server: baseURL, DeviceID: res.DeviceID, DeviceToken: res.DeviceToken}); err != nil {
		return err
	}
	if _, err := client.New(baseURL, res.DeviceToken).WhoAmI(ctx); err != nil {
		return fmt.Errorf("enrolled, but the server did not accept the new token: %w", err)
	}

	fmt.Fprintf(d.stdout, "Enrolled this machine with %s as device %s.\nSettings saved to %s\n", baseURL, res.DeviceID, path)
	if *noService || d.installService == nil {
		fmt.Fprintln(d.stdout, "Start sending usage in the background with: tokenkitty install-service")
		return nil
	}
	// the enrollment stands even if the service cannot be set up
	msg, err := d.installService(d)
	if err != nil {
		fmt.Fprintf(d.stderr, "warning: enrolled, but the background service could not be set up: %v\nTry again with: tokenkitty install-service\n", err)
		return nil
	}
	fmt.Fprintln(d.stdout, msg)
	fmt.Fprintln(d.stdout, "Usage is now sent every few minutes. Check it with: tokenkitty status")
	return nil
}

// hostnameHash identifies the machine to the server without revealing its name.
// It returns "" if the hostname is unknown.
func hostnameHash(hostname func() (string, error)) string {
	name, err := hostname()
	if err != nil || strings.TrimSpace(name) == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("tokenkitty-hostname:" + strings.ToLower(strings.TrimSpace(name))))
	return hex.EncodeToString(sum[:])
}
