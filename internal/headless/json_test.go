package headless

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/cnjam/ezpi/internal/agent"
	"github.com/cnjam/ezpi/internal/provider"
	"github.com/cnjam/ezpi/internal/provider/fake"
	"github.com/cnjam/ezpi/internal/tool"
)

type echoTool struct{}

func (echoTool) Name() string                { return "echo" }
func (echoTool) Description() string         { return "echo" }
func (echoTool) InputSchema() map[string]any { return map[string]any{"type": "object"} }
func (echoTool) Call(_ context.Context, args map[string]any) (tool.Result, error) {
	return tool.Result{Text: "echoed"}, nil
}

func newAgent(t *testing.T, p *fake.Provider) *agent.Agent {
	t.Helper()
	ag, err := agent.New(agent.Options{
		Provider: p,
		Tools:    tool.NewRegistry(echoTool{}),
		Model:    provider.Model{ID: "fake-model", API: "fake", MaxTokens: 4096},
		Session:  agent.SessionInfo{Schema: 1, ID: "s1", Path: "/tmp/s1.jsonl", Version: 3},
		Retry:    agent.RetryPolicy{Enabled: false},
	})
	if err != nil {
		t.Fatalf("agent.New: %v", err)
	}
	return ag
}

func TestJSONEventSequence(t *testing.T) {
	p := fake.New(
		fake.Step{Text: "calling", ToolCalls: []provider.ToolCall{
			{ID: "call_1", Name: "echo", Arguments: map[string]any{"value": "hi"}},
		}},
		fake.Step{Text: "done"},
	)
	ag := newAgent(t, p)
	var out bytes.Buffer
	if err := JSON(context.Background(), ag, "go", &out); err != nil {
		t.Fatalf("JSON: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) < 5 {
		t.Fatalf("event lines = %d:\n%s", len(lines), out.String())
	}
	events := make([]map[string]any, len(lines))
	for i, line := range lines {
		if err := json.Unmarshal([]byte(line), &events[i]); err != nil {
			t.Fatalf("line %d is not JSON: %v", i, err)
		}
	}
	if events[0]["type"] != "session" || events[len(events)-1]["type"] != "result" {
		t.Fatalf("first/last events = %v/%v", events[0]["type"], events[len(events)-1]["type"])
	}
	if events[0]["schema"] != float64(JSONSchema) || events[0]["id"] != "s1" ||
		events[0]["version"] != float64(3) || events[0]["resumed"] != false {
		t.Errorf("session event = %#v", events[0])
	}

	types := make([]string, 0, len(events))
	for _, event := range events {
		types = append(types, event["type"].(string))
	}
	for _, want := range []string{"model_call", "text", "tool_start", "tool_end", "result"} {
		found := false
		for _, eventType := range types {
			if eventType == want {
				found = true
			}
		}
		if !found {
			t.Errorf("event %q missing from %v", want, types)
		}
	}

	var toolStart, toolEnd map[string]any
	for _, event := range events {
		switch event["type"] {
		case "tool_start":
			toolStart = event
		case "tool_end":
			toolEnd = event
		}
	}
	if toolStart["name"] != "echo" {
		t.Errorf("tool_start = %#v", toolStart)
	}
	args, _ := toolStart["args"].(map[string]any)
	if args["value"] != "hi" {
		t.Errorf("tool_start args = %#v", toolStart["args"])
	}
	if toolEnd["exit_code"] != float64(0) || toolEnd["is_error"] != false {
		t.Errorf("tool_end = %#v", toolEnd)
	}

	result := events[len(events)-1]
	if result["status"] != "ok" || result["summary"] != "done" ||
		result["session"] != "/tmp/s1.jsonl" || result["model"] != "fake-model" {
		t.Errorf("result = %#v", result)
	}
	if _, ok := result["usage"].(map[string]any); !ok {
		t.Errorf("result usage = %#v", result["usage"])
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("boom") }

func TestJSONMessageEvent(t *testing.T) {
	p := fake.New(fake.Step{Text: "first"}, fake.Step{Text: "second"})
	ag := newAgent(t, p)
	ag.Queue().Push("a follow-up")
	var out bytes.Buffer
	if err := JSON(context.Background(), ag, "go", &out); err != nil {
		t.Fatalf("JSON: %v", err)
	}
	messages := 0
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var event map[string]any
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("line is not JSON: %v", err)
		}
		if event["type"] != "message" {
			continue
		}
		messages++
		if event["role"] != "user" || event["text"] != "a follow-up" || event["queued"] != true {
			t.Errorf("message event = %#v", event)
		}
	}
	if messages != 1 {
		t.Errorf("message events = %d, want 1", messages)
	}
}

func TestJSONWriteError(t *testing.T) {
	ag := newAgent(t, fake.New(fake.Step{Text: "hi"}))
	err := JSON(context.Background(), ag, "go", failingWriter{})
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v", err)
	}
}

