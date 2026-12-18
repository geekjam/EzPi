package tui

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/geekjam/ezpi/internal/tui/render"
)

func testTheme(t *testing.T) *Theme {
	t.Helper()
	theme, err := ParseTheme([]byte(`{
		"name": "test",
		"colors": {
			"text": "#dddddd", "muted": "#888888", "dim": "#666666",
			"userMessageBg": "#223344", "userMessageText": "#eeeeee",
			"toolTitle": "#cccccc", "toolOutput": "#aaaaaa",
			"thinkingText": "#999999", "mdHeading": "#ffcc00",
			"mdCodeBlock": "#88ff88", "error": "#ff5555", "warning": "#ffaa00",
			"borderMuted": "#555555"
		}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	return theme
}

func TestTranscriptFoldStateMachine(t *testing.T) {
	tr := NewTranscript(testTheme(t))
	tr.SetSize(60, 10)
	assistant := tr.Add(&Entry{Kind: EntryAssistant, Text: "hello"})
	failed := tr.Add(&Entry{Kind: EntryTool, Tool: render.ToolCall{Command: "false", IsError: true, ExitCode: 1, Output: "boom"}})
	ok := tr.Add(&Entry{Kind: EntryTool, Tool: render.ToolCall{Command: "true", Output: "fine"}})

	if !tr.Expanded(failed) {
		t.Error("failed tool calls must auto-expand")
	}
	if tr.Expanded(ok) {
		t.Error("successful tool calls start collapsed")
	}
	if tr.Expanded(assistant) {
		t.Error("assistant text is not foldable")
	}

	tr.ToggleAll()
	if !tr.Expanded(ok) || !tr.Expanded(assistant) {
		t.Error("ctrl+o must expand everything")
	}

	tr.ToggleAll()
	if tr.Expanded(ok) {
		t.Error("second ctrl+o must collapse everything")
	}
	if !tr.Expanded(failed) {
		t.Error("failed tool calls stay expanded after collapsing")
	}

	tr.ToggleEntry(failed)
	if tr.Expanded(failed) {
		t.Error("a per-entry toggle must win over auto-expand")
	}
	tr.ToggleAll()
	if !tr.Expanded(failed) {
		t.Error("global toggle clears per-entry overrides")
	}
}

func TestTranscriptKeepsAnchorWhenAddingEntries(t *testing.T) {
	tr := NewTranscript(testTheme(t))
	tr.SetSize(40, 4)
	for i := 0; i < 10; i++ {
		tr.Add(&Entry{Kind: EntryNote, Text: strings.Repeat("line ", i+1)})
	}
	tr.ScrollLines(-6)
	if tr.Follow() {
		t.Fatal("scrolling up must stop following")
	}
	before := tr.View()
	tr.Add(&Entry{Kind: EntryNote, Text: "new entry"})
	after := tr.View()
	if before != after {
		t.Errorf("view moved while scrolled up:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	tr.ScrollToBottom()
	if !tr.Follow() {
		t.Error("ScrollToBottom must resume following")
	}
	view := tr.View()
	if !strings.Contains(view, "new entry") {
		t.Errorf("tail must show the new entry:\n%s", view)
	}
}

func TestTranscriptFollowShowsTail(t *testing.T) {
	tr := NewTranscript(testTheme(t))
	tr.SetSize(40, 3)
	for i := 0; i < 6; i++ {
		tr.Add(&Entry{Kind: EntryNote, Text: "entry " + string(rune('a'+i))})
	}
	view := tr.View()
	if !strings.Contains(view, "entry f") {
		t.Errorf("following view must end at the tail:\n%s", view)
	}
	if strings.Count(view, "\n") != 2 {
		t.Errorf("view height must be 3 lines, got %q", view)
	}
}

func TestTranscriptStreamingAppendsToLastEntry(t *testing.T) {
	tr := NewTranscript(testTheme(t))
	tr.SetSize(60, 10)
	tr.AppendText(EntryAssistant, "Hello")
	tr.AppendText(EntryAssistant, " world")
	if tr.Len() != 1 {
		t.Fatalf("streaming must extend the last block, got %d entries", tr.Len())
	}
	if got := tr.Entry(0).Text; got != "Hello world" {
		t.Errorf("text = %q", got)
	}
	tr.AppendText(EntryThinking, "thinking")
	if tr.Len() != 2 {
		t.Errorf("a different kind starts a new block")
	}
}

func TestTranscriptRerendersOnWidthChange(t *testing.T) {
	tr := NewTranscript(testTheme(t))
	tr.SetSize(80, 20)
	tr.Add(&Entry{Kind: EntryNote, Text: strings.Repeat("word ", 30)})
	wide := tr.TotalLines()
	tr.SetSize(24, 20)
	narrow := tr.TotalLines()
	if narrow <= wide {
		t.Errorf("narrower width must wrap more: wide=%d narrow=%d", wide, narrow)
	}
}

func TestTranscriptToolUpdate(t *testing.T) {
	tr := NewTranscript(testTheme(t))
	tr.SetSize(60, 10)
	index := tr.Add(&Entry{Kind: EntryTool, Tool: render.ToolCall{Command: "ls", Output: "one"}})
	if !strings.Contains(tr.View(), "one") {
		t.Fatalf("initial output missing:\n%s", tr.View())
	}
	tr.UpdateTool(index, render.ToolCall{Command: "ls", Output: "one\ntwo\nthree\nfour"})
	view := tr.View()
	if !strings.Contains(view, "four") {
		t.Errorf("updated tail missing:\n%s", view)
	}
	if !strings.Contains(view, "1 earlier line") {
		t.Errorf("collapsed hint missing:\n%s", view)
	}
}

func TestTranscriptEmpty(t *testing.T) {
	tr := NewTranscript(testTheme(t))
	tr.SetSize(20, 5)
	if tr.View() != "" {
		t.Errorf("empty transcript renders nothing, got %q", tr.View())
	}
	tr.ScrollLines(-3)
	tr.ScrollPage(1)
	tr.ScrollToTop()
	tr.ScrollToBottom()
}

func TestTranscriptVisibleLines(t *testing.T) {
	tr := NewTranscript(testTheme(t))
	tr.SetSize(40, 4)
	for i := 0; i < 10; i++ {
		tr.Add(&Entry{Kind: EntryNote, Text: fmt.Sprintf("entry %d", i)})
	}
	visible, first := tr.VisibleLines()
	if len(visible) != 4 {
		t.Fatalf("visible lines = %d, want 4", len(visible))
	}
	if first != 6 {
		t.Errorf("first = %d, want 6 (tail)", first)
	}
	if got := strings.Split(tr.View(), "\n"); len(got) != len(visible) {
		t.Errorf("View has %d lines, VisibleLines has %d", len(got), len(visible))
	}

	tr.ScrollLines(-3)
	visible, first = tr.VisibleLines()
	if first != 3 || len(visible) != 4 {
		t.Errorf("after scroll: first=%d len=%d; want 3/4", first, len(visible))
	}
	if got := strings.Split(tr.View(), "\n"); len(got) != len(visible) {
		t.Errorf("scrolled View has %d lines, VisibleLines has %d", len(got), len(visible))
	}
	if !strings.Contains(stripANSI(strings.Join(visible, "\n")), "entry 3") {
		t.Errorf("first visible line missing:\n%s", strings.Join(visible, "\n"))
	}
}

func TestTranscriptReArmsFollowAtBottom(t *testing.T) {
	tr := NewTranscript(testTheme(t))
	tr.SetSize(40, 4)
	for i := 0; i < 10; i++ {
		tr.Add(&Entry{Kind: EntryNote, Text: strings.Repeat("line ", i+1)})
	}
	tr.ScrollLines(-6)
	if tr.Follow() {
		t.Fatal("scrolling up must stop following")
	}
	tr.ScrollLines(100)
	if !tr.Follow() {
		t.Fatal("scrolling back to the bottom must resume following")
	}
	tr.Add(&Entry{Kind: EntryNote, Text: "newest"})
	view := strings.TrimRight(stripANSI(tr.View()), "\n")
	if !strings.HasSuffix(view, "newest") {
		t.Errorf("followed view must end at the newest entry:\n%s", view)
	}
}

func TestTranscriptScrollPageBackToBottomRearms(t *testing.T) {
	tr := NewTranscript(testTheme(t))
	tr.SetSize(40, 6)
	for i := 0; i < 30; i++ {
		tr.Add(&Entry{Kind: EntryNote, Text: fmt.Sprintf("entry %d", i)})
	}
	tr.ScrollPage(-1)
	if tr.Follow() {
		t.Fatal("page up must stop following")
	}
	tr.ScrollPage(1)
	if !tr.Follow() {
		t.Fatal("page down back to the bottom must resume following")
	}
}

func TestTranscriptScrollKeepsFollowingWhenContentFits(t *testing.T) {
	tr := NewTranscript(testTheme(t))
	tr.SetSize(40, 20)
	tr.Add(&Entry{Kind: EntryNote, Text: "only entry"})
	tr.ScrollLines(-3)
	if !tr.Follow() {
		t.Fatal("scrolling a non-overflowing transcript must keep following")
	}
	tr.ScrollPage(1)
	if !tr.Follow() {
		t.Fatal("page down at the tail must keep following")
	}
	tr.ScrollToTop()
	if tr.Follow() {
		t.Fatal("ScrollToTop must stop following")
	}
	tr.ScrollToBottom()
	if !tr.Follow() {
		t.Fatal("ScrollToBottom must resume following")
	}
}

func TestEntryAtLine(t *testing.T) {
	tr := NewTranscript(testTheme(t))
	tr.SetSize(60, 20)
	tr.Add(&Entry{Kind: EntryNote, Text: "hello"})
	tr.Add(&Entry{Kind: EntryTool, Tool: render.ToolCall{Command: "ls", Output: "1\n2\n3\n4\n5\n6"}})
	tr.Add(&Entry{Kind: EntryThinking}) // empty block renders no lines
	tr.Add(&Entry{Kind: EntryThinking, Text: "why"})
	tr.Add(&Entry{Kind: EntryNote, Text: "tail"})

	if got := tr.TotalLines(); got != 11 {
		t.Fatalf("total lines = %d; want 11", got)
	}
	tests := []struct {
		line  int
		index int
		row   int
		ok    bool
	}{
		{line: 0, index: 0, row: 0, ok: true},
		{line: 1, index: 1, row: 0, ok: true}, // the gap above a block belongs to it
		{line: 2, index: 1, row: 1, ok: true},
		{line: 6, index: 1, row: 5, ok: true},
		{line: 7, index: 3, row: 0, ok: true}, // the empty entry at index 2 is skipped
		{line: 8, index: 3, row: 1, ok: true},
		{line: 9, index: 4, row: 0, ok: true},
		{line: 10, index: 4, row: 1, ok: true},
		{line: -1, ok: false},
		{line: 11, ok: false},
	}
	for _, tt := range tests {
		index, row, ok := tr.EntryAtLine(tt.line)
		if ok != tt.ok || (ok && (index != tt.index || row != tt.row)) {
			t.Errorf("EntryAtLine(%d) = (%d, %d, %v); want (%d, %d, %v)",
				tt.line, index, row, ok, tt.index, tt.row, tt.ok)
		}
	}

	empty := NewTranscript(testTheme(t))
	empty.SetSize(40, 5)
	if _, _, ok := empty.EntryAtLine(0); ok {
		t.Error("an empty transcript has no entry for line 0")
	}
}

// transcriptShape maps rendered lines to x (content) and . (blank), so spacing
// assertions read as a pattern.
func transcriptShape(tr *Transcript) string {
	var sb strings.Builder
	for _, line := range tr.Lines() {
		if strings.TrimSpace(stripANSI(line)) == "" {
			sb.WriteByte('.')
		} else {
			sb.WriteByte('x')
		}
	}
	return sb.String()
}

func TestTranscriptBlockSpacing(t *testing.T) {
	tool := func() *Entry {
		return &Entry{Kind: EntryTool, Tool: render.ToolCall{Command: "ls", Output: "ok"}}
	}
	tests := []struct {
		name    string
		entries []*Entry
		want    string
	}{
		{"user then assistant", []*Entry{{Kind: EntryUser, Text: "hi"}, {Kind: EntryAssistant, Text: "yo"}}, "x.x"},
		{"assistant streams", []*Entry{{Kind: EntryAssistant, Text: "a"}, {Kind: EntryAssistant, Text: "b"}}, "xx"},
		{"assistant then tool", []*Entry{{Kind: EntryAssistant, Text: "a"}, tool()}, "x.xx"},
		{"commands stay together", []*Entry{tool(), tool()}, "xxxx"},
		{"tool then note", []*Entry{tool(), {Kind: EntryNote, Text: "done"}}, "xx.x"},
		{"note then user", []*Entry{{Kind: EntryNote, Text: "done"}, {Kind: EntryUser, Text: "hi"}}, "x.x"},
		{"thinking then tool", []*Entry{{Kind: EntryThinking, Text: "why"}, tool()}, "x.xx"},
		{"header then user", []*Entry{{Kind: EntryHeader, Text: "ezpi"}, {Kind: EntryUser, Text: "hi"}}, "x.x"},
		{"header then assistant", []*Entry{{Kind: EntryHeader, Text: "ezpi"}, {Kind: EntryAssistant, Text: "hi"}}, "xx"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr := NewTranscript(testTheme(t))
			tr.SetSize(60, 40)
			for _, entry := range tt.entries {
				tr.Add(entry)
			}
			if got := transcriptShape(tr); got != tt.want {
				t.Errorf("shape = %q; want %q\n%s", got, tt.want, strings.Join(tr.Lines(), "\n"))
			}
		})
	}
}

func TestTranscriptSkipsGapForEmptyBlock(t *testing.T) {
	tr := NewTranscript(testTheme(t))
	tr.SetSize(60, 20)
	tr.Add(&Entry{Kind: EntryNote, Text: "n"})
	tr.Add(&Entry{Kind: EntryThinking}) // empty block renders no lines
	tr.Add(&Entry{Kind: EntryTool, Tool: render.ToolCall{Command: "ls", Output: "ok"}})
	if got := transcriptShape(tr); got != "x.xx" {
		t.Errorf("shape = %q; want %q", got, "x.xx")
	}
	if strings.Contains(transcriptShape(tr), "..") {
		t.Error("an empty block must not leave two blank lines")
	}
}

func TestTranscriptNoTrailingBlank(t *testing.T) {
	tr := NewTranscript(testTheme(t))
	tr.SetSize(40, 10)
	tr.Add(&Entry{Kind: EntryHeader, Text: "ezpi v1"})
	tr.Add(&Entry{Kind: EntryHeader, Text: ""})
	if got := tr.TotalLines(); got != 1 {
		t.Errorf("total lines = %d; want 1 (a trailing blank eats a viewport row)", got)
	}
	if strings.HasSuffix(transcriptShape(tr), ".") {
		t.Errorf("shape = %q; want no trailing blank", transcriptShape(tr))
	}
}

func TestAnchorEntry(t *testing.T) {
	tr := NewTranscript(testTheme(t))
	tr.SetSize(40, 4)
	for i := 0; i < 18; i++ {
		tr.Add(&Entry{Kind: EntryNote, Text: fmt.Sprintf("entry %d", i)})
	}
	tool := tr.Add(&Entry{Kind: EntryTool, Tool: render.ToolCall{Command: "ls", Output: "1\n2\n3\n4\n5\n6\n7\n8"}})
	for i := 0; i < 10; i++ {
		tr.Add(&Entry{Kind: EntryNote, Text: "tail"})
	}

	tr.ScrollLines(-10)
	if tr.Follow() {
		t.Fatal("precondition: scrolling up must stop following")
	}
	index, row, ok := tr.EntryAtLine(tr.starts[tool] + 1)
	if !ok || index != tool {
		t.Fatalf("line maps to (%d, %d, %v); want tool entry %d", index, row, ok, tool)
	}

	tr.ToggleEntry(index)
	tr.AnchorEntry(index, row)
	if tr.Follow() {
		t.Error("AnchorEntry must keep the view scrolled away from the tail")
	}
	if tr.anchor != index || tr.anchorLine != row {
		t.Errorf("anchor = (%d, %d); want (%d, %d)", tr.anchor, tr.anchorLine, index, row)
	}
	start := tr.startLine()
	if start < tr.starts[index] || start >= tr.starts[index]+tr.blockLen(index) {
		t.Errorf("start line %d is outside entry %d [%d, %d)", start, index, tr.starts[index], tr.starts[index]+tr.blockLen(index))
	}

	// Collapsing shrinks the block; an out-of-range row is clamped to its last line.
	tr.ToggleEntry(index)
	tr.AnchorEntry(index, 99)
	if want := tr.blockLen(index) - 1; tr.anchorLine != want {
		t.Errorf("anchorLine = %d; want %d after clamp", tr.anchorLine, want)
	}
	if tr.Follow() {
		t.Error("a clamped anchor must keep the view scrolled away")
	}
}

func TestTranscriptAppendToolOutputKeepsTail(t *testing.T) {
	tr := NewTranscript(testTheme(t))
	index := tr.Add(&Entry{Kind: EntryTool, Tool: render.ToolCall{Command: "yes"}})
	tr.AppendToolOutput(index, "head", 0)
	tr.AppendToolOutput(index, "-tail", 0)
	if got := tr.Entry(index).Tool.Output; got != "head-tail" {
		t.Fatalf("output = %q; want %q", got, "head-tail")
	}
	tr.AppendToolOutput(index, "0123456789", 6)
	if got := tr.Entry(index).Tool.Output; got != "456789" {
		t.Fatalf("limited output = %q; want tail %q", got, "456789")
	}
}

func TestTranscriptAppendToolOutputCutsOnRuneBoundary(t *testing.T) {
	tr := NewTranscript(testTheme(t))
	index := tr.Add(&Entry{Kind: EntryTool, Tool: render.ToolCall{Command: "printf"}})
	const text = "中文中文中文"
	tr.AppendToolOutput(index, text, 10)
	got := tr.Entry(index).Tool.Output
	if len(got) > 10 {
		t.Fatalf("tail = %d bytes; exceeds limit 10", len(got))
	}
	// Cutting at a rune boundary can leave up to UTFMax-1 bytes less than the
	// limit (a 3-byte rune split at the cut).
	if len(got) < 10-utf8.UTFMax {
		t.Fatalf("tail = %q; too much of the preview was dropped", got)
	}
	if !strings.HasSuffix(text, got) {
		t.Fatalf("tail = %q; want a suffix of %q", got, text)
	}
	if !utf8.ValidString(got) {
		t.Fatalf("tail = %q; a rune was cut in half", got)
	}
}

func TestTranscriptAppendToolOutputIgnoresNonToolEntries(t *testing.T) {
	tr := NewTranscript(testTheme(t))
	assistant := tr.Add(&Entry{Kind: EntryAssistant, Text: "hi"})
	tr.AppendToolOutput(assistant, "chunk", 16)
	if got := tr.Entry(assistant).Tool.Output; got != "" {
		t.Fatalf("assistant output = %q; want untouched", got)
	}
	tr.AppendToolOutput(-1, "chunk", 16)
	tr.AppendToolOutput(99, "chunk", 16)
	tr.AppendToolOutput(assistant, "", 16)
}
