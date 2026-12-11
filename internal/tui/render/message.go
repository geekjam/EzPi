package render

import (
	"strings"

	"charm.land/lipgloss/v2"
)

// UserMessage renders one user prompt as a full-width background bar, the way
// pi distinguishes what you typed from the assistant's output.
func UserMessage(theme Colors, text string, width int) string {
	if width < 4 {
		width = 4
	}
	text = strings.TrimRight(text, "\n")
	if text == "" {
		return ""
	}
	style := lipgloss.NewStyle().Padding(0, 1).Width(width)
	if c := roleColor(theme, "userMessageBg"); c != nil {
		style = style.Background(c)
	}
	if c := roleColor(theme, "userMessageText"); c != nil {
		style = style.Foreground(c)
	}
	return style.Render(text)
}

// AssistantMessage renders assistant markdown with the theme's markdown roles.
func AssistantMessage(theme Colors, text string, width int) string {
	return Markdown(theme, text, width)
}
