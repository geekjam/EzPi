package render

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"

	"github.com/geekjam/ezpi/internal/text"
)

// hostileDir is the corpus of bytes a terminal must never be trusted with:
// stray carriage returns, escape sequences (complete and not), encoded C1,
// invalid UTF-8, ZWJ emoji, combining marks, tabs, and bidi overrides.
const hostileDir = "../../../testdata/tui/hostile"

// hostileWidths are the terminal widths the corpus is rendered at.
var hostileWidths = []int{20, 40, 80}

func hostileCorpus(t *testing.T) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(hostileDir)
	if err != nil {
		t.Fatalf("read corpus: %v", err)
	}
	corpus := make(map[string]string, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".txt") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(hostileDir, entry.Name()))
		if err != nil {
			t.Fatalf("read %s: %v", entry.Name(), err)
		}
		corpus[entry.Name()] = string(data)
	}
	if len(corpus) == 0 {
		t.Fatal("the hostile corpus is empty")
	}
	return corpus
}

// TestHostileCorpusFitsEveryEntryPoint renders each corpus file at each width
// through every block type and asserts the invariants a frame needs: valid
// UTF-8, no line wider than the terminal, and no control character left after
// the styling is stripped.
func TestHostileCorpusFitsEveryEntryPoint(t *testing.T) {
	corpus := hostileCorpus(t)
	entries := []struct {
		name string
		fn   func(s string, width int) string
	}{
		{"Markdown", func(s string, width int) string { return Markdown(nil, s, width) }},
		{"Note", func(s string, width int) string { return Note(nil, s, width) }},
		{"UserMessage", func(s string, width int) string { return UserMessage(nil, s, width) }},
		{"Thinking expanded", func(s string, width int) string {
			return Thinking(nil, s, width, true, false, "ctrl+o")
		}},
		{"Thinking collapsed", func(s string, width int) string {
			return Thinking(nil, s, width, false, false, "ctrl+o")
		}},
		{"Tool collapsed", func(s string, width int) string {
			return Tool(nil, ToolCall{Name: "bash", Command: s, Output: s}, width, false, "ctrl+o")
		}},
		{"Tool expanded", func(s string, width int) string {
			return Tool(nil, ToolCall{Name: "bash", Command: s, Output: s}, width, true, "ctrl+o")
		}},
		{"Tool display", func(s string, width int) string {
			return Tool(nil, ToolCall{
				Name:         "read",
				DisplayTitle: s,
				DisplayLines: strings.Split(s, "\n"),
			}, width, false, "ctrl+o")
		}},
		{"Tool error", func(s string, width int) string {
			return Tool(nil, ToolCall{Name: "bash", Command: s, Output: s, ExitCode: 2, LogPath: s, Detached: true}, width, false, "ctrl+o")
		}},
	}
	for name, body := range corpus {
		for _, width := range hostileWidths {
			for _, entry := range entries {
				out := entry.fn(body, width)
				assertSafeLines(t, name+"/"+entry.name, out, width)
			}
		}
	}
}

// TestHostileCorpusSpinnerKeepsWidth covers the working line, whose activity
// phrase is a bash command and therefore untrusted.
func TestHostileCorpusSpinnerKeepsWidth(t *testing.T) {
	for name, body := range hostileCorpus(t) {
		for _, width := range hostileWidths {
			spinner := NewSpinner("")
			spinner.SetMessage(body)
			assertSafeLines(t, name+"/spinner", spinner.Line(nil, width, 3_000_000_000), width)
		}
	}
}

// TestHostileCorpusWidthTable makes sure the corpus really exercises the width
// metric: a ZWJ family must be measured wider than its grapheme width.
func TestHostileCorpusWidthTable(t *testing.T) {
	body := "👨‍👩‍👧‍👦"
	if got := text.Width(body); got != 8 {
		t.Fatalf("Width(%q) = %d, want 8", body, got)
	}
}

// assertSafeLines checks the frame invariants line by line.
func assertSafeLines(t *testing.T, label, out string, width int) {
	t.Helper()
	for i, line := range strings.Split(out, "\n") {
		if !utf8.ValidString(line) {
			t.Errorf("%s line %d: invalid UTF-8 %q", label, i, line)
		}
		if got := text.Width(line); got > width {
			t.Errorf("%s line %d: width %d > %d: %q", label, i, got, width, line)
		}
		if hasControl(ansi.Strip(line)) {
			t.Errorf("%s line %d: control character left: %q", label, i, line)
		}
	}
}

// hasControl reports whether s still holds a byte or rune a terminal would act
// on: ESC, C0, DEL, C1, or an invalid byte.
func hasControl(s string) bool {
	if !utf8.ValidString(s) {
		return true
	}
	for _, r := range s {
		if r == '\n' || r == '\t' {
			continue
		}
		if r == 0x1b || r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			return true
		}
	}
	return false
}
