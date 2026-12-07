package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/tokenkitty/tokenkitty/collector/service"
)

func runInstallService(_ context.Context, args []string, d deps) error {
	if len(args) > 0 {
		return fmt.Errorf("unexpected argument %q", args[0])
	}
	if _, err := loadConfig(d); err != nil {
		return err
	}
	msg, err := installService(d)
	if err != nil {
		return err
	}
	fmt.Fprintln(d.stdout, msg)
	fmt.Fprintln(d.stdout, "Check it with: tokenkitty status")
	return nil
}

// installService runs the daemon in the background at login: a Scheduled Task
// on Windows, a launchd agent on macOS, a systemd user unit on Linux.
func installService(d deps) (string, error) {
	exe, err := service.Executable()
	if err != nil {
		return "", err
	}
	cacheDir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	logFile := filepath.Join(cacheDir, "tokenkitty", "collector.log")
	return service.Install(service.Spec{
		Exe:     exe,
		Args:    []string{"daemon", "--log-file", logFile},
		LogFile: logFile,
		Home:    d.env.Home,
	})
}

func runUninstallService(_ context.Context, args []string, d deps) error {
	if len(args) > 0 {
		return errors.New("uninstall-service takes no arguments")
	}
	msg, err := service.Uninstall(d.env.Home)
	if err != nil {
		return err
	}
	fmt.Fprintln(d.stdout, msg)
	return nil
}
