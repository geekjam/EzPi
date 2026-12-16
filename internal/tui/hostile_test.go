package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"

	"github.com/geekjam/ezpi/internal/pi"
	"github.com/geekjam/ezpi/internal/text"
	"github.com/geekjam/ezpi/internal/tui/picker"
	"github.com/geekjam/ezpi/internal/tui/render"
)

const hostileCorpusDir = "../../testdata/tui/hostile"

func hostileCorpus(t *testing.T) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(hostileCorpusDir)
	if err != nil {
		t.Fatalf("read corpus: %v", err)
	}
	corpus := make(map[string]string, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".txt") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(hostileCorpusDir, entry.Name()))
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

// TestViewClampsEveryLine is the exit invariant of the frame: whatever bytes
// reached the transcript, every row of View() must be valid UTF-8, at most the
// terminal width, free of control characters after styling is stripped, and
// closed with a reset when it carries style (Standards.md §9.2).
func TestViewClampsEveryLine(t *testing.T) {
	corpus := hostileCorpus(t)
	for name, body := range corpus {
		for _, width := range []int{20, 40, 80} {
			t.Run(name+"/"+intString(width), func(t *testing.T) {
				app := New(Options{Theme: testTheme(t)})
				app.resize(width, 24)
				// Drop the startup header so the corpus is what fills the frame.
				app.transcript = NewTranscript(app.theme)
				app.transcript.Add(&Entry{Kind: EntryHeader, Text: body})
				app.transcript.Add(&Entry{Kind: EntryUser, Text: body})
				app.transcript.Add(&Entry{Kind: EntryAssistant, Text: body})
				app.transcript.Add(&Entry{Kind: EntryThinking, Text: body})
				app.transcript.Add(&Entry{Kind: EntryNote, Text: body})
				app.transcript.Add(&Entry{Kind: EntryTool, Tool: render.ToolCall{
					Name: "bash", Command: body, Output: body, LogPath: body,
				}})
				app.transcript.Add(&Entry{Kind: EntryTool, Tool: render.ToolCall{
					Name: "read", DisplayTitle: body, DisplayLines: strings.Split(body, "\n"),
				}})
				app.editor.SetText(body)
				app.note(body)
				app.spinner.SetMessage(body)

				assertFrameSafe(t, app.View().Content, width)
			})
		}
	}
}

// TestViewClampsEveryLineWithComponent covers the same invariant for a docked
// extension component, which hands back lines the TUI did not render.
func TestViewClampsEveryLineWithComponent(t *testing.T) {
	for name, body := range hostileCorpus(t) {
		for _, width := range []int{20, 40, 80} {
			t.Run(name+"/"+intString(width), func(t *testing.T) {
				app := New(Options{Theme: testTheme(t)})
				app.resize(width, 24)
				app.transcript = NewTranscript(app.theme)
				app.transcript.Add(&Entry{Kind: EntryNote, Text: "output"})
				app.mountComponent(&ComponentRequest{Spec: ComponentSpec{
					Title:  body,
					Render: func(int, int) ([]string, error) { return strings.Split(body, "\n"), nil },
				}})
				assertFrameSafe(t, app.View().Content, width)
			})
		}
	}
}

// TestViewClampsOverlayPickers covers the modal rows, which mix theme colors
// with labels that may come from a session file or a model name.
func TestViewClampsOverlayPickers(t *testing.T) {
	hostile := "line\r\n\x1b[2J\x1b]0;t\x07weird \u009b31m 👨‍👩‍👧‍👦"
	for _, width := range []int{20, 40, 80} {
		app := New(Options{Theme: testTheme(t)})
		app.resize(width, 20)
		list := picker.NewList("Select")
		list.SetItems([]picker.Item{
			{ID: "a", Label: hostile, Description: hostile, Badge: hostile},
			{ID: "b", Label: "plain"},
		})
		app.trustPick = list
		app.overlay = overlayTrust
		assertFrameSafe(t, app.View().Content, width)
	}
}

// TestViewClampsSessionTree covers the tree overlay, whose row text is built
// from arbitrary session entries.
func TestViewClampsSessionTree(t *testing.T) {
	hostile := "message\r\n\x1b[31mred\x1b[0m \u009b31m 👨‍👩‍👧‍👦"
	entries := []*pi.Entry{
		{ID: "1", Type: pi.EntryTypeMessage, Message: &pi.Message{
			Role:    pi.RoleUser,
			Content: []pi.ContentBlock{{Type: pi.BlockText, Text: hostile}},
		}},
		{ID: "2", Type: pi.EntryTypeMessage, Message: &pi.Message{
			Role:    pi.RoleAssistant,
			Content: []pi.ContentBlock{{Type: pi.BlockText, Text: hostile}},
		}},
	}
	for _, width := range []int{20, 40, 80} {
		app := New(Options{Theme: testTheme(t)})
		app.resize(width, 20)
		app.tree = picker.NewTree(entries, "2", nil, "all")
		app.overlay = overlayTree
		assertFrameSafe(t, app.View().Content, width)
	}
}

// assertFrameSafe checks the frame invariants (see TestViewClampsEveryLine).
func assertFrameSafe(t *testing.T, content string, width int) {
	t.Helper()
	lines := strings.Split(content, "\n")
	if len(lines) == 0 {
		t.Fatal("empty frame")
	}
	for i, line := range lines {
		if !utf8.ValidString(line) {
			t.Errorf("line %d: invalid UTF-8: %q", i, line)
		}
		if got := text.Width(line); got > width {
			t.Errorf("line %d: width %d > %d: %q", i, got, width, line)
		}
		if !frameSafeAfterStrip(line) {
			t.Errorf("line %d: control character left: %q", i, line)
		}
		if strings.ContainsRune(line, 0x1b) && !strings.HasSuffix(line, styleReset) {
			t.Errorf("line %d: styled row without a reset: %q", i, line)
		}
	}
}

// frameSafeAfterStrip reports whether the unstyled text holds nothing a
// terminal would act on: no C0/C1/DEL and no escape introducer.
func frameSafeAfterStrip(line string) bool {
	for _, r := range ansi.Strip(line) {
		if r == '\t' || r == '\n' {
			continue
		}
		if r == 0x1b || r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			return false
		}
	}
	return true
}

// intString formats a small non-negative int for subtest names.
func intString(value int) string {
	if value == 0 {
		return "0"
	}
	var digits []byte
	for value > 0 {
		digits = append([]byte{byte('0' + value%10)}, digits...)
		value /= 10
	}
	return string(digits)
}
