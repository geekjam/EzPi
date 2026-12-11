package render

import (
	"strings"

	"charm.land/lipgloss/v2"
)

// Thinking renders one reasoning block. Collapsed blocks show a single hint
// line; hideThinkingBlock keeps the block folded even when ctrl+o expands
// tool output (README.md §4.1).
func Thinking(theme Colors, text string, width int, expanded, hidden bool, keyExpand string) string {
	text = strings.TrimRight(text, "\n")
	if text == "" {
		return ""
	}
	if hidden || !expanded {
		hint := "Thinking"
		if keyExpand != "" && !hidden {
			hint += " (" + keyExpand + " to expand)"
		}
		return fg(theme, "thinkingText", hint)
	}
	var out strings.Builder
	out.WriteString(fg(theme, "thinkingText", "Thinking"))
	style := lipgloss.NewStyle()
	if c := roleColor(theme, "thinkingText"); c != nil {
		style = style.Foreground(c).Italic(true)
	}
	for _, line := range strings.Split(text, "\n") {
		if width > 0 {
			line = strings.Join(strings.Split(lipgloss.Wrap(line, width, " "), "\n"), "\n")
		}
		out.WriteString("\n" + style.Render(line))
	}
	return out.String()
}
