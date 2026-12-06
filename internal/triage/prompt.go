// Package triage builds the prompt handed to Claude Code for incident triage.
package triage

import (
	"fmt"
	"strings"
	"time"

	"betterpd/internal/pd"
)

var oneLine = strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ")

func clean(s string) string { return oneLine.Replace(s) }

func age(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	if d < 2*time.Hour {
		return fmt.Sprintf("%d minutes", int(d.Minutes()))
	}
	return fmt.Sprintf("%d hours", int(d.Hours()))
}

// BuildPrompt renders the triage prompt. Newlines in PagerDuty-supplied
// fields are flattened so they cannot forge extra prompt lines.
func BuildPrompt(inc pd.Incident, alerts []pd.Alert, alertsErr error, now time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Triage PagerDuty incident #%d\n\n", inc.Number)
	fmt.Fprintf(&b, "Title: %s\n", clean(inc.Title))
	fmt.Fprintf(&b, "Service: %s\n", clean(inc.ServiceName))
	fmt.Fprintf(&b, "Urgency: %s\n", clean(inc.Urgency))
	fmt.Fprintf(&b, "Status: %s\n", clean(inc.Status))
	fmt.Fprintf(&b, "Age: %s\n", age(now.Sub(inc.CreatedAt)))
	fmt.Fprintf(&b, "URL: %s\n\n", clean(inc.HTMLURL))

	if alertsErr != nil || len(alerts) == 0 {
		b.WriteString("Alert details unavailable.\n\n")
	} else {
		b.WriteString("Alerts:\n")
		for _, a := range alerts {
			fmt.Fprintf(&b, "- Summary: %s | Severity: %s | Status: %s | Details: %s\n",
				clean(a.Summary), clean(a.Severity), clean(a.Status), clean(a.Details))
		}
		b.WriteString("\n")
	}

	b.WriteString("Stay strictly read-only. Do not acknowledge, resolve, snooze, create schedule overrides, or mark false-positive on any incident, and make no changes to any system.\n\n")
	b.WriteString("Please give me:\n")
	b.WriteString("1. Likely cause\n")
	b.WriteString("2. Checks to run and their results\n")
	b.WriteString("3. Next steps, in order\n")
	b.WriteString("4. Page or ignore, with your reasoning\n")
	b.WriteString("5. Data you could not reach\n")
	return b.String()
}
