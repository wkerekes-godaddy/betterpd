package ui

import "github.com/charmbracelet/lipgloss"

type keyHint struct {
	key, label string
}

var keyBarRow1 = []keyHint{
	{"j/k", "nav"},
	{"a", "ack"},
	{"A", "ack all"},
	{"x", "resolve"},
	{"P", "push"},
	{"B", "break"},
	{"C", "cruise"},
	{"s", "snooze"},
}

var keyBarRow2 = []keyHint{
	{"o", "open"},
	{"enter", "detail"},
	{"r", "refresh"},
	{"space", "select"},
	{"1/2/3", "scope"},
	{"?", "help"},
	{"q", "quit"},
}

func renderKeyRow(hints []keyHint, width int) string {
	sep := "  "
	innerWidth := width - 2

	var plain string
	var render string
	for i, h := range hints {
		part := h.key + " " + h.label
		candidate := part
		if i > 0 {
			candidate = sep + part
		}
		if lipgloss.Width(plain+candidate) > innerWidth {
			break
		}
		plain += candidate
		if i > 0 {
			render += styleKeyBarLabel.Render(sep)
		}
		render += styleKeyBarKey.Render(h.key) + styleKeyBarLabel.Render(" "+h.label)
	}

	return styleKeyBar.Width(width).MaxHeight(1).AlignHorizontal(lipgloss.Center).Render(render)
}

func renderKeyBar(width int) string {
	return renderKeyRow(keyBarRow1, width) + "\n" + renderKeyRow(keyBarRow2, width)
}
