// Package service installs the collector as a background service for the
// current user: a Task Scheduler task on Windows, a launchd agent on macOS and
// a systemd user unit on Linux. No administrator rights are needed.
package service

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf16"
)

const (
	windowsTask  = "Tokenkitty Collector"
	launchdLabel = "dev.tokenkitty.collector"
	systemdUnit  = "tokenkitty-collector.service"
)

// Spec describes what the service runs.
type Spec struct {
	Exe     string   // absolute path of the tokenkitty binary
	Args    []string // e.g. daemon --log-file <path>
	LogFile string   // where the daemon logs
	Home    string   // the user's home directory
}

// Runner runs a command; tests replace it.
var Runner = func(name string, args ...string) ([]byte, error) {
	return exec.Command(name, args...).CombinedOutput() // #nosec G204 -- fixed system tools with our own arguments
}

// Executable returns the running binary's path, refusing temporary builds
// from `go run`, which disappear when it exits.
func Executable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	if strings.Contains(filepath.ToSlash(exe), "/go-build") {
		return "", errors.New("this is a temporary `go run` build; install from a built binary (task build, or a release) instead")
	}
	return exe, nil
}

// Install registers and starts the service.
func Install(s Spec) (string, error) {
	switch runtime.GOOS {
	case "windows":
		return installWindows(s)
	case "darwin":
		return installLaunchd(s)
	case "linux":
		return installSystemd(s)
	default:
		return "", fmt.Errorf("install-service is not supported on %s; run `tokenkitty daemon` with your own service manager", runtime.GOOS)
	}
}

