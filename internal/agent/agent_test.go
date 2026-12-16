package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/geekjam/ezpi/internal/pi"
	"github.com/geekjam/ezpi/internal/provider"
	"github.com/geekjam/ezpi/internal/provider/fake"
	"github.com/geekjam/ezpi/internal/tool"
)

type echoTool struct {
	calls []map[string]any
}

func (e *echoTool) Name() string        { return "echo" }
func (e *echoTool) Description() string { return "echo the value" }
func (e *echoTool) InputSchema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{"value": map[string]any{"type": "string"}}}
}
func (e *echoTool) Call(_ context.Context, args map[string]any) (tool.Result, error) {
	e.calls = append(e.calls, args)
	return tool.Result{Text: fmt.Sprintf("echo:%v", args["value"])}, nil
}

func newTestAgent(t *testing.T, p *fake.Provider, mutate func(*Options)) (*Agent, *[]Event, *echoTool) {
	t.Helper()
	echo := &echoTool{}
	events := &[]Event{}
	options := Options{
		Provider: p,
		Tools:    tool.NewRegistry(echo),
		Model:    provider.Model{ID: "fake-model", API: "fake", MaxTokens: 4096},
		Thinking: provider.ThinkingOff,
		Session:  SessionInfo{Schema: 1, ID: "session-1", Path: "/tmp/session.jsonl", Version: 3},
		Retry: RetryPolicy{
			Enabled: true, MaxRetries: 2,
			BaseDelay: time.Millisecond, MaxDelay: 5 * time.Millisecond,
		},
		OnEvent: func(event Event) { *events = append(*events, event) },
		Now:     func() time.Time { return time.UnixMilli(1_700_000_000_000) },
	}
	if mutate != nil {
		mutate(&options)
	}
	agent, err := New(options)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return agent, events, echo
}

func eventTypes(events []Event) []EventType {
	types := make([]EventType, 0, len(events))
	for _, event := range events {
		types = append(types, event.Type)
	}
	return types
}

func TestRunTextOnly(t *testing.T) {
	p := fake.New(fake.Step{Text: "hello"})
	a, events, _ := newTestAgent(t, p, nil)

	result, err := a.Run(context.Background(), "hi")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.Status != "ok" || result.Summary != "hello" {
		t.Errorf("result = %+v", result)
	}
	if result.Session != "/tmp/session.jsonl" || result.Model != "fake-model" {
		t.Errorf("result metadata = %+v", result)
	}

	types := eventTypes(*events)
	if len(types) < 3 || types[0] != EventSession || types[len(types)-1] != EventResult {
		t.Errorf("events = %v", types)
	}

	history := a.History()
	if len(history) != 2 {
		t.Fatalf("history = %d messages", len(history))
	}
	assistant := history[1]
	if assistant.Role != pi.RoleAssistant || assistant.API != "fake" || assistant.Provider != "fake" ||
		assistant.Model != "fake-model" || assistant.StopReason != pi.StopReasonStop {
		t.Errorf("assistant = %+v", assistant)
	}
	if assistant.Timestamp == 0 || assistant.Usage == nil {
		t.Errorf("assistant metadata missing: %+v", assistant)
	}
}

func TestRunToolLoop(t *testing.T) {
	p := fake.New(
		fake.Step{Text: "calling", ToolCalls: []provider.ToolCall{
			{ID: "call_1", Name: "echo", Arguments: map[string]any{"value": "hi"}},
		}},
		fake.Step{Text: "done"},
	)
	a, events, echo := newTestAgent(t, p, nil)

	result, err := a.Run(context.Background(), "run it")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.Status != "ok" || result.Summary != "done" {
		t.Errorf("result = %+v", result)
	}
	if len(echo.calls) != 1 || echo.calls[0]["value"] != "hi" {
		t.Errorf("tool calls = %#v", echo.calls)
	}

	var start, end *ToolEvent
	for _, event := range *events {
		switch event.Type {
		case EventToolStart:
			start = event.Tool
		case EventToolEnd:
			end = event.Tool
		}
	}
	if start == nil || start.Name != "echo" || start.Args["value"] != "hi" {
		t.Errorf("tool start = %+v", start)
	}
	if end == nil || end.Result != "echo:hi" || end.IsError {
		t.Errorf("tool end = %+v", end)
	}

	history := a.History()
	if len(history) != 4 {
		t.Fatalf("history = %d messages", len(history))
	}
	if history[2].Role != pi.RoleToolResult || history[2].ToolCallID != "call_1" {
		t.Errorf("tool result = %+v", history[2])
	}

	requests := p.Requests()
	if len(requests) != 2 {
		t.Fatalf("requests = %d", len(requests))
	}
	foundResult := false
	for _, message := range requests[1].Messages {
		if message.Role == pi.RoleToolResult {
			foundResult = true
		}
	}
	if !foundResult {
		t.Error("second request does not contain the tool result")
	}
	if len(requests[1].Tools) != 1 || requests[1].Tools[0].Name != "echo" {
		t.Errorf("tool specs = %#v", requests[1].Tools)
	}
}

