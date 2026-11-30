//go:build !windows

package main

// detachConsole does nothing outside Windows: launchd and systemd start the
// service without a terminal.
func detachConsole() {}
