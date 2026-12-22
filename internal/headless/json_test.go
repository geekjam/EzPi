package headless

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/geekjam/ezpi/internal/agent"
	"github.com/geekjam/ezpi/internal/pi"
	"github.com/geekjam/ezpi/internal/provider"
	"github.com/geekjam/ezpi/internal/provider/fake"
	"github.com/geekjam/ezpi/internal/tool"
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

func TestEventPayloadMemoryCuration(t *testing.T) {
	start := eventPayload(agent.Event{Type: agent.EventMemoryCurateStart, Compaction: &agent.CompactionEvent{
		Reason: "threshold", EstimatedTokens: 50000,
	}})
	if start["type"] != "memory_curate_start" || start["reason"] != "threshold" || start["estimated_tokens"] != 50000 {
		t.Errorf("memory_curate_start = %#v", start)
	}
	done := eventPayload(agent.Event{Type: agent.EventMemoryCurated, Compaction: &agent.CompactionEvent{
		Reason: "overflow", TokensBefore: 50000, TokensAfter: 12000,
		Page: "/tmp/memory/topic.md", Archive: "/tmp/out.json",
	}})
	if done["type"] != "memory_curated" || done["tokens_before"] != 50000 ||
		done["tokens_after"] != 12000 || done["page"] != "/tmp/memory/topic.md" ||
		done["archive"] != "/tmp/out.json" {
		t.Errorf("memory_curated = %#v", done)
	}
	failed := eventPayload(agent.Event{Type: agent.EventMemoryCurateFail, Compaction: &agent.CompactionEvent{
		Reason: "overflow", Error: "provider down",
	}})
	if failed["type"] != "memory_curate_failed" || failed["error"] != "provider down" {
		t.Errorf("memory_curate_failed = %#v", failed)
	}
	if _, ok := failed["usage"]; ok {
		t.Errorf("a failure without usage must not grow a usage key: %#v", failed)
	}
	if _, ok := failed["paused"]; ok {
		t.Errorf("paused must be omitted when false: %#v", failed)
	}
	// A failed curation that spent tokens reports them, and the failure that
	// paused automatic curation is marked (task 025).
	spent := pi.Usage{Input: 900, Output: 40, TotalTokens: 940}
	paused := eventPayload(agent.Event{Type: agent.EventMemoryCurateFail, Compaction: &agent.CompactionEvent{
		Reason: "threshold", Error: "memory curation was truncated", Usage: &spent, Paused: true,
	}})
	if usage, ok := paused["usage"].(*pi.Usage); !ok || usage.Output != 40 {
		t.Errorf("paused usage = %#v", paused["usage"])
	}
	if paused["paused"] != true {
		t.Errorf("paused = %#v", paused["paused"])
	}
	// context_edit is gone: the model no longer rewrites context.json.
	if payload := eventPayload(agent.Event{Type: agent.EventType("context_edit")}); payload != nil {
		t.Errorf("context_edit still produces a payload: %#v", payload)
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
		eventPayload(agent.Event{Type: agent.EventToolOutput, At: at, Delta: "chunk",
			Tool: &agent.ToolEvent{Name: "bash"}}),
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

// TestEventPayloadToolOutput locks the tool_output shape: a streaming preview
// event carries the tool name and one coalesced delta, and nothing else
// (Standards.md §10; the authoritative output is still tool_end).
func TestEventPayloadToolOutput(t *testing.T) {
	payload := eventPayload(agent.Event{Type: agent.EventToolOutput, Turn: 3, Delta: "out\n",
		Tool: &agent.ToolEvent{Name: "bash"}})
	if payload == nil {
		t.Fatal("tool_output payload = nil")
	}
	if payload["type"] != "tool_output" || payload["name"] != "bash" || payload["delta"] != "out\n" {
		t.Fatalf("payload = %#v", payload)
	}
	if len(payload) != 3 {
		t.Errorf("payload keys = %#v; want only type, name, delta", payload)
	}
	if got := eventPayload(agent.Event{Type: agent.EventToolOutput, Delta: "x"}); got != nil {
		t.Errorf("tool_output without a tool name = %#v; want nil", got)
	}
	if got := eventPayload(agent.Event{Type: agent.EventToolOutput,
		Tool: &agent.ToolEvent{Name: "bash"}}); got != nil {
		t.Errorf("tool_output without a delta = %#v; want nil", got)
	}
}

func TestJSONWithImagesKeepsEventShape(t *testing.T) {
	p := fake.New(fake.Step{Text: "done"})
	ag, err := agent.New(agent.Options{
		Provider: p,
		Model:    provider.Model{ID: "fake-model", API: "fake", MaxTokens: 4096, Input: []string{"text", "image"}},
		Session:  agent.SessionInfo{Schema: 1, ID: "s1", Path: "/tmp/s1.jsonl", Version: 3},
		Retry:    agent.RetryPolicy{Enabled: false},
	})
	if err != nil {
		t.Fatalf("agent.New: %v", err)
	}
	var out bytes.Buffer
	images := []agent.Image{{Data: "aGk=", MimeType: "image/png"}}
	if err := JSONWithImages(context.Background(), ag, "look", images, &out); err != nil {
		t.Fatalf("JSONWithImages: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) == 0 {
		t.Fatal("no events")
	}
	var first map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &first); err != nil {
		t.Fatalf("first line: %v", err)
	}
	if first["type"] != "session" || first["schema"] != float64(JSONSchema) {
		t.Errorf("first event = %v", first)
	}
	if strings.Contains(out.String(), "aGk=") {
		t.Errorf("image data leaked into the event stream: %s", out.String())
	}
	if len(p.Requests()) != 1 {
		t.Fatalf("requests = %d", len(p.Requests()))
	}
	first_message := p.Requests()[0].Messages[0]
	if first_message.Role != pi.RoleUser || first_message.TextContent() != "look" {
		t.Errorf("first message = %+v", first_message)
	}
	if len(first_message.Content) != 2 || first_message.Content[1].Type != pi.BlockImage {
		t.Errorf("image block missing: %+v", first_message.Content)
	}
}
