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
	body := map[string]interface{}{}
	for i := 0; i < 100; i++ {
		body[strings.Repeat("k", 5)+string(rune('a'+i%26))+string(rune('A'+i/26))] = strings.Repeat("é", 50)
	}
	const marker = "... (truncated)"
	got := flattenBody(body, 101)
	if len(got) > 101+len(marker) || !strings.HasSuffix(got, marker) {
		t.Fatalf("bad truncation: len=%d", len(got))
	}
	if !utf8.ValidString(got) {
		t.Fatal("invalid UTF-8")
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
