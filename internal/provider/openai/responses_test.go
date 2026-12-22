package openai

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/geekjam/ezpi/internal/pi"
	"github.com/geekjam/ezpi/internal/provider"
)

func TestResponsesStreamText(t *testing.T) {
	var payload map[string]any
	var gotPath, gotAuth string
	base := newServer(t, fixture(t, "responses_text.sse"), func(r *http.Request, raw []byte) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("authorization")
		_ = json.Unmarshal(raw, &payload)
	})
	p, err := NewResponses(provider.Options{ID: "test", APIKey: "k", BaseURL: base})
	if err != nil {
		t.Fatalf("NewResponses: %v", err)
	}
	stream, err := p.Stream(context.Background(), testResponsesRequest())
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	events := collect(t, stream)

	if gotPath != "/v1/responses" || gotAuth != "Bearer k" {
		t.Errorf("path/auth = %q/%q", gotPath, gotAuth)
	}
	if payload["store"] != true || payload["max_output_tokens"] != float64(4096) {
		t.Errorf("payload = %#v", payload)
	}
	reasoning, _ := payload["reasoning"].(map[string]any)
	if reasoning["effort"] != "high" {
		t.Errorf("reasoning = %#v", payload["reasoning"])
	}
	if payload["instructions"] != "you are ezpi" {
		t.Errorf("instructions = %#v", payload["instructions"])
	}
	input, _ := payload["input"].([]any)
	if len(input) != 1 {
		t.Fatalf("input = %#v", payload["input"])
	}
	first, _ := input[0].(map[string]any)
	if first["role"] != "user" {
		t.Errorf("input[0] = %#v", first)
	}

	var text strings.Builder
	var usage *pi.Usage
	var stop pi.StopReason
	for _, event := range events {
		switch event.Type {
		case provider.EventText:
			text.WriteString(event.Text)
		case provider.EventUsage:
			usage = event.Usage
		case provider.EventDone:
			stop = event.StopReason
		case provider.EventError:
			t.Fatalf("unexpected error: %v", event.Err)
		}
	}
	if text.String() != "Hello there" {
		t.Errorf("text = %q", text.String())
	}
	if stop != pi.StopReasonStop {
		t.Errorf("stop = %q", stop)
	}
	if usage == nil {
		t.Fatal("usage missing")
	}
	if usage.Input != 100 || usage.Output != 2 || usage.CacheRead != 20 || usage.TotalTokens != 122 {
		t.Errorf("usage = %+v", usage)
	}
}

func TestResponsesStreamReasoning(t *testing.T) {
	base := newServer(t, fixture(t, "responses_reasoning.sse"), nil)
	p, _ := NewResponses(provider.Options{ID: "test", APIKey: "k", BaseURL: base})
	stream, err := p.Stream(context.Background(), testResponsesRequest())
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	events := collect(t, stream)

	var thinking strings.Builder
	var itemID, signature string
	for _, event := range events {
		if event.Type != provider.EventThinking {
			continue
		}
		thinking.WriteString(event.Text)
		if event.ItemID != "" {
			itemID = event.ItemID
		}
		if event.Signature != "" {
			signature = event.Signature
		}
	}
	if thinking.String() != "check the repo" {
		t.Errorf("thinking = %q", thinking.String())
	}
	if itemID != "rs_1" || signature != "enc-abc" {
		t.Errorf("item/signature = %q/%q", itemID, signature)
	}
}

func TestResponsesFunctionCall(t *testing.T) {
	base := newServer(t, fixture(t, "responses_function_call.sse"), nil)
	p, _ := NewResponses(provider.Options{ID: "test", APIKey: "k", BaseURL: base})
	stream, err := p.Stream(context.Background(), testResponsesRequest())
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
		}
	}
	if call == nil || call.ID != "call_a" || call.Name != "bash" || call.Arguments["command"] != "pwd" {
		t.Errorf("call = %+v", call)
	}
	if stop != pi.StopReasonStop {
		t.Errorf("stop = %q", stop)
	}
}

func TestResponsesErrorEvent(t *testing.T) {
	base := newServer(t, fixture(t, "responses_error.sse"), nil)
	p, _ := NewResponses(provider.Options{ID: "test", APIKey: "k", BaseURL: base})
	stream, err := p.Stream(context.Background(), testResponsesRequest())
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
	if !provider.IsKind(got, provider.ErrorRateLimit) {
		t.Errorf("error = %v", got)
	}
}

