package service

import (
	"encoding/xml"
	"strings"
	"testing"
	"unicode/utf16"
)

var spec = Spec{
	Exe:     `C:\Program Files\Tokenkitty & Co\tokenkitty.exe`,
	Args:    []string{"daemon", "--log-file", `C:\Users\Dev\AppData\Local\tokenkitty\collector.log`},
	LogFile: `C:\Users\Dev\AppData\Local\tokenkitty\collector.log`,
	Home:    "/home/dev",
}

func TestWindowsTaskXML(t *testing.T) {
	x := WindowsTaskXML(spec, `DESKTOP-1\Dev`)
	// well-formed once the UTF-16 declaration is set aside
	if err := xml.Unmarshal([]byte(strings.Replace(x, `encoding="UTF-16"`, `encoding="UTF-8"`, 1)), new(struct{})); err != nil {
		t.Fatalf("invalid XML: %v\n%s", err, x)
	}
	for _, want := range []string{
		`<Command>C:\Program Files\Tokenkitty &amp; Co\tokenkitty.exe</Command>`,
		`<Arguments>daemon --log-file C:\Users\Dev\AppData\Local\tokenkitty\collector.log</Arguments>`,
		`<UserId>DESKTOP-1\Dev</UserId>`,
		`<ExecutionTimeLimit>PT0S</ExecutionTimeLimit>`, // never stopped after 72 hours
		`<RunLevel>LeastPrivilege</RunLevel>`,
		`<LogonTrigger>`,
	} {
		if !strings.Contains(x, want) {
			t.Errorf("task XML lacks %s", want)
		}
	}
}

func TestQuoteWindowsArg(t *testing.T) {
	tests := map[string]string{"daemon": "daemon", `C:\a b\log`: `"C:\a b\log"`, "": `""`, `say "hi"`: `"say \"hi\""`}
	for in, want := range tests {
		if got := quoteWindowsArg(in); got != want {
			t.Errorf("quoteWindowsArg(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestUTF16LE(t *testing.T) {
	b := utf16LE("Aé")
	if b[0] != 0xFF || b[1] != 0xFE {
		t.Fatalf("no byte order mark: % x", b[:2])
	}
	units := make([]uint16, (len(b)-2)/2)
	for i := range units {
		units[i] = uint16(b[2+2*i]) | uint16(b[3+2*i])<<8
	}
	if got := string(utf16.Decode(units)); got != "Aé" {
		t.Errorf("round trip = %q", got)
	}
}

func TestLaunchdPlist(t *testing.T) {
	s := spec
	s.Exe = "/Applications/Tokenkitty & Co/tokenkitty"
	p := LaunchdPlist(s)
	if err := xml.Unmarshal([]byte(strings.SplitN(p, "\n", 3)[2]), new(struct{})); err != nil {
		t.Fatalf("invalid plist: %v\n%s", err, p)
	}
	for _, want := range []string{
		"<string>dev.tokenkitty.collector</string>",
		"<string>/Applications/Tokenkitty &amp; Co/tokenkitty</string>\n    <string>daemon</string>",
		"<key>KeepAlive</key>\n  <true/>",
	} {
		if !strings.Contains(p, want) {
			t.Errorf("plist lacks %q", want)
		}
	}
	if !strings.HasSuffix(LaunchdPath("/Users/dev"), "dev.tokenkitty.collector.plist") {
		t.Errorf("LaunchdPath = %s", LaunchdPath("/Users/dev"))
	}
}

func TestSystemdUnit(t *testing.T) {
	s := spec
	s.Exe = "/home/dev/bin/tokenkitty"
	s.Args = []string{"daemon", "--log-file", "/home/dev/.cache/tokenkitty/collector 100%.log"}
	u := SystemdUnit(s)
	want := `ExecStart=/home/dev/bin/tokenkitty daemon --log-file "/home/dev/.cache/tokenkitty/collector 100%%.log"`
	if !strings.Contains(u, want) {
		t.Errorf("unit lacks %s\n%s", want, u)
	}
	if !strings.Contains(u, "WantedBy=default.target") || !strings.Contains(u, "Restart=on-failure") {
		t.Errorf("unit:\n%s", u)
	}
}

func TestExecutableRejectsGoRun(t *testing.T) {
	// the test binary itself lives in a go-build temp dir
	if _, err := Executable(); err == nil || !strings.Contains(err.Error(), "go run") {
		t.Errorf("Executable() from a test binary = %v, want the go run error", err)
	}
}
