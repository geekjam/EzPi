package tui

import (
	"strings"
	"testing"

	"github.com/geekjam/ezpi/internal/agent"
	"github.com/geekjam/ezpi/internal/tui/render"
)

// BenchmarkTranscriptToolStream measures one streaming preview update on a
// realistic transcript (R1 in .task/040): every tool_output invalidates the
// running block's cache, so the next flatten re-sanitizes and re-wraps the
// whole 64 KiB preview. The rendered viewport must keep this well inside the
// 33 ms frame budget.
func BenchmarkTranscriptToolStream(b *testing.B) {
	theme := benchTheme(b)
	tr := NewTranscript(theme)
	tr.SetSize(120, 40)
	for i := 0; i < 1000; i++ {
		if i%3 == 0 {
			tr.Add(&Entry{Kind: EntryTool, Tool: render.ToolCall{
				Command: "go test ./...", Output: strings.Repeat("ok package line\n", 4)}})
			continue
		}
		tr.Add(&Entry{Kind: EntryAssistant, Text: strings.Repeat("assistant prose line\n", 3)})
	}
	index := tr.Add(&Entry{Kind: EntryTool, Tool: render.ToolCall{Command: "seq 1 2000000"}})
	// Fill the preview to its steady-state 64 KiB before measuring.
	tr.AppendToolOutput(index, strings.Repeat("line of streamed output\n", (64<<10)/25+1), toolPreviewLimit)
	tr.View() // warm every cache

	chunk := strings.Repeat("streamed line\n", 30) // ~420 bytes, one 100 ms emission
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tr.AppendToolOutput(index, chunk, toolPreviewLimit)
		tr.View()
	}
	b.StopTimer()
	if got := len(tr.Entry(index).Tool.Output); got > toolPreviewLimit {
		b.Fatalf("preview = %d bytes; exceeds the %d limit", got, toolPreviewLimit)
	}
}

// BenchmarkApplyEventToolOutput measures the whole Update-side path: the event
// fan-out plus the transcript update (R1, second half).
func BenchmarkApplyEventToolOutput(b *testing.B) {
	app := newTestApp()
	app.transcript.SetSize(120, 40)
	for i := 0; i < 1000; i++ {
		app.transcript.Add(&Entry{Kind: EntryAssistant, Text: strings.Repeat("assistant prose line\n", 3)})
	}
	start := &agent.ToolEvent{Name: "bash", Args: map[string]any{"command": "seq 1 2000000"}}
	app.applyEvent(agent.Event{Type: agent.EventToolStart, Tool: start})
	app.transcript.AppendToolOutput(app.lastToolIndex(),
		strings.Repeat("line of streamed output\n", (64<<10)/25+1), toolPreviewLimit)
	app.transcript.View()

	event := agent.Event{Type: agent.EventToolOutput, Delta: strings.Repeat("streamed line\n", 30),
		Tool: &agent.ToolEvent{Name: "bash"}}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		app.applyEvent(event)
		app.transcript.View()
	}
}

func benchTheme(b *testing.B) *Theme {
	b.Helper()
	theme, err := ParseTheme([]byte(`{
		"name": "bench",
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
		b.Fatal(err)
	}
	return theme
}
