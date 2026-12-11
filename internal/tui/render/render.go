// Package render formats transcript entries and status lines for the TUI.
// It never performs IO and never touches terminal state, so every function is
// testable with a fixed width (Standards.md §9.2).
package render

import (
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"
)

// Colors is the subset of tui.Theme that the renderer needs.
type Colors interface {
	Color(role string) color.Color
}

// color returns a role's color, tolerating a nil theme.
func roleColor(theme Colors, role string) color.Color {
	if theme == nil {
		return nil
	}
	return theme.Color(role)
}

// fg styles text with a role's foreground color.
func fg(theme Colors, role, text string) string {
	c := roleColor(theme, role)
	if c == nil {
		return text
	}
	return lipgloss.NewStyle().Foreground(c).Render(text)
}

// Block shape. Transcript blocks are told apart by a left rail, an indent, and
// a leading glyph instead of a background fill, so the structure survives every
// theme and NO_COLOR (Standards.md §9.1).
const (
	railPrefix    = "│ "
	railEndPrefix = "└ "
	blockIndent   = "  "
)

// rail draws one line of a block on its vertical rail. An empty text keeps the
// rail alone, without a trailing space that would break width assertions.
func rail(theme Colors, text string) string {
	if text == "" {
		return fg(theme, "borderMuted", "│")
	}
	return fg(theme, "borderMuted", railPrefix) + text
}

// railEnd closes a block on the rail.
func railEnd(theme Colors, text string) string {
	if text == "" {
		return fg(theme, "borderMuted", "└")
	}
	return fg(theme, "borderMuted", railEndPrefix) + text
}

// truncateWidth cuts text to width display cells and marks the cut with "…".
// It only sees plain text, so callers truncate before styling.
func truncateWidth(text string, width int) string {
	if width <= 0 {
		return ""
	}
	if lipgloss.Width(text) <= width {
		return text
	}
	runes := []rune(text)
	keep := 0
	for i := range runes {
		if lipgloss.Width(string(runes[:i+1])) > width-1 {
			break
		}
		keep = i + 1
	}
	return string(runes[:keep]) + "…"
}

// wrapText breaks text into lines of at most width cells. Unlike truncation it
// keeps the whole text, which is what an expanded command header needs.
func wrapText(text string, width int) []string {
	if width <= 0 || lipgloss.Width(text) <= width {
		return []string{text}
	}
	return strings.Split(lipgloss.Wrap(text, width, " "), "\n")
}

// wrapLines wraps every input line separately, so callers can measure the
// rendered line count of a block before drawing it.
func wrapLines(text string, width int) []string {
	text = strings.TrimRight(text, "\n")
	if text == "" {
		return nil
	}
	lines := strings.Split(text, "\n")
	wrapped := make([]string, 0, len(lines))
	for _, line := range lines {
		wrapped = append(wrapped, wrapText(line, width)...)
	}
	return wrapped
}
