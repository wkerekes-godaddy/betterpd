package pd

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/PagerDuty/go-pagerduty"
)

func TestFlattenBodySortedAndNested(t *testing.T) {
	got := flattenBody(map[string]interface{}{"b": 1, "a": map[string]interface{}{"c": "x"}}, 2000)
	if want := "a.c: x\nb: 1"; got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestFlattenBodySlices(t *testing.T) {
	got := flattenBody(map[string]interface{}{"a": []interface{}{"x", map[string]interface{}{"k": 2}}, "n": nil, "e": map[string]interface{}{}}, 2000)
	for _, s := range []string{"a.0: x", "a.1.k: 2"} {
		if !strings.Contains(got, s) {
			t.Fatalf("missing %q in %q", s, got)
		}
	}
}

func TestFlattenBodyTruncates(t *testing.T) {
	const marker = "... (truncated)"
	// Line is "k: " (3 bytes) + 3-byte runes, so a cut at 100 lands mid-rune.
	body := map[string]interface{}{"k": strings.Repeat("\u20ac", 100)}
	full := flattenBody(body, 1<<20)
	const maxBytes = 100
	if utf8.RuneStart(full[maxBytes]) {
		t.Fatal("test setup: cut must land mid-rune")
	}
	got := flattenBody(body, maxBytes)
	if !strings.HasSuffix(got, marker) {
		t.Fatalf("missing marker: %q", got)
	}
	if !utf8.ValidString(got) {
		t.Fatal("invalid UTF-8")
	}
	prefix := strings.TrimSuffix(got, marker)
	if !strings.HasPrefix(full, prefix) || len(prefix) > maxBytes || len(prefix) < maxBytes-3 {
		t.Fatalf("bad prefix len=%d", len(prefix))
	}
}

func TestFlattenBodyNil(t *testing.T) {
	if got := flattenBody(nil, 100); got != "" {
		t.Fatalf("got %q", got)
	}
}

func TestConvertAlertMapsFields(t *testing.T) {
	a := pagerduty.IncidentAlert{
		APIObject: pagerduty.APIObject{ID: "A1", Summary: "disk full"},
		CreatedAt: "2026-12-05T10:00:00Z",
		Status:    "triggered",
		Severity:  "critical",
		Body:      map[string]interface{}{"host": "web1"},
	}
	got := convertAlert(a)
	if got.ID != "A1" || got.Summary != "disk full" || got.Severity != "critical" ||
		got.Status != "triggered" || got.CreatedAt != "2026-12-05T10:00:00Z" || got.Details != "host: web1" {
		t.Fatalf("unexpected: %+v", got)
	}
}
