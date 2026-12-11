package tool

import (
	"fmt"
	"unicode/utf8"
)

// Truncate keeps max bytes of text, split evenly between the first and last
// half, and inserts the same marker the bash tool uses (Standards.md §6). The
// marker is added on top of max, matching OutputBuffer. A max of zero or less
// leaves the text unchanged. Cuts are moved to UTF-8 rune boundaries so a
// multi-byte character is never split.
func Truncate(text string, max int) string {
	if max <= 0 || len(text) <= max {
		return text
	}
	head := max / 2
	tail := max - head
	for head > 0 && !utf8.RuneStart(text[head]) {
		head--
	}
	tailStart := len(text) - tail
	for tailStart < len(text) && !utf8.RuneStart(text[tailStart]) {
		tailStart++
	}
	if tailStart < head {
		tailStart = head
	}
	dropped := tailStart - head
	marker := fmt.Sprintf("\n… [truncated %d chars] …\n", dropped)
	return text[:head] + marker + text[tailStart:]
}
