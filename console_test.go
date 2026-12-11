package testharness

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

type terminalBuffer struct {
	bytes.Buffer
	fd uintptr
}

func (w *terminalBuffer) Fd() uintptr { return w.fd }

func TestResultStylePerStream(t *testing.T) {
	terminal, err := os.Open("/dev/ptmx")
	if err != nil {
		t.Skipf("PTY unavailable: %v", err)
	}
	defer terminal.Close()
	stdout := &terminalBuffer{fd: terminal.Fd()}
	stderr := new(bytes.Buffer)
	for _, tt := range []struct {
		noColor string
		color   bool
	}{
		{"", true},
		{"1", false},
	} {
		t.Setenv("NO_COLOR", tt.noColor)
		stdout.Reset()
		stderr.Reset()
		if err := printResult(stdout, "PASS", "script", 0, ""); err != nil {
			t.Fatal(err)
		}
		if err := printResult(stderr, "FAIL", "script", 0, "reason"); err != nil {
			t.Fatal(err)
		}
		if got := strings.ContainsRune(stdout.String(), '\x1b'); got != tt.color {
			t.Errorf("NO_COLOR=%q: output=%q; want color=%v", tt.noColor, stdout, tt.color)
		}
		if want := "FAIL script (0s)\n  reason\n"; stderr.String() != want {
			t.Errorf("redirected stderr: %q, want %q", stderr, want)
		}
	}
}
