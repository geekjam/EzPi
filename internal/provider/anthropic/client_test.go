package anthropic

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/geekjam/ezpi/internal/pi"
	"github.com/geekjam/ezpi/internal/provider"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "providers", "anthropic", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return data
}

func newTestClient(t *testing.T, body []byte, handler func(w http.ResponseWriter, r *http.Request)) provider.Provider {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if handler != nil {
			handler(w, r)
		}
		w.Header().Set("content-type", "text/event-stream")
		_, _ = w.Write(body)
	}))
	t.Cleanup(server.Close)
	p, err := New(provider.Options{
		ID:      "test-provider",
		APIKey:  "test-key",
		BaseURL: server.URL,
		// Fast idle timeout so a broken fixture fails quickly.
		IdleTimeout: 2 * time.Second,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return p
}

func collect(t *testing.T, stream provider.Stream) []provider.Event {
	t.Helper()
	defer stream.Close()
	var events []provider.Event
	for event := range stream.Events() {
		events = append(events, event)
	}
	return events
}

func testRequest() provider.Request {
	return provider.Request{
		Model: provider.Model{
			ID: "claude-sonnet-5", API: "anthropic-messages", Reasoning: true,
			MaxTokens: 4096,
		},
		System:   "you are ezpi",
		Messages: []pi.Message{pi.NewUserMessage("hi")},
		Thinking: provider.ThinkingHigh,
		Tools: []provider.ToolSpec{{
			Name:        "bash",
			Description: "run a command",
			Parameters:  map[string]any{"type": "object"},
		}},
	}
}

func TestStreamTextAndUsage(t *testing.T) {
	var gotPath, gotKey, gotVersion string
	var payload map[string]any
	p := newTestClient(t, fixture(t, "text.sse"), func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotKey = r.Header.Get("x-api-key")
		gotVersion = r.Header.Get("anthropic-version")
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &payload)
	})

	stream, err := p.Stream(context.Background(), testRequest())
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	events := collect(t, stream)

	if gotPath != "/v1/messages" || gotKey != "test-key" || gotVersion != apiVersion {
		t.Errorf("request path/key/version = %q/%q/%q", gotPath, gotKey, gotVersion)
	}
	if payload["model"] != "claude-sonnet-5" || payload["stream"] != true {
		t.Errorf("payload = %#v", payload)
	}
	if payload["system"] != "you are ezpi" {
		t.Errorf("system = %#v", payload["system"])
	}
	// The 16384 budget for high does not fit under max_tokens=4096: the budget
	// is clamped to max_tokens - thinkingHeadroom (1024) instead of raising
	// max_tokens over the model cap (task 036).
	if thinking, _ := payload["thinking"].(map[string]any); thinking["budget_tokens"] != float64(3072) {
		t.Errorf("thinking = %#v", payload["thinking"])
	}
	if payload["max_tokens"] != float64(4096) {
		t.Errorf("max_tokens = %#v, want 4096", payload["max_tokens"])
	}
	tools, _ := payload["tools"].([]any)
	if len(tools) != 1 {
		t.Fatalf("tools = %#v", payload["tools"])
	}
	if tool, _ := tools[0].(map[string]any); tool["name"] != "bash" {
		t.Errorf("tool = %#v", tools[0])
	}

	var text strings.Builder
	var usage *pi.Usage
	var done bool
	for _, event := range events {
		switch event.Type {
		case provider.EventText:
			text.WriteString(event.Text)
		case provider.EventUsage:
			usage = event.Usage
		case provider.EventDone:
			done = true
			if event.StopReason != pi.StopReasonStop {
				t.Errorf("stop reason = %q", event.StopReason)
			}
		case provider.EventError:
			t.Fatalf("unexpected error: %v", event.Err)
		}
	}
	if text.String() != "Hello world" {
		t.Errorf("text = %q", text.String())
	}
	if !done {
		t.Error("done event missing")
	}
	if usage == nil {
		t.Fatal("usage event missing")
	}
	if usage.Input != 120 || usage.Output != 2 || usage.CacheRead != 30 || usage.CacheWrite != 10 {
		t.Errorf("usage = %+v", usage)
	}
	if usage.TotalTokens != 162 {
		t.Errorf("total tokens = %d", usage.TotalTokens)
	}
}

func TestStreamThinkingAndSignature(t *testing.T) {
	p := newTestClient(t, fixture(t, "thinking.sse"), nil)
	stream, err := p.Stream(context.Background(), testRequest())
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	events := collect(t, stream)

	var thinking strings.Builder
	var signature string
	for _, event := range events {
		if event.Type != provider.EventThinking {
			continue
		}
		thinking.WriteString(event.Text)
		if event.Signature != "" {
			signature = event.Signature
		}
	}
	if thinking.String() != "step by step" {
		t.Errorf("thinking = %q", thinking.String())
	}
	if signature != "sig-xyz" {
		t.Errorf("signature = %q", signature)
	}
}

