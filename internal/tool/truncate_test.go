package tool

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestTruncateUnchanged(t *testing.T) {
	cases := []struct {
		text string
		max  int
	}{
		{"short", 10},
		{"short", 5},
		{"", 5},
		{"anything", 0},
		{"anything", -1},
	}
	for _, test := range cases {
		if got := Truncate(test.text, test.max); got != test.text {
			t.Errorf("Truncate(%q, %d) = %q", test.text, test.max, got)
		}
	}
}

func TestTruncateKeepsHeadAndTail(t *testing.T) {
	text := strings.Repeat("a", 30) + strings.Repeat("z", 30)
	got := Truncate(text, 20)
	if !strings.HasPrefix(got, strings.Repeat("a", 10)) {
		t.Errorf("head = %q", got)
	}
	if !strings.HasSuffix(got, strings.Repeat("z", 10)) {
		t.Errorf("tail = %q", got)
	}
	marker := fmt.Sprintf("\n… [truncated %d chars] …\n", 40)
	if !strings.Contains(got, marker) {
		t.Errorf("marker missing: %q", got)
	}
	if retained := len(got) - len(marker); retained != 20 {
		t.Errorf("retained = %d, want 20", retained)
	}
}

func TestTruncateDoesNotSplitUTF8(t *testing.T) {
	text := strings.Repeat("中", 30)
	got := Truncate(text, 21)
	if !utf8.ValidString(got) {
		t.Errorf("invalid UTF-8: %q", got)
	}
	if !strings.HasPrefix(got, "中") || !strings.HasSuffix(got, "中") {
		t.Errorf("head/tail = %q", got)
	}
	start := strings.Index(got, "\n… [truncated")
	end := strings.Index(got, "…\n")
	if start < 0 || end < start {
		t.Fatalf("marker missing: %q", got)
	}
	retained := start + len(got) - (end + len("…\n"))
	if retained > 21 {
		t.Errorf("retained = %d, want <= 21: %q", retained, got)
	}
}

func TestTruncateTinyLimit(t *testing.T) {
	got := Truncate("中文", 1)
	if !utf8.ValidString(got) {
		t.Errorf("invalid UTF-8: %q", got)
	}
	if !strings.Contains(got, "[truncated") {
		t.Errorf("marker missing: %q", got)
	}
}