func TestResponsesInputItems(t *testing.T) {
	request := testResponsesRequest()
	store := false
	request.Model.Compat.SupportsStore = &store
	request.Messages = []pi.Message{
		pi.NewUserMessage("task"),
		{Role: pi.RoleAssistant, Content: []pi.ContentBlock{
			{Type: pi.BlockThinking, Thinking: "reasoning", ID: "rs_9", EncryptedContent: "enc-9"},
			pi.NewTextBlock("answer"),
			pi.NewToolCallBlock("call_a", "bash", map[string]any{"command": "pwd"}),
		}},
		pi.NewToolResultMessage("call_a", "bash", "/tmp", false),
	}
	body, err := buildResponsesRequest(request)
	if err != nil {
		t.Fatalf("buildResponsesRequest: %v", err)
	}
	if body.Store == nil || *body.Store {
		t.Errorf("store = %v", body.Store)
	}
	if len(body.Include) != 1 || body.Include[0] != "reasoning.encrypted_content" {
		t.Errorf("include = %#v", body.Include)
	}
	types := make([]string, 0, len(body.Input))
	for _, item := range body.Input {
		types = append(types, item.Type)
	}
	want := []string{"", "reasoning", "", "function_call", "function_call_output"}
	if strings.Join(types, ",") != strings.Join(want, ",") {
		t.Errorf("input item types = %v", types)
	}
	if body.Input[1].EncryptedContent != "enc-9" || body.Input[1].ID != "rs_9" {
		t.Errorf("reasoning item = %+v", body.Input[1])
	}
	if body.Input[3].Arguments != `{"command":"pwd"}` {
		t.Errorf("function call arguments = %q", body.Input[3].Arguments)
	}
}

// TestResponsesInputEmptyToolResult covers a tool that produced no text: the
// Responses API rejects a function_call_output without an output field, and
// invalid_request is not retryable, so the omission used to end the run.
func TestResponsesInputEmptyToolResult(t *testing.T) {
	request := testResponsesRequest()
	request.Messages = []pi.Message{
		pi.NewUserMessage("run it"),
		{Role: pi.RoleAssistant, Content: []pi.ContentBlock{
			pi.NewToolCallBlock("call_a", "bash", map[string]any{"command": "true"}),
		}},
		pi.NewToolResultMessage("call_a", "bash", "", false),
	}
	body, err := buildResponsesRequest(request)
	if err != nil {
		t.Fatalf("buildResponsesRequest: %v", err)
	}
	output := body.Input[len(body.Input)-1]
	if output.Type != "function_call_output" || output.CallID != "call_a" {
		t.Fatalf("output item = %+v", output)
	}
	if output.Output != any(provider.EmptyToolResultText) {
		t.Errorf("output = %v, want %q", output.Output, provider.EmptyToolResultText)
	}
	data, err := json.Marshal(output)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(data), `"output":"`+provider.EmptyToolResultText+`"`) {
		t.Errorf("encoded item = %s", data)
	}
	// Other item types must not grow an output field.
	user, err := json.Marshal(body.Input[0])
	if err != nil {
		t.Fatalf("marshal user: %v", err)
	}
	if strings.Contains(string(user), `"output"`) {
		t.Errorf("user item carries output: %s", user)
	}
}

// TestResponsesThinkingOff pins task 036: with --thinking off a reasoning
// model gets an explicit effort "none" (no summary), not an omitted field that
// falls back to the model default.
func TestResponsesThinkingOff(t *testing.T) {
	request := testResponsesRequest()
	request.Thinking = provider.ThinkingOff
	body, err := buildResponsesRequest(request)
	if err != nil {
		t.Fatalf("buildResponsesRequest: %v", err)
	}
	if body.Reasoning == nil || body.Reasoning.Effort != "none" || body.Reasoning.Summary != "" {
		t.Fatalf("reasoning = %+v, want effort none without summary", body.Reasoning)
	}
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(data), `"reasoning":{"effort":"none"}`) {
		t.Errorf("payload = %s", data)
	}

	// A non-reasoning model never carries a reasoning field.
	request = testResponsesRequest()
	request.Model.Reasoning = false
	body, err = buildResponsesRequest(request)
	if err != nil {
		t.Fatalf("buildResponsesRequest: %v", err)
	}
	if body.Reasoning != nil {
		t.Errorf("reasoning = %+v, want nil", body.Reasoning)
	}
}

