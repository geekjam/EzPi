// Package render formats transcript entries and status lines for the TUI.
// It never performs IO and never touches terminal state, so every function is
// testable with a fixed width (Standards.md §9.2).
package render

import (
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/geekjam/ezpi/internal/text"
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

// truncateWidth cuts s to width display cells and marks the cut with "…". It
// only sees plain text, so callers truncate before styling.
func truncateWidth(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if text.Width(s) <= width {
		return s
	}
	return text.Truncate(s, width, "…")
}

// wrapText breaks s into lines of at most width cells. Unlike truncation it
// keeps the whole text, which is what an expanded command header needs.
func wrapText(s string, width int) []string {
	if width <= 0 || text.Width(s) <= width {
		return []string{s}
	}
	return text.Wrap(s, width)
}

// wrapLines wraps every input line separately, so callers can measure the
// rendered line count of a block before drawing it.
func wrapLines(s string, width int) []string {
	s = strings.TrimRight(s, "\n")
	if s == "" {
		return nil
	}
	return text.Wrap(s, width)
}
