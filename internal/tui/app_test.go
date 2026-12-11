package tui

import (
	"testing"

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
