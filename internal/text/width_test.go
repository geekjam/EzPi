package text

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

// ansiWidth is the upstream metric Width must stay identical to.
func ansiWidth(s string) int { return ansi.StringWidthWc(s) }

func TestWidth(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want int
	}{
		{"ascii", "hello", 5},
		{"empty", "", 0},
		{"cjk", "中文", 4},
		{"combining mark", "e\u0301", 1},
		{"zwj family sums codepoints", "👨‍👩‍👧‍👦", 8},
		{"single emoji", "🙂", 2},
		{"regional indicator flag", "🇨🇳", 2},
		{"sgr ignored", "\x1b[31mred\x1b[0m", 3},
		{"tab counts as zero", "\t", 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Width(tc.in); got != tc.want {
				t.Fatalf("Width(%q) = %d, want %d", tc.in, got, tc.want)
			}
			if got := Width(tc.in); got != ansiWidth(tc.in) {
				t.Fatalf("Width and ansi.WcWidth disagree on %q", tc.in)
			}
		})
	}
}

func TestTruncate(t *testing.T) {
	tests := []struct {
		name  string
		in    string
		width int
		tail  string
		want  string
	}{
		{"fits", "hello", 5, "…", "hello"},
		{"zero width", "hello", 0, "…", ""},
		{"negative width", "hello", -2, "…", ""},
		{"ascii cut", "hello world", 8, "…", "hello w…"},
		{"cjk cut on boundary", "中文中文", 5, "…", "中文…"},
		{"cjk exact", "中文中文", 4, "…", "中…"},
		{"zwj never split", "👨‍👩‍👧‍👦abcdef", 6, "…", "…"},
		{"zwj kept when it fits", "👨‍👩‍👧‍👦", 8, "…", "👨‍👩‍👧‍👦"},
		{"tail only", "abcdef", 1, "…", "…"},
		{"no tail", "abcdef", 3, "", "abc"},
		{"ansi preserved", "\x1b[31mabcdef\x1b[0m", 4, "…", "\x1b[31mabc…\x1b[0m"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Truncate(tc.in, tc.width, tc.tail)
			if got != tc.want {
				t.Fatalf("Truncate(%q, %d, %q) = %q, want %q", tc.in, tc.width, tc.tail, got, tc.want)
			}
			if tc.width > 0 && Width(got) > tc.width {
				t.Fatalf("Truncate(%q, %d) = %q is %d cells wide", tc.in, tc.width, got, Width(got))
			}
			if !utf8.ValidString(got) {
				t.Fatalf("Truncate(%q) is not valid UTF-8: %q", tc.in, got)
			}
		})
	}
}

func TestCut(t *testing.T) {
	tests := []struct {
		name        string
		in          string
		left, right int
		want        string
	}{
		{"ascii", "abcdef", 2, 4, "cd"},
		{"whole", "abcdef", 0, 6, "abcdef"},
		{"empty", "abcdef", 3, 3, ""},
		{"wide chars", "中文中文", 2, 6, "文中"},
		{"wide char straddles left", "中文", 1, 3, ""},
		{"wide char aligned", "中文", 2, 4, "文"},
		{"ansi kept inside", "\x1b[31mabcdef\x1b[0m", 2, 4, "\x1b[31mcd"},
		{"past end", "ab", 1, 9, "b"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Cut(tc.in, tc.left, tc.right); got != tc.want {
				t.Fatalf("Cut(%q, %d, %d) = %q, want %q", tc.in, tc.left, tc.right, got, tc.want)
			}
		})
	}
}

func TestPadRight(t *testing.T) {
	if got := PadRight("ab", 5); got != "ab   " {
		t.Fatalf("PadRight = %q", got)
	}
	if got := PadRight("中文", 4); got != "中文" {
		t.Fatalf("PadRight wide = %q", got)
	}
	if got := PadRight("abcd", 2); got != "abcd" {
		t.Fatalf("PadRight does not cut: %q", got)
	}
}

func TestWrap(t *testing.T) {
	tests := []struct {
		name  string
		in    string
		width int
		want  []string
	}{
		{"fits", "hello", 5, []string{"hello"}},
		{"words", "aaa bbb ccc", 7, []string{"aaa bbb", "ccc"}},
		{"long word", "aaaaaaaaaa", 4, []string{"aaaa", "aaaa", "aa"}},
		{"cjk", "中文中文中文", 5, []string{"中文", "中文", "中文"}},
		{"newlines kept", "a\nb", 10, []string{"a", "b"}},
		{"blank line kept", "a\n\nb", 10, []string{"a", "", "b"}},
		{"zwj hard break", "👨‍👩‍👧‍👦", 5, []string{"👨\u200d👩‍", "👧\u200d👦"}},
		{"ansi kept", "\x1b[31mred red red red\x1b[0m", 5, []string{"\x1b[31mred", "red", "red", "red\x1b[0m"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Wrap(tc.in, tc.width)
			if len(got) != len(tc.want) {
				t.Fatalf("Wrap(%q, %d) = %q, want %q", tc.in, tc.width, got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("Wrap(%q, %d) = %q, want %q", tc.in, tc.width, got, tc.want)
				}
			}
			for _, line := range got {
				if Width(line) > tc.width {
					t.Fatalf("Wrap(%q, %d) line %q is %d cells wide", tc.in, tc.width, line, Width(line))
				}
			}
		})
	}
}

func TestWrapPreservesText(t *testing.T) {
	in := strings.Repeat("word ", 200)
	lines := Wrap(in, 33)
	got := strings.ReplaceAll(strings.Join(lines, " "), " ", "")
	want := strings.ReplaceAll(in, " ", "")
	if got != want {
		t.Fatalf("Wrap lost text: got %d bytes, want %d", len(got), len(want))
	}
}
