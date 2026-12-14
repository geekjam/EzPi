package text

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSanitize(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"plain", "hello world", "hello world"},
		{"lf kept", "a\nb", "a\nb"},
		{"crlf", "a\r\nb", "a\nb"},
		{"cr only", "10%\r50%\r100%", "10%\n50%\n100%"},
		{"tab", "a\tb", "a    b"},
		{"sgr stripped", "\x1b[31mred\x1b[0m", "red"},
		{"csi cursor", "a\x1b[2Kb", "ab"},
		{"csi private", "a\x1b[?25lb", "ab"},
		{"csi interrupted by text", "a\x1b[1 zz", "az"},
		{"osc hyperlink", "\x1b]8;;http://x\x1b\\link\x1b]8;;\x1b\\", "link"},
		{"osc bel", "\x1b]0;title\x07text", "text"},
		{"unterminated osc stops at lf", "a\x1b]0;title\nb", "a\nb"},
		{"unterminated osc to end", "a\x1b]0;title", "a"},
		{"unterminated dcs", "a\x1bP1;2;3q####", "a"},
		{"dcs terminated", "a\x1bPq####\x1b\\b", "ab"},
		{"apc", "a\x1b_G\x1b\\b", "ab"},
		{"unterminated csi", "a\x1b[1;2", "a"},
		{"csi utf8 introducer", "a\u009b31mb", "ab"},
		{"csi utf8 introducer unterminated", "a\u009b1;2", "a"},
		{"string utf8 introducer", "a\u009dtitle\u009cb", "ab"},
		{"esc charset", "a\x1b(Bb", "ab"},
		{"lone esc", "a\x1b", "a"},
		{"c0 dropped", "a\x00\x07b", "ab"},
		{"del dropped", "a\x7fb", "ab"},
		{"cr character is not a line", "a\rb", "a\nb"},
		{"c1 encoded", "a\u009b\u009bb", "a"},
		{"c1 bare lens truncation", "a\xc2\x85b", "ab"},
		{"interlinear annotation", "a\ufff9b\ufffbc", "abc"},
		{"bad utf8", "a\xe6b", "a\uFFFDb"},
		{"lone continuation", "a\xadb", "a\uFFFDb"},
		{"utf8 intact", "中文", "中文"},
		{"emoji intact", "👨‍👩‍👧‍👦", "👨‍👩‍👧‍👦"},
		{"bidi kept", "a\u202eb", "a\u202eb"},
		{"empty", "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Sanitize(tc.in)
			if got != tc.want {
				t.Fatalf("Sanitize(%q) = %q, want %q", tc.in, got, tc.want)
			}
			if !utf8.ValidString(got) {
				t.Fatalf("Sanitize(%q) is not valid UTF-8: %q", tc.in, got)
			}
			if hasControl(got) {
				t.Fatalf("Sanitize(%q) still holds control characters: %q", tc.in, got)
			}
		})
	}
}

func TestSanitizeLine(t *testing.T) {
	tests := []struct{ in, want string }{
		{"a\nb", "a b"},
		{"a\r\nb", "a b"},
		{"10%\r50%", "10% 50%"},
		{"\x1b[31mred\x1b[0m", "red"},
		{"\u009b", ""},
	}
	for _, tc := range tests {
		if got := SanitizeLine(tc.in); got != tc.want {
			t.Fatalf("SanitizeLine(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestSanitizeStyledKeepsSGR(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"sgr kept", "\x1b[31mred\x1b[0m", "\x1b[31mred\x1b[0m"},
		{"truecolor kept", "\x1b[38;2;10;20;30mx\x1b[0m", "\x1b[38;2;10;20;30mx\x1b[0m"},
		{"cursor still dropped", "a\x1b[2Kb", "ab"},
		{"osc still dropped", "\x1b]0;t\x07x", "x"},
		{"cr still folds", "a\rb", "a\nb"},
		{"tab still expands", "a\tb", "a    b"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := SanitizeStyled(tc.in); got != tc.want {
				t.Fatalf("SanitizeStyled(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

// hasControl reports whether s holds a C0 (except tab, newline), C1, DEL, or
// invalid byte, plus the unterminated escape that would swallow following rows.
func hasControl(s string) bool {
	if !utf8.ValidString(s) {
		return true
	}
	for _, r := range s {
		switch {
		case r == '\n' || r == '\t':
		case r < 0x20, r == 0x7f, r >= 0x80 && r <= 0x9f:
			return true
		}
	}
	return strings.ContainsRune(s, 0x1b)
}

func TestSanitizeLongInputUnchanged(t *testing.T) {
	in := strings.Repeat("中文 abc\n", 500)
	got := Sanitize(in)
	if got != in {
		t.Fatalf("plain text was rewritten")
	}
}
