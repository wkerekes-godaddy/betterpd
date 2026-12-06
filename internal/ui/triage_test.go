package ui

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"betterpd/internal/pd"
)

const testPrompt = "-weird \"quoted\" 'single'\nsecond line $HOME"

func TestTriageExecCmdSetsDirAndSingleArg(t *testing.T) {
	c := triageExecCmd("claude", "/tmp/x", testPrompt)
	if len(c.Args) != 2 || c.Args[1] != testPrompt {
		t.Fatalf("args = %q", c.Args)
	}
	if c.Dir != "/tmp/x" {
		t.Fatalf("dir = %q", c.Dir)
	}
}

func TestTriageExecCmdEmptyDir(t *testing.T) {
	if c := triageExecCmd("claude", "", "p"); c.Dir != "" {
		t.Fatalf("dir = %q", c.Dir)
	}
}

func TestStartTriageMissingCommand(t *testing.T) {
	a := &App{triageCommand: "definitely-not-installed-xyz"}
	if cmd := a.startTriage(pdIncidentForTest()); cmd != nil {
		t.Fatal("expected nil cmd")
	}
	if !strings.Contains(a.status.message, "definitely-not-installed-xyz") {
		t.Fatalf("message = %q", a.status.message)
	}
}

func TestTriageExecCmdRunsFakeClaude(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script test")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "claude")
	body := "#!/bin/sh\nprintf '%s\\n' \"$#\"\npwd -P\nprintf '%s' \"$1\"\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	real, _ := filepath.EvalSymlinks(work)
	out, err := triageExecCmd(script, work, testPrompt).Output()
	if err != nil {
		t.Fatal(err)
	}
	want := "1\n" + real + "\n" + testPrompt
	if string(out) != want {
		t.Fatalf("got %q want %q", out, want)
	}
}

func pdIncidentForTest() pd.Incident { return pd.Incident{ID: "P1"} }
