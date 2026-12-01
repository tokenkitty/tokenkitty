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
	exe, err := service.Executable()
	if err != nil {
		return err
	}
	cacheDir, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	logFile := filepath.Join(cacheDir, "tokenkitty", "collector.log")
	msg, err := service.Install(service.Spec{
		Exe:     exe,
		Args:    []string{"daemon", "--log-file", logFile},
		LogFile: logFile,
		Home:    d.env.Home,
	})
	if err != nil {
		return err
	}
	fmt.Fprintln(d.stdout, msg)
	fmt.Fprintln(d.stdout, "Check it with: tokenkitty status")
	return nil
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
