package text

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// Width reports how many terminal cells s occupies. Escape sequences count as
// zero. The metric is [ansi.WcWidth]: the renderer's default, and the one the
// TUI must agree with so a measured line never overflows (see doc.go).
func Width(s string) int { return ansi.StringWidthWc(s) }

// RuneWidth reports how many cells one rune occupies under Width.
func RuneWidth(r rune) int { return ansi.StringWidthWc(string(r)) }

// Truncate cuts s to at most width cells and appends tail when it had to cut.
// Runes are never split, escape sequences survive the cut, and a cluster that
// straddles the edge is dropped rather than half-printed. A width of zero or
// less yields an empty string.
func Truncate(s string, width int, tail string) string {
	if width <= 0 {
		return ""
	}
	if Width(s) <= width {
		return s
	}
	limit := width - Width(tail)
	if limit < 0 {
		limit = 0
	}
	span, rest := cutSpan(s, 0, limit)
	return span + tail + rest
}

// Cut returns the part of s between the display columns left (inclusive) and
// right (exclusive), for selection and copy. The cut lands on rune and cluster
// boundaries, so a wide character is never sliced in half.
func Cut(s string, left, right int) string {
	span, _ := cutSpan(s, left, right)
	return span
}

// PadRight appends spaces until s is exactly width cells wide. Text that is
// already wider is returned unchanged: padding can only be additive.
func PadRight(s string, width int) string {
	gap := width - Width(s)
	if gap <= 0 {
		return s
	}
	return s + strings.Repeat(" ", gap)
}

// Wrap folds s into lines of at most width cells, keeping the whole text.
// Escape sequences are preserved, spaces are preferred break points, and a
// word wider than width is hard-broken. Every returned line satisfies
// Width(line) <= width.
func Wrap(s string, width int) []string {
	lines := strings.Split(s, "\n")
	if width <= 0 {
		return lines
	}
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		out = append(out, wrapLine(line, width)...)
	}
	return out
}

func wrapLine(line string, width int) []string {
	if Width(line) <= width {
		return []string{line}
	}
	folded := strings.Split(ansi.WrapWc(line, width, " "), "\n")
	out := make([]string, 0, len(folded))
	for _, part := range folded {
		if part == "" {
			continue
		}
		if Width(part) <= width {
			out = append(out, part)
			continue
		}
		out = append(out, hardSplit(part, width)...)
	}
	if len(out) == 0 {
		return []string{""}
	}
	return out
}

// hardSplit breaks one over-wide line into width-sized chunks without regard
// for word boundaries. A cluster wider than the whole line is broken down to
// its runes, because the only invariant that matters is the cell count.
func hardSplit(line string, width int) []string {
	var (
		out   []string
		b     strings.Builder
		pos   int
		state byte
	)
	flush := func() {
		if b.Len() > 0 {
			out = append(out, b.String())
			b.Reset()
			pos = 0
		}
	}
	for i := 0; i < len(line); {
		seq, w, n, newState := ansi.DecodeSequenceWc(line[i:], state, nil)
		if n <= 0 {
			break
		}
		state = newState
		if w == 0 {
			b.WriteString(seq)
			i += n
			continue
		}
		if w > width {
			for _, r := range seq {
				rw := RuneWidth(r)
				if pos > 0 && pos+rw > width {
					flush()
				}
				b.WriteRune(r)
				pos += rw
			}
			i += n
			continue
		}
		if pos > 0 && pos+w > width {
			flush()
		}
		b.WriteString(seq)
		pos += w
		i += n
	}
	flush()
	if len(out) == 0 {
		return []string{""}
	}
	return out
}

// cutSpan copies the [left, right) column span of s and, separately, the
// escape sequences that follow the cut. Truncate reattaches those so a styled
// string still ends with its reset; Cut drops them.
func cutSpan(s string, left, right int) (span, rest string) {
	if right <= 0 || right <= left {
		return "", ""
	}
	if left < 0 {
		left = 0
	}
	var (
		spanBuf strings.Builder
		restBuf strings.Builder
		pos     int
		state   byte
		cut     bool
	)
	for i := 0; i < len(s); {
		seq, w, n, newState := ansi.DecodeSequenceWc(s[i:], state, nil)
		if n <= 0 {
			break
		}
		state = newState
		if isControlSequence(seq) {
			if cut {
				restBuf.WriteString(seq)
			} else {
				spanBuf.WriteString(seq)
			}
			i += n
			continue
		}
		if cut {
			i += n
			continue
		}
		if w == 0 {
			// A combining mark or another zero-width grapheme: it belongs to
			// whatever precedes it, so it only survives once the span started.
			if pos >= left {
				spanBuf.WriteString(seq)
			}
			i += n
			continue
		}
		if pos >= left && pos+w <= right {
			spanBuf.WriteString(seq)
			pos += w
			i += n
			continue
		}
		if pos < left {
			pos += w
			i += n
			continue
		}
		cut = true
		i += n
	}
	return spanBuf.String(), restBuf.String()
}

// isControlSequence reports whether a decoded sequence is an escape or control
// sequence rather than a printable (possibly zero-width) grapheme.
func isControlSequence(seq string) bool {
	if seq == "" {
		return false
	}
	if seq[0] == 0x1b || seq[0] < 0x20 {
		return true
	}
	return len(seq) == 2 && seq[0] == 0xc2 && seq[1] >= 0x80 && seq[1] <= 0x9f
}
