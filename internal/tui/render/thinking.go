package render

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/geekjam/ezpi/internal/text"
)

// thinkingGlyph marks a reasoning block. It replaces a background fill: the
// glyph plus the indent already say "this is not the answer"
// (Standards.md §9.1).
const thinkingGlyph = "◇ Thinking"

// Thinking renders one reasoning block. Collapsed blocks show a single hint
// line with the line count; hideThinkingBlock keeps the block folded even when
// ctrl+o expands tool output (README.md §5.2).
func Thinking(theme Colors, s string, width int, expanded, hidden bool, keyExpand string) string {
	s = strings.TrimRight(text.Sanitize(s), "\n")
	if s == "" {
		return ""
	}
	inner := max(width-2, 12)
	lines := wrapLines(s, inner)
	if hidden || !expanded {
		hint := thinkingGlyph
		if !hidden {
			if len(lines) > 1 {
				hint += fmt.Sprintf(" · %d lines", len(lines))
			}
			if keyExpand != "" {
				hint += " (" + keyExpand + " to expand)"
			}
		}
		wrapped := wrapText(hint, inner)
		var out strings.Builder
		for i, line := range wrapped {
			if i > 0 {
				out.WriteString("\n" + blockIndent)
			}
			out.WriteString(fg(theme, "thinkingText", line))
		}
		return out.String()
	}
	var out strings.Builder
	out.WriteString(fg(theme, "thinkingText", thinkingGlyph))
	style := lipgloss.NewStyle()
	if c := roleColor(theme, "thinkingText"); c != nil {
		style = style.Foreground(c).Italic(true)
	}
	for _, line := range lines {
		out.WriteString("\n" + blockIndent + style.Render(line))
	}
	return out.String()
}
