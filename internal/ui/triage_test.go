package ui

import (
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
