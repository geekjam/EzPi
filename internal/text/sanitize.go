package text

import (
	"strings"
	"unicode/utf8"
)

// tabWidth is how many spaces a tab becomes. Sanitize replaces tabs before a
// renderer ever sees them: lipgloss, glamour and the terminal all treat tabs
// differently, so the layout would not match the measured width.
const tabWidth = 4

// replacement is what an invalid UTF-8 byte becomes.
const replacement = "\uFFFD"

// Sanitize makes untrusted text safe to lay out and print. CRLF and CR become
// LF, tabs become spaces, every escape sequence (complete or not) is stripped,
// C0 (except LF), DEL, C1, and the interlinear annotation marks U+FFF9-U+FFFB
// are dropped, and invalid UTF-8 bytes become U+FFFD.
//
// It is the entry-side guard: the model-visible text is untouched, only the
// copy handed to a renderer is cleaned. It strips color too, which is correct
// for tool output (the caller re-styles it) and wrong for an already styled
// frame; use SanitizeStyled there.
func Sanitize(s string) string { return sanitize(s, false, false) }

// SanitizeLine is Sanitize for a single-line context: LF and CR fold to a
// space instead of starting a new line.
func SanitizeLine(s string) string { return sanitize(s, true, false) }

// SanitizeStyled is Sanitize that keeps SGR sequences ("\x1b[…m") so text the
// app itself styled keeps its colors. Every other escape sequence, control
// character and invalid byte is handled the same way, which is what the view
// exit pass needs: content has already been sanitized at the entry, but a new
// render path may still forget, and an unterminated OSC in a frame makes the
// terminal renderer fall back to full repaints.
func SanitizeStyled(s string) string { return sanitize(s, false, true) }

// SanitizeStyledLine is SanitizeStyled for a single line.
func SanitizeStyledLine(s string) string { return sanitize(s, true, true) }

func sanitize(s string, singleLine, keepSGR bool) string {
	var b strings.Builder
	b.Grow(len(s))
	newline := func() {
		if singleLine {
			b.WriteByte(' ')
		} else {
			b.WriteByte('\n')
		}
	}
	for i := 0; i < len(s); {
		if end, sgr, ok := sequenceEnd(s, i); ok {
			if keepSGR && sgr {
				b.WriteString(s[i:end])
			}
			i = end
			continue
		}
		c := s[i]
		switch {
		case c == '\r':
			if i+1 < len(s) && s[i+1] == '\n' {
				i++
			}
			newline()
			i++
		case c == '\n':
			newline()
			i++
		case c == '\t':
			b.WriteString(strings.Repeat(" ", tabWidth))
			i++
		case c < 0x20, c == 0x7f:
			i++
		case c < utf8.RuneSelf:
			b.WriteByte(c)
			i++
		default:
			r, size := utf8.DecodeRuneInString(s[i:])
			if r == utf8.RuneError && size <= 1 {
				b.WriteString(replacement)
				i++
				continue
			}
			if isInvisible(r) {
				i += size
				continue
			}
			b.WriteString(s[i : i+size])
			i += size
		}
	}
	return b.String()
}

// isInvisible reports whether a rune must never reach the terminal even though
// it is valid UTF-8: the C1 range (terminals may decode it as a control) and
// the interlinear annotation marks.
func isInvisible(r rune) bool {
	return (r >= 0x80 && r <= 0x9f) || (r >= 0xfff9 && r <= 0xfffb)
}

// sequenceEnd reports the index just past the control sequence starting at i,
// and whether that sequence is an SGR (color) sequence. ok is false when s[i:]
// starts with an ordinary character.
//
// A sequence can start with ESC; the UTF-8 encoded C1 introducers
// (U+0090/0098/009B/009D/009E/009F) are treated the same way, because a
// terminal that decodes them as controls would act on the payload too.
func sequenceEnd(s string, i int) (end int, sgr bool, ok bool) {
	if c := s[i]; c == 0xc2 && i+1 < len(s) {
		switch s[i+1] {
		case 0x9b:
			return csiEnd(s, i+2), false, true
		case 0x90, 0x98, 0x9d, 0x9e, 0x9f:
			return stringEnd(s, i+2), false, true
		}
		return 0, false, false
	}
	if s[i] != 0x1b {
		return 0, false, false
	}
	if i+1 >= len(s) {
		// A lone ESC cannot print anything; drop it.
		return i + 1, false, true
	}
	switch s[i+1] {
	case '[':
		if end = csiEnd(s, i+2); end > i+2 && s[end-1] == 'm' {
			return end, true, true
		}
		return end, false, true
	case ']':
		return stringEnd(s, i+2), false, true
	case 'P', 'X', '^', '_':
		// DCS, SOS, PM, APC: payload runs to ST.
		return stringEnd(s, i+2), false, true
	default:
		// Short ESC sequence: intermediates (0x20-0x2F) then a final byte.
		j := i + 1
		for j < len(s) && s[j] >= 0x20 && s[j] <= 0x2f {
			j++
		}
		if j < len(s) && s[j] >= 0x30 && s[j] <= 0x7e {
			j++
		}
		return j, false, true
	}
}

// csiEnd scans a CSI body: parameter bytes, intermediate bytes, one final byte.
// An unterminated sequence swallows the rest of its line (as a terminal would
// keep waiting) but never the newline.
func csiEnd(s string, i int) int {
	for i < len(s) && s[i] >= 0x30 && s[i] <= 0x3f {
		i++
	}
	for i < len(s) && s[i] >= 0x20 && s[i] <= 0x2f {
		i++
	}
	if i < len(s) && s[i] >= 0x40 && s[i] <= 0x7e {
		return i + 1
	}
	return lineEnd(s, i)
}

// stringEnd scans an OSC/DCS/APC body up to BEL or ST. An unterminated body
// stops at the newline so one missing terminator cannot eat the whole frame.
func stringEnd(s string, i int) int {
	for j := i; j < len(s); j++ {
		switch s[j] {
		case 0x07:
			return j + 1
		case '\n':
			return j
		case 0x1b:
			if j+1 < len(s) && s[j+1] == '\\' {
				return j + 2
			}
		case 0xc2:
			if j+1 < len(s) && s[j+1] == 0x9c {
				return j + 2
			}
		}
	}
	return len(s)
}

func lineEnd(s string, i int) int {
	if j := strings.IndexByte(s[i:], '\n'); j >= 0 {
		return i + j
	}
	return len(s)
}
