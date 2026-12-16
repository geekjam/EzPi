package ext

import (
	"strings"

	"github.com/geekjam/ezpi/internal/text"
)

// displayWidth reports the number of terminal cells s occupies. ANSI escape
// sequences are ignored and wide characters count as two cells, which is what
// the TUI uses for every other block (Standards.md §9.2).
func displayWidth(s string) int {
	return text.Width(s)
}

// truncateCells cuts plain text to width cells, marking the cut with an
// ellipsis. A width of zero or less yields an empty string.
func truncateCells(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if text.Width(s) <= width {
		return s
	}
	return text.Truncate(s, width, "…")
}

// wrapCells breaks text into lines of at most width cells, preferring spaces.
func wrapCells(s string, width int) []string {
	if width <= 0 {
		return []string{s}
	}
	s = strings.TrimRight(s, "\n")
	if s == "" {
		return []string{}
	}
	return text.Wrap(s, width)
}

// padCells right-pads text to width cells.
func padCells(s string, width int) string {
	return text.PadRight(s, width)
}
