package ui

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"betterpd/internal/pd"
	tea "github.com/charmbracelet/bubbletea"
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

func shPath(t *testing.T) string {
	p, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	return p
}

func TestStartTriageGuardsRepeatPress(t *testing.T) {
	a := &App{triageCommand: shPath(t)}
	if a.startTriage(pdIncidentForTest()) == nil {
		t.Fatal("first call should return a cmd")
	}
	if a.startTriage(pdIncidentForTest()) != nil {
		t.Fatal("second call while in flight should return nil")
	}
}

func TestTriageReadyClearsGuard(t *testing.T) {
	a := &App{triageCommand: shPath(t)}
	a.startTriage(pdIncidentForTest())
	_, cmd := a.Update(triageReadyMsg{inc: pdIncidentForTest()})
	if cmd == nil {
		t.Fatal("expected exec cmd")
	}
	if a.triaging {
		t.Fatal("triaging should be cleared")
	}
	if a.startTriage(pdIncidentForTest()) == nil {
		t.Fatal("expected cmd after clear")
	}
}

func TestTriageKeyNoIncidentIsNoop(t *testing.T) {
	a := &App{triageCommand: shPath(t), list: newIncidentList()}
	key := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'t'}}
	if _, cmd := a.handleListKey(key); cmd != nil || a.triaging {
		t.Fatal("list: expected no-op")
	}
	if _, cmd := a.handleDetailKey(key); cmd != nil || a.triaging {
		t.Fatal("detail: expected no-op")
	}
}

func TestTriageDoneRefreshes(t *testing.T) {
	a := &App{}
	if _, cmd := a.Update(triageDoneMsg{}); cmd == nil {
		t.Fatal("expected refresh cmd")
	}
}

func TestTriageExecCmdDropsToken(t *testing.T) {
	t.Setenv("PAGERDUTY_TOKEN", "secret-xyz")
	t.Setenv("BETTERPD_TEST_KEEP", "1")
	c := triageExecCmd("claude", "", "p")
	keep, path := false, false
	for _, e := range c.Env {
		if strings.HasPrefix(e, "PAGERDUTY_TOKEN=") {
			t.Fatal("token leaked")
		}
		if e == "BETTERPD_TEST_KEEP=1" {
			keep = true
		}
		if strings.HasPrefix(e, "PATH=") {
			path = true
		}
	}
	if !keep || !path {
		t.Fatalf("env missing keep=%v path=%v", keep, path)
	}
}

func TestTriageFakeClaudeEnvHasNoToken(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script test")
	}
	t.Setenv("PAGERDUTY_TOKEN", "secret-xyz")
	t.Setenv("BETTERPD_TEST_KEEP", "1")
	script := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(script, []byte("#!/bin/sh\n/usr/bin/env\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := triageExecCmd(script, "", "p").Output()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "PAGERDUTY_TOKEN") || strings.Contains(string(out), "secret-xyz") {
		t.Fatal("token visible to child")
	}
	if !strings.Contains(string(out), "BETTERPD_TEST_KEEP=1") {
		t.Fatal("other env var missing")
	}
}

func TestTriageDoneShowsError(t *testing.T) {
	a := &App{}
	_, cmd := a.Update(triageDoneMsg{err: errors.New("boom")})
	if cmd == nil {
		t.Fatal("expected refresh cmd")
	}
	if !strings.Contains(a.status.message, "triage command failed") || !strings.Contains(a.status.message, "boom") {
		t.Fatalf("message = %q", a.status.message)
	}
}

func TestTriageDoneNoErrorNoMessage(t *testing.T) {
	a := &App{}
	_, cmd := a.Update(triageDoneMsg{})
	if cmd == nil || a.status.message != "" {
		t.Fatalf("cmd=%v message=%q", cmd, a.status.message)
	}
}
