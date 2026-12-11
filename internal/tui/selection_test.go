package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestSelectionText(t *testing.T) {
	lines := []string{"alpha beta     ", "gamma delta", "epsilon"}
	tests := []struct {
		name   string
		anchor selPoint
		focus  selPoint
		want   string
	}{
		{
			name:   "across lines",
			anchor: selPoint{line: 0, start: 6, end: 9},
			focus:  selPoint{line: 2, start: 0, end: 3},
			want:   "beta\ngamma delta\neps",
		},
		{
			name:   "reverse drag",
			anchor: selPoint{line: 2, start: 0, end: 3},
			focus:  selPoint{line: 0, start: 6, end: 9},
			want:   "beta\ngamma delta\neps",
		},
		{
			name:   "whole line trims padding",
			anchor: selPoint{line: 0},
			focus:  selPoint{line: 0, start: 15, end: 15},
			want:   "alpha beta",
		},
		{
			name:   "same cell is empty",
			anchor: selPoint{line: 1, start: 0, end: 1},
			focus:  selPoint{line: 1, start: 0, end: 1},
			want:   "",
		},
		{
			name:   "whitespace only",
			anchor: selPoint{line: 0, start: 10, end: 11},
			focus:  selPoint{line: 0, start: 13, end: 14},
			want:   "",
		},
		{
			name:   "clamps to content",
			anchor: selPoint{line: 0},
			focus:  selPoint{line: 99, start: 0, end: 5},
			want:   "alpha beta\ngamma delta\nepsil",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sel := selection{anchor: tt.anchor, focus: tt.focus}
			if got := sel.text(lines); got != tt.want {
				t.Errorf("text() = %q; want %q", got, tt.want)
			}
		})
	}
}

func TestSelectionTextStripsBlockChrome(t *testing.T) {
	tests := []struct{ name, line, want string }{
		{"tool header", "│ $ ls", "$ ls"},
		{"tool output", "│   ok ezpi", "ok ezpi"},
		{"tool close", "└ exit 0 · 4.1s", "exit 0 · 4.1s"},
		{"note", "· Worked for 4.1s", "Worked for 4.1s"},
		{"thinking", "◇ Thinking · 3 lines", "Thinking · 3 lines"},
		{"styled note", "\x1b[38;5;240m· Worked for 4.1s\x1b[0m", "Worked for 4.1s"},
		{"plain line", "no chrome", "no chrome"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lines := []string{tt.line}
			width := ansi.StringWidth(tt.line)
			sel := selection{
				anchor: selPoint{line: 0, start: 0, end: 1},
				focus:  selPoint{line: 0, start: width, end: width},
			}
			if got := sel.text(lines); got != tt.want {
				t.Errorf("text() = %q; want %q", got, tt.want)
			}
		})
	}
}

func TestSelectionTextKeepsChromeForMidLineStart(t *testing.T) {
	line := "· Worked for 4.1s"
	sel := selection{
		anchor: selPoint{line: 0, start: 2, end: 3},
		focus:  selPoint{line: 0, start: 5, end: 6},
	}
	if got := sel.text([]string{line}); got != "Work" {
		t.Errorf("mid-line selection = %q; want %q", got, "Work")
	}
}

func TestSelectionTextWideChars(t *testing.T) {
	line := "你好世界"
	start := selPoint{line: 0, start: cellStart(t, line, 1), end: cellEnd(t, line, 1)}
	focus := selPoint{line: 0, start: cellStart(t, line, 3), end: cellEnd(t, line, 3)}
	sel := selection{anchor: start, focus: focus}
	if got := sel.text([]string{line}); got != "你好" {
		t.Errorf("wide-char selection = %q; want 你好", got)
	}
}

func TestCellRange(t *testing.T) {
	tests := []struct {
		line      string
		col       int
		wantStart int
		wantEnd   int
	}{
		{"你好世界", 1, 0, 2},
		{"你好世界", 7, 6, 8},
		{"ab", 5, 2, 2},
		{"", 0, 0, 0},
		{"ab", -1, 0, 1},
	}
	for _, tt := range tests {
		start, end := cellRange(tt.line, tt.col)
		if start != tt.wantStart || end != tt.wantEnd {
			t.Errorf("cellRange(%q, %d) = (%d,%d); want (%d,%d)",
				tt.line, tt.col, start, end, tt.wantStart, tt.wantEnd)
		}
	}
}

func TestSelectionWordRange(t *testing.T) {
	tests := []struct {
		line     string
		col      int
		wantFrom int
		wantTo   int
		wantOK   bool
	}{
		{"path/to/file.go", 3, 0, 15, true},
		{"hello, world", 0, 0, 5, true},
		{"hello, world", 5, 5, 6, true},
		{"a -- b", 3, 2, 4, true},
		{"你好,世界", 0, 0, 4, true},
		{"hello", 99, 0, 0, false},
	}
	for _, tt := range tests {
		from, to, ok := wordRange(tt.line, tt.col)
		if ok != tt.wantOK || from != tt.wantFrom || to != tt.wantTo {
			t.Errorf("wordRange(%q, %d) = (%d,%d,%v); want (%d,%d,%v)",
				tt.line, tt.col, from, to, ok, tt.wantFrom, tt.wantTo, tt.wantOK)
		}
	}
}

func TestSelectionOrdered(t *testing.T) {
	if _, _, ok := (&selection{}).ordered(); ok {
		t.Error("empty selection must not be ordered")
	}
	sel := selection{
		anchor: selPoint{line: 2, start: 4, end: 5},
		focus:  selPoint{line: 0, start: 1, end: 2},
	}
	start, end, ok := sel.ordered()
	if !ok || start.line != 0 || end.line != 2 {
		t.Errorf("ordered() = %+v %+v %v", start, end, ok)
	}
	if !sel.active() {
		t.Error("selection with a range must be active")
	}
}

func TestHighlightSelection(t *testing.T) {
	line := "\x1b[31mhello\x1b[0m world"
	out := highlightSelection(line, 0, 5)
	if stripANSI(out) != stripANSI(line) {
		t.Errorf("highlight stripped text: %q", stripANSI(out))
	}
	if !strings.Contains(out, selectionReverseOn) || !strings.Contains(out, selectionReverseOff) {
		t.Errorf("highlight missing reverse markers: %q", out)
	}
	if visibleWidth(out) != visibleWidth(line) {
		t.Errorf("highlight changed width: %d != %d", visibleWidth(out), visibleWidth(line))
	}

	mid := highlightSelection(line, 6, 11)
	if stripANSI(mid) != stripANSI(line) {
		t.Errorf("mid highlight stripped text: %q", stripANSI(mid))
	}
	if !strings.Contains(mid, selectionReverseOn) {
		t.Errorf("mid highlight missing reverse marker: %q", mid)
	}

	if unchanged := highlightSelection(line, 0, 0); unchanged != line {
		t.Errorf("empty range must pass through: %q", unchanged)
	}
}

func cellStart(t *testing.T, line string, col int) int {
	t.Helper()
	start, _ := cellRange(line, col)
	return start
}

func cellEnd(t *testing.T, line string, col int) int {
	t.Helper()
	_, end := cellRange(line, col)
	return end
}
