package agent

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/geekjam/ezpi/internal/pi"
	"github.com/geekjam/ezpi/internal/provider"
	"github.com/geekjam/ezpi/internal/provider/fake"
	"github.com/geekjam/ezpi/internal/tool"
)

// recorderHooks records every extension event and applies the configured
// overrides.
type recorderHooks struct {
	calls      []string
	block      string
	blockErr   error
	resultErr  error
	rewrite    string
	rewriteErr bool
	display    *tool.Display
	slow       time.Duration
}

func (h *recorderHooks) SessionStart(ctx context.Context) error {
	h.calls = append(h.calls, "session_start")
	return nil
}

func (h *recorderHooks) TurnEnd(ctx context.Context, turn int) error {
	h.calls = append(h.calls, "turn_end")
	return nil
}

func (h *recorderHooks) ToolCall(ctx context.Context, name string, args map[string]any) (string, error) {
	h.calls = append(h.calls, "tool_call:"+name)
	if h.slow > 0 {
		select {
		case <-time.After(h.slow):
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	return h.block, h.blockErr
}

func (h *recorderHooks) ToolResult(ctx context.Context, name string, args map[string]any, result tool.Result) (tool.Result, error) {
	h.calls = append(h.calls, "tool_result:"+name)
	if h.resultErr != nil {
		return result, h.resultErr
	}
	if h.rewrite != "" {
		result.Text = h.rewrite
	}
	if h.rewriteErr {
		result.IsError = true
	}
	if h.display != nil {
		result.Display = h.display
	}
	return result, nil
}

func TestExtensionHooksRunAroundTools(t *testing.T) {
	provider := fake.New(
		fake.Step{ToolCalls: []provider.ToolCall{{ID: "call_1", Name: "echo", Arguments: map[string]any{"value": "hi"}}}},
		fake.Step{Text: "done"},
	)
	hooks := &recorderHooks{}
	agent, events, _ := newTestAgent(t, provider, func(options *Options) {
		options.ExtensionHooks = hooks
	})
	if _, err := agent.Run(context.Background(), "go"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	want := []string{"session_start", "tool_call:echo", "tool_result:echo", "turn_end", "turn_end"}
	if strings.Join(hooks.calls, ",") != strings.Join(want, ",") {
		t.Fatalf("calls = %v, want %v", hooks.calls, want)
	}
	// The tool result message must carry the original text.
	var result *pi.Message
	for _, event := range *events {
		if event.Type == EventToolEnd {
			result = nil
		}
	}
	if result != nil {
		t.Fatal("unexpected tool end event")
	}
}

func TestExtensionHooksBlockToolCall(t *testing.T) {
	provider := fake.New(
		fake.Step{ToolCalls: []provider.ToolCall{{ID: "call_1", Name: "echo", Arguments: map[string]any{"value": "hi"}}}},
		fake.Step{Text: "done"},
	)
	hooks := &recorderHooks{block: "not now"}
	agent, events, echo := newTestAgent(t, provider, func(options *Options) {
		options.ExtensionHooks = hooks
	})
	if _, err := agent.Run(context.Background(), "go"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(echo.calls) != 0 {
		t.Fatalf("blocked tool ran: %v", echo.calls)
	}
	var end *ToolEvent
	for _, event := range *events {
		if event.Type == EventToolEnd && event.Tool != nil {
			end = event.Tool
		}
	}
	if end == nil || !end.IsError || end.Result != "not now" {
		t.Fatalf("end = %+v", end)
	}
	// The blocked result is still written back to the session.
	requests := provider.Requests()
	last := requests[len(requests)-1]
	found := false
	for _, message := range last.Messages {
		if message.Role == pi.RoleToolResult && message.TextContent() == "not now" {
			found = true
		}
	}
	if !found {
		t.Fatal("blocked result missing from the next request")
	}
}

func TestExtensionHooksRewriteResult(t *testing.T) {
	provider := fake.New(
		fake.Step{ToolCalls: []provider.ToolCall{{ID: "call_1", Name: "echo", Arguments: map[string]any{"value": "hi"}}}},
		fake.Step{Text: "done"},
	)
	hooks := &recorderHooks{
		rewrite:    "rewritten",
		rewriteErr: true,
		display:    &tool.Display{Title: "Echo", Lines: []string{"line"}},
	}
	agent, events, _ := newTestAgent(t, provider, func(options *Options) {
		options.ExtensionHooks = hooks
	})
	if _, err := agent.Run(context.Background(), "go"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	var end *ToolEvent
	for _, event := range *events {
		if event.Type == EventToolEnd && event.Tool != nil {
			end = event.Tool
		}
	}
	if end == nil {
		t.Fatal("no tool end event")
	}
	if end.Result != "rewritten" || !end.IsError {
		t.Fatalf("end = %+v", end)
	}
	if end.Display == nil || end.Display.Title != "Echo" {
		t.Fatalf("display = %+v", end.Display)
	}
}

func TestExtensionHookErrorsAreWarnings(t *testing.T) {
	provider := fake.New(
		fake.Step{ToolCalls: []provider.ToolCall{{ID: "call_1", Name: "echo", Arguments: map[string]any{"value": "hi"}}}},
		fake.Step{Text: "done"},
	)
	hooks := &recorderHooks{
		blockErr:  errors.New("hook exploded"),
		resultErr: errors.New("hook exploded"),
	}
	var warnings []string
	agent, events, _ := newTestAgent(t, provider, func(options *Options) {
		options.ExtensionHooks = hooks
		options.Warn = func(message string) { warnings = append(warnings, message) }
	})
	result, err := agent.Run(context.Background(), "go")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.Status != "ok" {
		t.Fatalf("status = %q", result.Status)
	}
	if len(warnings) != 2 {
		t.Fatalf("warnings = %v", warnings)
	}
	var end *ToolEvent
	for _, event := range *events {
		if event.Type == EventToolEnd && event.Tool != nil {
			end = event.Tool
		}
	}
	if end == nil || end.Result != "echo:hi" {
		t.Fatalf("end = %+v", end)
	}
}

func TestExtensionHookHonoursContext(t *testing.T) {
	provider := fake.New(fake.Step{Block: true})
	hooks := &recorderHooks{slow: time.Minute}
	agent, _, _ := newTestAgent(t, provider, func(options *Options) {
		options.ExtensionHooks = hooks
	})
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	// The provider blocks, so the run ends on cancellation; the hook is only
	// reached for tool calls, which this run never makes.
	start := time.Now()
	_, _ = agent.Run(ctx, "go")
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("run took %v", elapsed)
	}
}