func TestPrintStreams(t *testing.T) {
	ag := newAgent(t, fake.New(fake.Step{
		ToolCalls: []provider.ToolCall{{ID: "c1", Name: "echo", Arguments: map[string]any{"command": "echo hi"}}},
	}, fake.Step{Text: "final answer"}))

	var out, errOut bytes.Buffer
	if err := Print(context.Background(), ag, "go", &out, &errOut); err != nil {
		t.Fatalf("Print: %v", err)
	}
	if out.String() != "final answer\n" {
		t.Errorf("stdout = %q", out.String())
	}
	if !strings.Contains(errOut.String(), `⚙ echo {"command":"echo hi"}`) {
		t.Errorf("stderr = %q", errOut.String())
	}
}

func TestPrintDiscardsPartialTextOnRetry(t *testing.T) {
	p := fake.New(
		fake.Step{Text: "partial", StreamErr: &provider.Error{Kind: provider.ErrorTransient}},
		fake.Step{Text: "final"},
	)
	ag, err := agent.New(agent.Options{
		Provider: p,
		Tools:    tool.NewRegistry(echoTool{}),
		Model:    provider.Model{ID: "fake-model", API: "fake", MaxTokens: 4096},
		Session:  agent.SessionInfo{Schema: 1, ID: "s1", Path: "s1.jsonl", Version: 3},
		Retry: agent.RetryPolicy{
			Enabled: true, MaxRetries: 2,
			BaseDelay: 0,
		},
	})
	if err != nil {
		t.Fatalf("agent.New: %v", err)
	}
	var out, errOut bytes.Buffer
	if err := Print(context.Background(), ag, "go", &out, &errOut); err != nil {
		t.Fatalf("Print: %v", err)
	}
	if out.String() != "final\n" {
		t.Errorf("stdout = %q", out.String())
	}
	if strings.Contains(errOut.String(), "partial") {
		t.Errorf("partial text should be discarded: %q", errOut.String())
	}
	if !strings.Contains(errOut.String(), "retry 1: transient") {
		t.Errorf("stderr = %q", errOut.String())
	}
}

func TestEventPayloadContextAndCompaction(t *testing.T) {
	contextEdit := eventPayload(agent.Event{Type: agent.EventContextEdit, ContextEdit: &agent.ContextEditEvent{
		BeforeTokens: 4200, AfterTokens: 2800, BeforeCount: 12, AfterCount: 5, When: "after_tool",
	}})
	if contextEdit["type"] != "context_edit" || contextEdit["before_tokens"] != 4200 ||
		contextEdit["after_tokens"] != 2800 || contextEdit["before_msgs"] != 12 ||
		contextEdit["after_msgs"] != 5 || contextEdit["when"] != "after_tool" {
		t.Errorf("context_edit = %#v", contextEdit)
	}
	failed := eventPayload(agent.Event{Type: agent.EventContextEdit, ContextEdit: &agent.ContextEditEvent{
		BeforeTokens: 10, AfterTokens: 12, When: "before_request", Failed: true, Error: "bad json",
	}})
	if failed["failed"] != true || failed["error"] != "bad json" {
		t.Errorf("failed context_edit = %#v", failed)
	}
	start := eventPayload(agent.Event{Type: agent.EventCompactionStart, Compaction: &agent.CompactionEvent{
		Reason: "threshold", EstimatedTokens: 50000,
	}})
	if start["type"] != "compaction_start" || start["reason"] != "threshold" || start["estimated_tokens"] != 50000 {
		t.Errorf("compaction_start = %#v", start)
	}
	done := eventPayload(agent.Event{Type: agent.EventCompaction, Compaction: &agent.CompactionEvent{
		Reason: "overflow", TokensBefore: 50000, TokensAfter: 12000, Archive: "/tmp/out.json",
	}})
	if done["type"] != "compaction" || done["tokens_before"] != 50000 ||
		done["tokens_after"] != 12000 || done["archive"] != "/tmp/out.json" {
		t.Errorf("compaction = %#v", done)
	}
	failedCompaction := eventPayload(agent.Event{Type: agent.EventCompactionFailed, Compaction: &agent.CompactionEvent{
		Reason: "overflow", Error: "provider down",
	}})
	if failedCompaction["type"] != "compaction_failed" || failedCompaction["error"] != "provider down" {
		t.Errorf("compaction_failed = %#v", failedCompaction)
	}
}

// TestEventPayloadOmitsTimestamp locks schema 1: the agent stamps every event
// with Event.At for the TUI's working-line timer, but the JSON stream must not
// grow a new key.
func TestEventPayloadOmitsTimestamp(t *testing.T) {
	at := time.UnixMilli(1_700_000_000_000)
	payloads := []map[string]any{
		eventPayload(agent.Event{Type: agent.EventText, Delta: "hi", At: at}),
		eventPayload(agent.Event{Type: agent.EventToolStart, At: at,
			Tool: &agent.ToolEvent{Name: "bash", Args: map[string]any{"command": "ls"}}}),
		eventPayload(agent.Event{Type: agent.EventToolEnd, At: at,
			Tool: &agent.ToolEvent{Name: "bash", Result: "ok", Duration: time.Second}}),
	}
	for _, payload := range payloads {
		if payload == nil {
			t.Fatal("payload = nil")
		}
		for _, key := range []string{"at", "At", "time", "timestamp"} {
			if _, ok := payload[key]; ok {
				t.Errorf("payload %v grew key %q", payload["type"], key)
			}
		}
	}
}
