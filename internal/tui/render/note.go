package render

import (
	"strings"

	"github.com/geekjam/ezpi/internal/text"
)

// noteGlyph introduces a transcript note (turn summary, interrupt notice).
const noteGlyph = "· "

// Note renders chrome that belongs to no message: the end-of-turn summary,
// "interrupting…", "queued follow-up". The bullet plus the dim color keep it
// quieter than tool output, so it reads as a separator rather than content
// (Standards.md §9.1).
func Note(theme Colors, s string, width int) string {
	s = strings.TrimRight(text.Sanitize(s), "\n")
	if s == "" {
		return ""
	}
	lines := wrapLines(s, max(width-2, 8))
	var out strings.Builder
	for i, line := range lines {
		if i > 0 {
			out.WriteString("\n")
		}
		out.WriteString(fg(theme, "dim", noteGlyph+line))
	}
	return out.String()
}