func TestMaxTurns(t *testing.T) {
	call := fake.Step{ToolCalls: []provider.ToolCall{{ID: "c", Name: "echo", Arguments: map[string]any{"value": "x"}}}}
	p := fake.New(call, call)
	a, _, _ := newTestAgent(t, p, func(options *Options) { options.MaxTurns = 1 })

	result, err := a.Run(context.Background(), "go")
	if !errors.Is(err, ErrMaxTurns) {
		t.Fatalf("err = %v, want ErrMaxTurns", err)
	}
	if result.Status != "max_turns" {
		t.Errorf("status = %q", result.Status)
	}
	if p.Calls() != 1 {
		t.Errorf("calls = %d", p.Calls())
	}
}

func TestMaxCost(t *testing.T) {
	p := fake.New(fake.Step{Text: "spend", Usage: &pi.Usage{Input: 2_000_000, TotalTokens: 2_000_000}})
	limit := 1.0
	a, _, _ := newTestAgent(t, p, func(options *Options) {
		options.MaxCostUSD = &limit
		options.Cost = &pi.Cost{Input: 1, Output: 1, CacheRead: 1, CacheWrite: 1}
	})

	result, err := a.Run(context.Background(), "go")
	if !errors.Is(err, ErrMaxCost) {
		t.Fatalf("err = %v, want ErrMaxCost", err)
	}
	if result.Status != "max_cost" {
		t.Errorf("status = %q", result.Status)
	}
}