func TestStreamToolUseArguments(t *testing.T) {
	p := newTestClient(t, fixture(t, "tool_use.sse"), nil)
	stream, err := p.Stream(context.Background(), testRequest())
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	events := collect(t, stream)

	var call *provider.ToolCall
	var stop pi.StopReason
	for _, event := range events {
		switch event.Type {
		case provider.EventToolCall:
			call = event.ToolCall
		case provider.EventDone:
			stop = event.StopReason
		case provider.EventError:
			t.Fatalf("unexpected error: %v", event.Err)
		}
	}
	if call == nil {
		t.Fatal("tool call missing")
	}
	if call.ID != "toolu_1" || call.Name != "bash" || call.Arguments["command"] != "pwd" {
		t.Errorf("tool call = %+v", call)
	}
	if stop != pi.StopReasonToolUse {
		t.Errorf("stop reason = %q", stop)
	}
}

func TestStreamToolUseTruncatedArguments(t *testing.T) {
	body := []byte(strings.Join([]string{
		`event: message_start`,
		`data: {"type":"message_start","message":{"id":"msg_4","type":"message","role":"assistant","model":"claude-sonnet-5","content":[],"usage":{"input_tokens":10,"output_tokens":0}}}`,
		``,
		`event: content_block_start`,
		`data: {"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_cut","name":"bash","input":{}}}`,
		``,
		`event: content_block_delta`,
		`data: {"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"command\":\"ls -la /very/long"}}`,
		``,
		`event: content_block_stop`,
		`data: {"type":"content_block_stop","index":0}`,
		``,
		`event: message_delta`,
		`data: {"type":"message_delta","delta":{"stop_reason":"max_tokens"},"usage":{"output_tokens":4096}}`,
		``,
		`event: message_stop`,
		`data: {"type":"message_stop"}`,
		``,
	}, "\n"))
	p := newTestClient(t, body, nil)
	stream, err := p.Stream(context.Background(), testRequest())
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	events := collect(t, stream)

	var call *provider.ToolCall
	for _, event := range events {
		switch event.Type {
		case provider.EventToolCall:
			call = event.ToolCall
		case provider.EventError:
			t.Fatalf("unexpected error: %v", event.Err)
		}
	}
	if call == nil {
		t.Fatal("tool call missing")
	}
	raw, _ := call.Arguments["_raw"].(string)
	if !strings.Contains(raw, `"command":"ls -la /very/long`) {
		t.Errorf("raw arguments = %q", raw)
	}
}

func TestStreamErrorEvent(t *testing.T) {
	p := newTestClient(t, fixture(t, "error.sse"), nil)
	stream, err := p.Stream(context.Background(), testRequest())
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	events := collect(t, stream)

	var got error
	for _, event := range events {
		if event.Type == provider.EventError {
			got = event.Err
		}
	}
	if got == nil {
		t.Fatal("error event missing")
	}
	if !provider.IsKind(got, provider.ErrorTransient) {
		t.Errorf("kind = %v, want transient", got)
	}
}

