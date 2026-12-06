package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolvedTriageCommandDefault(t *testing.T) {
	c := &Config{}
	if got := c.ResolvedTriageCommand(); got != "claude" {
		t.Fatalf("got %q, want claude", got)
	}
}

func TestResolvedTriageCommandOverride(t *testing.T) {
	c := &Config{TriageCommand: "/opt/claude"}
	if got := c.ResolvedTriageCommand(); got != "/opt/claude" {
		t.Fatalf("got %q, want /opt/claude", got)
	}
}

func TestResolvedTriageDirExpandsHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	x := filepath.Join(home, "x")
	if err := os.Mkdir(x, 0o755); err != nil {
		t.Fatal(err)
	}
	c := &Config{TriageDir: "~/x"}
	if got := c.ResolvedTriageDir(); got != x {
		t.Fatalf("got %q, want %q", got, x)
	}
}

func TestResolvedTriageDirEmptyOrMissing(t *testing.T) {
	if got := (&Config{}).ResolvedTriageDir(); got != "" {
		t.Fatalf("empty: got %q, want empty", got)
	}
	c := &Config{TriageDir: filepath.Join(t.TempDir(), "nope")}
	if got := c.ResolvedTriageDir(); got != "" {
		t.Fatalf("missing: got %q, want empty", got)
	}
}
