package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/cnjam/ezpi/internal/agent"
	"github.com/cnjam/ezpi/internal/tui/render"
)

// newTestApp builds just enough App for event handling: no Host and no Runner,
// so nothing touches the disk or the model (Standards.md §9.2).
func newTestApp() *App {
	return &App{
		transcript: NewTranscript(nil),
		spinner:    render.NewSpinner(agent.ActivityWorking),
	}
}

func TestApplyEventShowsActivity(t *testing.T) {
	tests := []struct {
		name  string
		event agent.Event
		want  string
	}{
		{"thinking", agent.Event{Type: agent.EventModelCall, Activity: agent.ActivityThinking}, agent.ActivityThinking},
		{"writing", agent.Event{Type: agent.EventText, Delta: "hi", Activity: agent.ActivityWriting}, agent.ActivityWriting},
		{"tool start", agent.Event{Type: agent.EventToolStart, Activity: "Running ls"}, "Running ls"},
		{"tool end", agent.Event{Type: agent.EventToolEnd, Activity: agent.ActivityWorking}, agent.ActivityWorking},
		{"compaction", agent.Event{Type: agent.EventCompactionStart, Activity: agent.ActivityCompacting}, agent.ActivityCompacting},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app := newTestApp()
			app.applyEvent(tt.event)
			if got := app.spinner.Message(); got != tt.want {
				t.Fatalf("message = %q; want %q", got, tt.want)
			}
		})
	}
}

func TestApplyEventKeepsActivityWithoutPhrase(t *testing.T) {
	app := newTestApp()
	app.applyEvent(agent.Event{Type: agent.EventText, Delta: "hi", Activity: agent.ActivityWriting})
	app.applyEvent(agent.Event{Type: agent.EventUsage})
	app.applyEvent(agent.Event{Type: agent.EventContextEdit})
	if got := app.spinner.Message(); got != agent.ActivityWriting {
		t.Fatalf("events without an activity must keep the phrase, got %q", got)
	}
}

func TestApplyEventToolStartUsesAgentPhrase(t *testing.T) {
	app := newTestApp()
	call := agent.ToolEvent{Name: "bash", Args: map[string]any{"command": "go test ./..."}}
	app.applyEvent(agent.Event{Type: agent.EventToolStart, Tool: &call, Activity: agent.ActivityForTool(call)})
	if got := app.spinner.Message(); got != "Running go test ./..." {
		t.Fatalf("message = %q", got)
	}
}

func TestJumpHintLayout(t *testing.T) {
	app := &App{transcript: NewTranscript(nil)}
	line, x, w, shown := app.jumpHint(80)
	if !shown {
		t.Fatal("wide terminals must show the hint")
	}
	if x+w != 80 {
		t.Errorf("hint must be right-aligned: x=%d w=%d", x, w)
	}
	if got := lipgloss.Width(line); got != 80 {
		t.Errorf("line width = %d; want 80", got)
	}
	text := stripANSI(line)
	if !strings.Contains(text, "Jump to latest message") || !strings.Contains(text, "ctrl+end") {
		t.Errorf("hint text missing: %q", text)
	}
	if _, _, _, shown := app.jumpHint(10); shown {
		t.Error("narrow terminals must fall back to a plain separator")
	}
}

func TestJumpHintClickScrollsToBottom(t *testing.T) {
	app := &App{transcript: NewTranscript(nil)}
	app.transcript.SetSize(40, 4)
	for i := 0; i < 10; i++ {
		app.transcript.Add(&Entry{Kind: EntryNote, Text: fmt.Sprintf("entry %d", i)})
	}
	app.transcript.ScrollLines(-6)
	if app.transcript.Follow() {
		t.Fatal("scrolling up must stop following")
	}
	_, x, w, shown := app.jumpHint(80)
	if !shown {
		t.Fatal("hint must be visible")
	}
	app.hintRow, app.hintX, app.hintW, app.hintShown = 12, x, w, shown
	app.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: x + w/2, Y: 11})
	if app.transcript.Follow() {
		t.Fatal("a click outside the hint must not scroll")
	}
	app.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: x + w/2, Y: 12})
	if !app.transcript.Follow() {
		t.Fatal("clicking the hint must jump to the tail")
	}
}

func TestViewShowsJumpHintOnSeparatorRow(t *testing.T) {
	app := &App{transcript: NewTranscript(nil), editor: NewEditor(), width: 60, height: 12}
	app.editor.SetWidth(59)
	app.transcript.SetSize(60, 8)
	for i := 0; i < 30; i++ {
		app.transcript.Add(&Entry{Kind: EntryNote, Text: fmt.Sprintf("entry %d", i)})
	}
	app.transcript.ScrollLines(-6)
	app.View()
	if !app.hintShown {
		t.Fatal("scrolled-up view must show the jump hint")
	}
	if app.hintRow != 10 {
		t.Errorf("hint row = %d; want 10 (separator above the editor)", app.hintRow)
	}
	if app.transcript.Follow() {
		t.Fatal("precondition: the transcript must be scrolled up")
	}
	app.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: app.hintX + app.hintW/2, Y: app.hintRow})
	if !app.transcript.Follow() {
		t.Fatal("clicking the rendered hint must jump to the tail")
	}
}
