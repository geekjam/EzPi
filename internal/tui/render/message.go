package render

import (
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/geekjam/ezpi/internal/text"
)

// UserMessage renders one user prompt as a full-width background bar, the way
// pi distinguishes what you typed from the assistant's output. The padding is
// applied by hand with text.Width, because lipgloss styles pad by grapheme
// width and would overflow the row on a ZWJ emoji (Standards.md §9.2).
func UserMessage(theme Colors, s string, width int) string {
	if width < 4 {
		width = 4
	}
	s = strings.TrimRight(text.Sanitize(s), "\n")
	if s == "" {
		return ""
	}
	style := lipgloss.NewStyle()
	if c := roleColor(theme, "userMessageBg"); c != nil {
		style = style.Background(c)
	}
	if c := roleColor(theme, "userMessageText"); c != nil {
		style = style.Foreground(c)
	}
	lines := make([]string, 0)
	for _, raw := range strings.Split(s, "\n") {
		// Fold before padding: a wrapped line keeps the bar full width, and
		// transcript.wrapLines then has nothing left to break (Standards.md §9.2).
		for _, line := range text.Wrap(raw, width-2) {
			lines = append(lines, style.Render(text.PadRight(" "+line, width-1)+" "))
		}
	}
	return strings.Join(lines, "\n")
}

// AssistantMessage renders assistant markdown with the theme's markdown roles.
func AssistantMessage(theme Colors, s string, width int) string {
	return Markdown(theme, s, width)
}