func TestResponsesToolResultImages(t *testing.T) {
	request := testResponsesRequest()
	request.Messages = []pi.Message{
		pi.NewUserMessage("look at this"),
		{Role: pi.RoleAssistant, Content: []pi.ContentBlock{
			pi.NewToolCallBlock("call_a", "shot", map[string]any{}),
		}},
		{Role: pi.RoleToolResult, ToolCallID: "call_a", ToolName: "shot", Content: []pi.ContentBlock{
			pi.NewTextBlock("screenshot"),
			pi.NewImageBlock("aGk=", "image/png"),
		}},
	}
	body, err := buildResponsesRequest(request)
	if err != nil {
		t.Fatalf("buildResponsesRequest: %v", err)
	}
	output := body.Input[len(body.Input)-1]
	if output.Type != "function_call_output" || output.CallID != "call_a" {
		t.Fatalf("output item = %+v", output)
	}
	parts, ok := output.Output.([]responsesPart)
	if !ok {
		t.Fatalf("output = %#v, want an array of parts", output.Output)
	}
	if len(parts) != 2 {
		t.Fatalf("parts = %d, want 2", len(parts))
	}
	if parts[0].Type != "input_text" || parts[0].Text != "screenshot" {
		t.Errorf("text part = %+v", parts[0])
	}
	if parts[1].Type != "input_image" || parts[1].ImageURL != "data:image/png;base64,aGk=" || parts[1].Detail != "auto" {
		t.Errorf("image part = %+v", parts[1])
	}
	data, err := json.Marshal(output)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(data), `"output":[{"type":"input_text","text":"screenshot"},{"type":"input_image","image_url":"data:image/png;base64,aGk=","detail":"auto"}]`) {
		t.Errorf("encoded item = %s", data)
	}

	// An images-only tool result gets the see-attached note.
	request.Messages[2] = pi.Message{Role: pi.RoleToolResult, ToolCallID: "call_a", Content: []pi.ContentBlock{
		pi.NewImageBlock("aGk=", "image/png"),
	}}
	body, err = buildResponsesRequest(request)
	if err != nil {
		t.Fatalf("buildResponsesRequest: %v", err)
	}
	parts = body.Input[len(body.Input)-1].Output.([]responsesPart)
	if parts[0].Type != "input_text" || parts[0].Text != provider.SeeAttachedImageText {
		t.Errorf("image-only text part = %+v", parts[0])
	}
}

func TestResponsesUserImageDetailAuto(t *testing.T) {
	request := testResponsesRequest()
	request.Messages = []pi.Message{{Role: pi.RoleUser, Content: []pi.ContentBlock{
		pi.NewImageBlock("aGk=", "image/png"),
	}}}
	body, err := buildResponsesRequest(request)
	if err != nil {
		t.Fatalf("buildResponsesRequest: %v", err)
	}
	parts := body.Input[0].Content
	if len(parts) != 2 {
		t.Fatalf("parts = %+v", parts)
	}
	if parts[0].Type != "input_text" || parts[0].Text != provider.SeeAttachedImageText {
		t.Errorf("first part = %+v", parts[0])
	}
	if parts[1].Type != "input_image" || parts[1].ImageURL != "data:image/png;base64,aGk=" || parts[1].Detail != "auto" {
		t.Errorf("image part = %+v", parts[1])
	}
	data, err := json.Marshal(body.Input[0])
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(data), `"detail":"auto"`) {
		t.Errorf("encoded item = %s", data)
	}

	// A text block next to the image needs no note.
	request.Messages = []pi.Message{{Role: pi.RoleUser, Content: []pi.ContentBlock{
		pi.NewTextBlock("look"), pi.NewImageBlock("aGk=", "image/png"),
	}}}
	body, err = buildResponsesRequest(request)
	if err != nil {
		t.Fatalf("buildResponsesRequest: %v", err)
	}
	if parts = body.Input[0].Content; len(parts) != 2 || parts[0].Text != "look" || parts[1].Type != "input_image" {
		t.Errorf("parts = %+v", parts)
	}
}
