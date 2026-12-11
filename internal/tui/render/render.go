// Package render formats transcript entries and status lines for the TUI.
// It never performs IO and never touches terminal state, so every function is
// testable with a fixed width (Standards.md §9.2).
package render

import (
	"image/color"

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

// bg styles text with a role's background color.
func bg(theme Colors, role, text string) string {
	c := roleColor(theme, role)
	if c == nil {
		return text
	}
	return lipgloss.NewStyle().Background(c).Render(text)
}