func TestCancel(t *testing.T) {
	p := fake.New(fake.Step{Block: true})
	a, _, _ := newTestAgent(t, p, nil)

	ctx, cancel := context.WithCancel(context.Background())
	type outcome struct {
		result *ResultEvent
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		result, err := a.Run(ctx, "hang")
		done <- outcome{result, err}
	}()
	time.Sleep(50 * time.Millisecond)
	cancel()

	select {
	case got := <-done:
		if !errors.Is(got.err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", got.err)
		}
		if got.result.Status != "aborted" {
			t.Errorf("status = %q", got.result.Status)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop after cancel")
	}
}

func TestRetryAfterRateLimit(t *testing.T) {
	p := fake.New(
		fake.Step{Err: &provider.Error{Kind: provider.ErrorRateLimit, Status: 429, RetryAfter: time.Millisecond}},
		fake.Step{Text: "ok"},
	)
	a, events, _ := newTestAgent(t, p, nil)

	result, err := a.Run(context.Background(), "go")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.Status != "ok" || p.Calls() != 2 {
		t.Errorf("result = %+v, calls = %d", result, p.Calls())
	}
	var retry *RetryEvent
	for _, event := range *events {
		if event.Type == EventRetry {
			retry = event.Retry
		}
	}
	if retry == nil || retry.Reason != "rate_limit" || retry.Status != 429 || retry.Attempt != 1 {
		t.Errorf("retry event = %+v", retry)
	}
}

func TestRetryGivesUp(t *testing.T) {
	rateLimit := &provider.Error{Kind: provider.ErrorRateLimit, Status: 429}
	p := fake.New(fake.Step{Err: rateLimit}, fake.Step{Err: rateLimit}, fake.Step{Err: rateLimit})
	a, _, _ := newTestAgent(t, p, func(options *Options) { options.Retry.MaxRetries = 1 })

	result, err := a.Run(context.Background(), "go")
	if err == nil {
		t.Fatal("expected an error")
	}
	if result.Status != "error" {
		t.Errorf("status = %q", result.Status)
	}
	if p.Calls() != 2 {
		t.Errorf("calls = %d, want 2", p.Calls())
	}
}

func TestNoRetryAuth(t *testing.T) {
	p := fake.New(fake.Step{Err: &provider.Error{Kind: provider.ErrorAuth, Status: 401}})
	a, events, _ := newTestAgent(t, p, nil)

	if _, err := a.Run(context.Background(), "go"); err == nil {
		t.Fatal("expected an error")
	}
	if p.Calls() != 1 {
		t.Errorf("calls = %d", p.Calls())
	}
	for _, event := range *events {
		if event.Type == EventRetry {
			t.Error("auth errors must not be retried")
		}
	}
}

func TestInterruptedStreamRetriesWholeTurn(t *testing.T) {
	p := fake.New(
		fake.Step{Text: "partial", StreamErr: &provider.Error{Kind: provider.ErrorTransient}},
		fake.Step{Text: "complete"},
	)
	a, _, _ := newTestAgent(t, p, nil)

	result, err := a.Run(context.Background(), "go")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.Summary != "complete" {
		t.Errorf("summary = %q", result.Summary)
	}
	history := a.History()
	if len(history) != 2 || history[1].TextContent() != "complete" {
		t.Errorf("history = %#v", history)
	}
}

func TestRunSkipsToolCallsWhenTruncated(t *testing.T) {
	p := fake.New(
		fake.Step{
			Text: "cut off while writ",
			ToolCalls: []provider.ToolCall{
				{ID: "call_1", Name: "echo", Arguments: map[string]any{"value": "a"}},
				{ID: "call_2", Name: "echo", Arguments: map[string]any{"val": "b"}},
			},
			StopReason: pi.StopReasonLength,
		},
		fake.Step{Text: "done"},
	)
	a, events, echo := newTestAgent(t, p, nil)

	result, err := a.Run(context.Background(), "go")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.Status != "ok" || result.Summary != "done" {
		t.Errorf("result = %+v", result)
	}
	if len(echo.calls) != 0 {
		t.Fatalf("truncated tool calls ran: %#v", echo.calls)
	}
	// Every call still gets an error result so the request stays valid.
	history := a.History()
	results := 0
	for _, message := range history {
		if message.Role != pi.RoleToolResult {
			continue
		}
		results++
		if !message.IsError || !strings.Contains(message.TextContent(), "output token limit") {
			t.Errorf("tool result = %+v", message)
		}
	}
	if results != 2 {
		t.Fatalf("tool results = %d, want 2", results)
	}
	// The event pair is emitted for each skipped call.
	var starts, ends []*ToolEvent
	for _, event := range *events {
		switch event.Type {
		case EventToolStart:
			starts = append(starts, event.Tool)
		case EventToolEnd:
			ends = append(ends, event.Tool)
		}
	}
	if len(starts) != 2 || len(ends) != 2 {
		t.Fatalf("tool events = %d starts, %d ends", len(starts), len(ends))
	}
	for _, end := range ends {
		if !end.IsError || end.ExitCode != -1 || !strings.Contains(end.Result, "was not executed") {
			t.Errorf("tool end = %+v", end)
		}
	}
}

func TestQueueFollowUp(t *testing.T) {
	p := fake.New(fake.Step{Text: "first"}, fake.Step{Text: "second"})
	a, events, _ := newTestAgent(t, p, nil)
	a.Queue().Push("another")

	result, err := a.Run(context.Background(), "go")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.Summary != "second" || p.Calls() != 2 {
		t.Errorf("result = %+v, calls = %d", result, p.Calls())
	}
	history := a.History()
	if len(history) != 4 || history[2].Role != pi.RoleUser || history[2].TextContent() != "another" {
		t.Errorf("history = %#v", history)
	}
	injected := 0
	for i := range *events {
		event := (*events)[i]
		if event.Type != EventMessage {
			continue
		}
		injected++
		if event.Message == nil || event.Message.Role != pi.RoleUser ||
			event.Message.TextContent() != "another" || !event.Queued {
			t.Errorf("message event = %+v", event)
		}
	}
	if injected != 1 {
		t.Errorf("message events = %d, want only the queued follow-up", injected)
	}
}

func TestEmitStampsAt(t *testing.T) {
	fixed := time.UnixMilli(1_700_000_000_000)
	a, events, _ := newTestAgent(t, fake.New(fake.Step{Text: "hi"}), nil)

	a.emit(Event{Type: EventModelCall, Turn: 1})
	if len(*events) != 1 || !(*events)[0].At.Equal(fixed) {
		t.Fatalf("first emit At = %+v; want %v", *events, fixed)
	}

	// A caller-supplied timestamp is preserved.
	preset := fixed.Add(-time.Minute)
	a.emit(Event{Type: EventModelCall, Turn: 2, At: preset})
	if got := (*events)[1].At; !got.Equal(preset) {
		t.Errorf("preset At = %v; want %v", got, preset)
	}
}

func TestEmitWithoutHandler(t *testing.T) {
	a, _, _ := newTestAgent(t, fake.New(fake.Step{Text: "hi"}), func(o *Options) { o.OnEvent = nil })
	a.emit(Event{Type: EventModelCall}) // must not panic
}