// Uninstall stops and removes the service.
func Uninstall(home string) (string, error) {
	switch runtime.GOOS {
	case "windows":
		_, _ = Runner("schtasks", "/End", "/TN", windowsTask)
		if out, err := Runner("schtasks", "/Delete", "/TN", windowsTask, "/F"); err != nil {
			return "", fmt.Errorf("remove task: %w: %s", err, strings.TrimSpace(string(out)))
		}
		return "Removed the scheduled task " + windowsTask + ".", nil
	case "darwin":
		plist := LaunchdPath(home)
		_, _ = Runner("launchctl", "bootout", "gui/"+uid(), plist)
		if err := os.Remove(plist); err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		return "Removed the launchd agent " + launchdLabel + ".", nil
	case "linux":
		_, _ = Runner("systemctl", "--user", "disable", "--now", systemdUnit)
		if err := os.Remove(SystemdPath(home)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		_, _ = Runner("systemctl", "--user", "daemon-reload")
		return "Removed the systemd user unit " + systemdUnit + ".", nil
	default:
		return "", fmt.Errorf("uninstall-service is not supported on %s", runtime.GOOS)
	}
}

// --- Windows ---

func installWindows(s Spec) (string, error) {
	u, err := user.Current()
	if err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp("", "tokenkitty-task-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	path := filepath.Join(dir, "task.xml")
	if err := os.WriteFile(path, utf16LE(WindowsTaskXML(s, u.Username)), 0o600); err != nil {
		return "", err
	}
	if out, err := Runner("schtasks", "/Create", "/TN", windowsTask, "/XML", path, "/F"); err != nil {
		return "", fmt.Errorf("create task: %w: %s", err, strings.TrimSpace(string(out)))
	}
	if out, err := Runner("schtasks", "/Run", "/TN", windowsTask); err != nil {
		return "", fmt.Errorf("start task: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return fmt.Sprintf("Installed the scheduled task %q. It runs when you log in and is running now.\nLogs: %s", windowsTask, s.LogFile), nil
}

// WindowsTaskXML returns a Task Scheduler definition that starts the collector
// at logon for user and keeps it running.
func WindowsTaskXML(s Spec, user string) string {
	args := make([]string, len(s.Args))
	for i, a := range s.Args {
		args[i] = quoteWindowsArg(a)
	}
	return `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo>
    <Description>Sends AI coding agent usage (token counts, never content) to your Tokenkitty server.</Description>
  </RegistrationInfo>
  <Triggers>
    <LogonTrigger>
      <Enabled>true</Enabled>
      <UserId>` + esc(user) + `</UserId>
    </LogonTrigger>
  </Triggers>
  <Principals>
    <Principal id="Author">
      <UserId>` + esc(user) + `</UserId>
      <LogonType>InteractiveToken</LogonType>
      <RunLevel>LeastPrivilege</RunLevel>
    </Principal>
  </Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <StartWhenAvailable>true</StartWhenAvailable>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <RestartOnFailure>
      <Interval>PT5M</Interval>
      <Count>999</Count>
    </RestartOnFailure>
    <Priority>7</Priority>
  </Settings>
  <Actions Context="Author">
    <Exec>
      <Command>` + esc(s.Exe) + `</Command>
      <Arguments>` + esc(strings.Join(args, " ")) + `</Arguments>
    </Exec>
  </Actions>
</Task>
`
}

func quoteWindowsArg(a string) string {
	if a != "" && !strings.ContainsAny(a, " \t\"") {
		return a
	}
	return `"` + strings.ReplaceAll(a, `"`, `\"`) + `"`
}

// utf16LE encodes s as UTF-16 little-endian with a byte order mark, as schtasks expects.
func utf16LE(s string) []byte {
	units := utf16.Encode([]rune(s))
	b := make([]byte, 2+2*len(units))
	binary.LittleEndian.PutUint16(b, 0xFEFF)
	for i, u := range units {
		binary.LittleEndian.PutUint16(b[2+2*i:], u)
	}
	return b
}

// --- macOS ---

// LaunchdPath is where the launchd agent definition lives.
func LaunchdPath(home string) string {
	return filepath.Join(home, "Library", "LaunchAgents", launchdLabel+".plist")
}

func installLaunchd(s Spec) (string, error) {
	path := LaunchdPath(s.Home)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte(LaunchdPlist(s)), 0o644); err != nil { // #nosec G306 -- launchd needs to read it
		return "", err
	}
	_, _ = Runner("launchctl", "bootout", "gui/"+uid(), path) // replace an older copy
	if out, err := Runner("launchctl", "bootstrap", "gui/"+uid(), path); err != nil {
		return "", fmt.Errorf("load agent: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return fmt.Sprintf("Installed the launchd agent %s. It runs at login and is running now.\nLogs: %s", launchdLabel, s.LogFile), nil
}

// LaunchdPlist returns a launchd agent that keeps the collector running.
func LaunchdPlist(s Spec) string {
	var args strings.Builder
	for _, a := range append([]string{s.Exe}, s.Args...) {
		args.WriteString("    <string>" + esc(a) + "</string>\n")
	}
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>` + launchdLabel + `</string>
  <key>ProgramArguments</key>
  <array>
` + args.String() + `  </array>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <true/>
  <key>ProcessType</key>
  <string>Background</string>
</dict>
</plist>
`
}

func uid() string {
	if u, err := user.Current(); err == nil {
		return u.Uid
	}
	return fmt.Sprint(os.Getuid())
}

// --- Linux ---

// SystemdPath is where the systemd user unit lives.
func SystemdPath(home string) string {
	return filepath.Join(home, ".config", "systemd", "user", systemdUnit)
}

func installSystemd(s Spec) (string, error) {
	path := SystemdPath(s.Home)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte(SystemdUnit(s)), 0o644); err != nil { // #nosec G306 -- systemd needs to read it
		return "", err
	}
	for _, args := range [][]string{{"--user", "daemon-reload"}, {"--user", "enable", "--now", systemdUnit}} {
		if out, err := Runner("systemctl", args...); err != nil {
			return "", fmt.Errorf("systemctl %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
		}
	}
	return fmt.Sprintf("Installed the systemd user unit %s. It starts at login and is running now.\nLogs: %s (also: journalctl --user -u %s)", systemdUnit, s.LogFile, systemdUnit), nil
}

// SystemdUnit returns a user unit that keeps the collector running.
func SystemdUnit(s Spec) string {
	var cmd []string
	for _, a := range append([]string{s.Exe}, s.Args...) {
		cmd = append(cmd, systemdQuote(a))
	}
	return `[Unit]
Description=Tokenkitty collector: sends AI coding agent usage (token counts, never content) to your Tokenkitty server
After=network-online.target

[Service]
ExecStart=` + strings.Join(cmd, " ") + `
Restart=on-failure
RestartSec=60

[Install]
WantedBy=default.target
`
}

func systemdQuote(a string) string {
	if a != "" && !strings.ContainsAny(a, " \t\"'\\%$") {
		return a
	}
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`, `$`, `$$`)
	return `"` + r.Replace(a) + `"`
}

func esc(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}
