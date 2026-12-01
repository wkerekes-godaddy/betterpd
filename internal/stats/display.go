package stats

import (
	"fmt"
	"io"
	"strings"
)

func Display(w io.Writer, s Stats) {
	if s.Total == 0 {
		fmt.Fprintln(w, "No incidents recorded.")
		return
	}

	renderScorecard(w, s)
	fmt.Fprintln(w)

	if len(s.Services) > 0 {
		renderServices(w, s)
		fmt.Fprintln(w)
	}

	if len(s.DaysOfWeek) > 0 {
		renderDaysOfWeek(w, s)
	}
}

func renderScorecard(w io.Writer, s Stats) {
	total := fmt.Sprintf("%d", s.Total)
	avg := fmt.Sprintf("%.1f", s.AvgPerDay)
	busiest := s.BusiestDay

	cards := []struct{ value, label string }{
		{total, "total"},
		{avg, "avg/day"},
	}
	if busiest != "" {
		cards = append(cards, struct{ value, label string }{
			fmt.Sprintf("%d", s.BusiestCount), "peak (" + busiest + ")",
		})
	}

	// Find the width needed for each card
	widths := make([]int, len(cards))
	for i, c := range cards {
		vw := len(c.value)
		lw := len(c.label)
		w := vw
		if lw > w {
			w = lw
		}
		widths[i] = w + 4 // 2 padding each side
	}

	// Top border
	for i, cw := range widths {
		if i > 0 {
			fmt.Fprint(w, " ")
		}
		fmt.Fprintf(w, "┌%s┐", strings.Repeat("─", cw))
	}
	fmt.Fprintln(w)

	// Value row
	for i, c := range cards {
		if i > 0 {
			fmt.Fprint(w, " ")
		}
		fmt.Fprintf(w, "│%s│", center(c.value, widths[i]))
	}
	fmt.Fprintln(w)

	// Label row
	for i, c := range cards {
		if i > 0 {
			fmt.Fprint(w, " ")
		}
		fmt.Fprintf(w, "│%s│", center(c.label, widths[i]))
	}
	fmt.Fprintln(w)

	// Bottom border
	for i, cw := range widths {
		if i > 0 {
			fmt.Fprint(w, " ")
		}
		fmt.Fprintf(w, "└%s┘", strings.Repeat("─", cw))
	}
	fmt.Fprintln(w)
}

func renderServices(w io.Writer, s Stats) {
	nameWidth := 0
	for _, sc := range s.Services {
		if len(sc.Name) > nameWidth {
			nameWidth = len(sc.Name)
		}
	}
	if nameWidth < 12 {
		nameWidth = 12
	}

	header := fmt.Sprintf("%-*s  %5s  %4s", nameWidth, "Top Services", "Count", "Pct")
	fmt.Fprintln(w, header)
	fmt.Fprintln(w, strings.Repeat("─", len(header)))

	for _, sc := range s.Services {
		fmt.Fprintf(w, "%-*s  %5d  %3.0f%%\n", nameWidth, sc.Name, sc.Count, sc.Percent)
	}
}

func renderDaysOfWeek(w io.Writer, s Stats) {
	header := fmt.Sprintf("%-*s  %5s  %5s", 12, "Day of Week", "Count", "Avg")
	fmt.Fprintln(w, header)
	fmt.Fprintln(w, strings.Repeat("─", len(header)))

	for _, dc := range s.DaysOfWeek {
		fmt.Fprintf(w, "%-*s  %5d  %5.1f\n", 12, dc.Day, dc.Count, dc.Avg)
	}
}

func center(s string, width int) string {
	if len(s) >= width {
		return s
	}
	left := (width - len(s)) / 2
	right := width - len(s) - left
	return strings.Repeat(" ", left) + s + strings.Repeat(" ", right)
}
