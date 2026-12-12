package ext

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/mattn/go-runewidth"
)

// displayWidth reports the number of terminal cells text occupies. ANSI
// escape sequences are ignored and wide characters count as two cells, which
// is what the TUI uses for every other block (Standards.md §9.2).
func displayWidth(text string) int {
	return lipgloss.Width(text)
}

// truncateCells cuts plain text to width cells, marking the cut with an
// ellipsis. A width of zero or less yields an empty string.
func truncateCells(text string, width int) string {
	if width <= 0 {
		return ""
	}
	if displayWidth(text) <= width {
		return text
	}
	runes := []rune(text)
	keep := 0
	used := 0
	for i, r := range runes {
		w := runewidth.RuneWidth(r)
		if used+w > width-1 {
			break
		}
		used += w
		keep = i + 1
	}
	return string(runes[:keep]) + "…"
}

// wrapCells breaks text into lines of at most width cells, preferring spaces.
func wrapCells(text string, width int) []string {
	if width <= 0 {
		return []string{text}
	}
	text = strings.TrimRight(text, "\n")
	if text == "" {
		return []string{}
	}
	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if displayWidth(line) <= width {
			out = append(out, line)
			continue
		}
		out = append(out, strings.Split(lipgloss.Wrap(line, width, " "), "\n")...)
	}
	return out
}

// padCells right-pads text to width cells.
func padCells(text string, width int) string {
	gap := width - displayWidth(text)
	if gap <= 0 {
		return text
	}
	return text + strings.Repeat(" ", gap)
}