func TestHTTPErrorClassification(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("retry-after", "2")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"type":"error","error":{"type":"rate_limit_error","message":"slow down"}}`))
	}))
	defer server.Close()

	p, err := New(provider.Options{ID: "test", APIKey: "k", BaseURL: server.URL})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	_, err = p.Stream(context.Background(), testRequest())
	if err == nil {
		t.Fatal("expected error")
	}
	var classified *provider.Error
	if !errors.As(err, &classified) {
		t.Fatalf("error type = %T", err)
	}
	if classified.Kind != provider.ErrorRateLimit || classified.Status != 429 {
		t.Errorf("classified = %+v", classified)
	}
	if classified.RetryAfter != 2*time.Second {
		t.Errorf("retry after = %v", classified.RetryAfter)
	}
}

func TestBuildRequestMessages(t *testing.T) {
	request := testRequest()
	request.Model.Compat.AllowEmptySignature = boolPtr(false)
	request.Messages = []pi.Message{
		pi.NewUserMessage("task"),
		pi.NewAssistantMessage(
			pi.NewThinkingBlock("no signature", ""),
			pi.NewTextBlock("working"),
			pi.NewToolCallBlock("call_1", "bash", map[string]any{"command": "pwd"}),
		),
		pi.NewToolResultMessage("call_1", "bash", "/tmp", false),
		pi.NewToolResultMessage("call_2", "bash", "boom", true),
	}
	body, err := buildRequest(request)
	if err != nil {
		t.Fatalf("buildRequest: %v", err)
	}
	if len(body.Messages) != 3 {
		t.Fatalf("messages = %d, want 3", len(body.Messages))
	}
	assistant := body.Messages[1]
	if len(assistant.Content) != 2 {
		t.Fatalf("assistant blocks = %#v", assistant.Content)
	}
	if assistant.Content[0].Type != "text" || assistant.Content[1].Type != "tool_use" {
		t.Errorf("assistant blocks = %#v", assistant.Content)
	}
	results := body.Messages[2]
	if len(results.Content) != 2 {
		t.Fatalf("tool results = %#v", results.Content)
	}
	if results.Content[1].IsError == nil || !*results.Content[1].IsError {
		t.Errorf("second tool result should be an error: %#v", results.Content[1])
	}
}

func boolPtr(v bool) *bool { return &v }

func TestUserImageBlock(t *testing.T) {
	request := testRequest()
	request.Messages = []pi.Message{{Role: pi.RoleUser, Content: []pi.ContentBlock{
		pi.NewTextBlock("look"),
		pi.NewImageBlock("aGk=", "image/png"),
	}}}
	body, err := buildRequest(request)
	if err != nil {
		t.Fatalf("buildRequest: %v", err)
	}
	blocks := body.Messages[0].Content
	if len(blocks) != 2 || blocks[1].Type != "image" || blocks[1].Source.Data != "aGk=" {
		t.Errorf("blocks = %#v", blocks)
	}
}

// TestBuildRequestThinkingClampsAndHandlesOff pins task 036: max_tokens never
// exceeds the model cap, --thinking off becomes an explicit disabled payload
// for reasoning models, and an unusable budget drops thinking instead of
// sending an illegal request.
func TestBuildRequestThinkingClampsAndHandlesOff(t *testing.T) {
	// off sends {type:disabled} with no budget_tokens.
	request := testRequest()
	request.Thinking = provider.ThinkingOff
	body, err := buildRequest(request)
	if err != nil {
		t.Fatalf("buildRequest: %v", err)
	}
	if body.Thinking == nil || body.Thinking.Type != "disabled" || body.Thinking.BudgetTokens != 0 {
		t.Fatalf("thinking = %+v", body.Thinking)
	}
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(data), `"thinking":{"type":"disabled"}`) {
		t.Errorf("payload = %s", data)
	}

	// A requested max_tokens above the model cap is clamped to the cap.
	request = testRequest()
	request.MaxTokens = 66560
	request.Model.MaxTokens = 65536
	request.Thinking = provider.ThinkingMax
	body, err = buildRequest(request)
	if err != nil {
		t.Fatalf("buildRequest: %v", err)
	}
	if body.MaxTokens != 65536 {
		t.Errorf("max_tokens = %d, want 65536", body.MaxTokens)
	}
	if body.Thinking == nil || body.Thinking.BudgetTokens != 65536-1024 {
		t.Errorf("thinking = %+v, want budget %d", body.Thinking, 65536-1024)
	}

	// No legal budget (max_tokens <= 2048) drops thinking rather than sending
	// a budget that eats the whole answer.
	request = testRequest()
	request.MaxTokens = 1536
	request.Model.MaxTokens = 1536
	request.Thinking = provider.ThinkingHigh
	body, err = buildRequest(request)
	if err != nil {
		t.Fatalf("buildRequest: %v", err)
	}
	if body.Thinking != nil {
		t.Errorf("thinking = %+v, want nil", body.Thinking)
	}
	if body.MaxTokens != 1536 {
		t.Errorf("max_tokens = %d, want 1536", body.MaxTokens)
	}

	// A non-reasoning model never gets a disabled payload.
	request = testRequest()
	request.Model.Reasoning = false
	request.Thinking = provider.ThinkingOff
	body, err = buildRequest(request)
	if err != nil {
		t.Fatalf("buildRequest: %v", err)
	}
	if body.Thinking != nil {
		t.Errorf("thinking = %+v, want nil", body.Thinking)
	}
}

// TestBuildRequestEmptyToolResult covers a tool that produced no text (bash
// "true", a silent mkdir). The block must still carry its content field: a
// tool_result without one drops the payload the model is supposed to see, and
// some Anthropic-compatible proxies reject it outright.
func TestBuildRequestEmptyToolResult(t *testing.T) {
	request := testRequest()
	request.Messages = []pi.Message{
		pi.NewUserMessage("run it"),
		pi.NewAssistantMessage(pi.NewToolCallBlock("call_1", "bash", map[string]any{"command": "true"})),
		pi.NewToolResultMessage("call_1", "bash", "", false),
	}
	body, err := buildRequest(request)
	if err != nil {
		t.Fatalf("buildRequest: %v", err)
	}
	results := body.Messages[2].Content
	if len(results) != 1 || results[0].Type != "tool_result" {
		t.Fatalf("tool results = %#v", results)
	}
	if results[0].Content != any(provider.EmptyToolResultText) {
		t.Errorf("content = %v, want %q", results[0].Content, provider.EmptyToolResultText)
	}
	// The field must survive encoding, not just the struct.
	data, err := json.Marshal(results[0])
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(data), `"content":"`+provider.EmptyToolResultText+`"`) {
		t.Errorf("encoded block = %s", data)
	}
}

func TestToolResultWithImages(t *testing.T) {
	request := testRequest()
	request.Messages = []pi.Message{
		pi.NewUserMessage("look at this"),
		pi.NewAssistantMessage(pi.NewToolCallBlock("call_1", "shot", map[string]any{})),
		{Role: pi.RoleToolResult, ToolCallID: "call_1", ToolName: "shot", Content: []pi.ContentBlock{
			pi.NewTextBlock("screenshot"),
			pi.NewImageBlock("aGk=", "image/png"),
			pi.NewImageBlock("aGQ=", "image/jpeg"),
		}},
	}
	body, err := buildRequest(request)
	if err != nil {
		t.Fatalf("buildRequest: %v", err)
	}
	block := body.Messages[2].Content[0]
	if block.Type != "tool_result" {
		t.Fatalf("block = %+v", block)
	}
	content, ok := block.Content.([]wireBlock)
	if !ok {
		t.Fatalf("content = %#v, want an array of blocks", block.Content)
	}
	if len(content) != 3 {
		t.Fatalf("content blocks = %d, want 3", len(content))
	}
	if content[0].Type != "text" || content[0].Text != "screenshot" {
		t.Errorf("text block = %+v", content[0])
	}
	if content[1].Type != "image" || content[1].Source == nil || content[1].Source.Type != "base64" ||
		content[1].Source.MediaType != "image/png" || content[1].Source.Data != "aGk=" {
		t.Errorf("image block 0 = %+v", content[1])
	}
	if content[2].Source == nil || content[2].Source.MediaType != "image/jpeg" || content[2].Source.Data != "aGQ=" {
		t.Errorf("image block 1 = %+v", content[2])
	}
	data, err := json.Marshal(block)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(data), `"content":[{"type":"text","text":"screenshot"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"aGk="}}`) {
		t.Errorf("encoded block = %s", data)
	}

	// An images-only tool result gets the see-attached note.
	request.Messages[2] = pi.Message{Role: pi.RoleToolResult, ToolCallID: "call_1", Content: []pi.ContentBlock{
		pi.NewImageBlock("aGk=", "image/png"),
	}}
	body, err = buildRequest(request)
	if err != nil {
		t.Fatalf("buildRequest: %v", err)
	}
	content = body.Messages[2].Content[0].Content.([]wireBlock)
	if content[0].Type != "text" || content[0].Text != provider.SeeAttachedImageText {
		t.Errorf("image-only text block = %+v", content[0])
	}
}

func TestUserImageOnlyAddsSeeAttached(t *testing.T) {
	request := testRequest()
	request.Messages = []pi.Message{{Role: pi.RoleUser, Content: []pi.ContentBlock{
		pi.NewImageBlock("aGk=", "image/png"),
	}}}
	body, err := buildRequest(request)
	if err != nil {
		t.Fatalf("buildRequest: %v", err)
	}
	blocks := body.Messages[0].Content
	if len(blocks) != 2 {
		t.Fatalf("blocks = %#v", blocks)
	}
	if blocks[0].Type != "text" || blocks[0].Text != provider.SeeAttachedImageText {
		t.Errorf("first block = %+v", blocks[0])
	}
	if blocks[1].Type != "image" || blocks[1].Source == nil || blocks[1].Source.Data != "aGk=" {
		t.Errorf("image block = %+v", blocks[1])
	}

	// A text block next to the image needs no note.
	request.Messages = []pi.Message{{Role: pi.RoleUser, Content: []pi.ContentBlock{
		pi.NewTextBlock("look"), pi.NewImageBlock("aGk=", "image/png"),
	}}}
	body, err = buildRequest(request)
	if err != nil {
		t.Fatalf("buildRequest: %v", err)
	}
	if blocks = body.Messages[0].Content; len(blocks) != 2 || blocks[0].Text != "look" {
		t.Errorf("blocks = %#v", blocks)
	}
}
