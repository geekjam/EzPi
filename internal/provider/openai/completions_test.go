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

func TestCompletionsStreamText(t *testing.T) {
	var payload map[string]any
	base := newServer(t, fixture(t, "completions_text.sse"), func(r *http.Request, raw []byte) {
		_ = json.Unmarshal(raw, &payload)
	})
	p, err := NewCompletions(provider.Options{ID: "test", APIKey: "k", BaseURL: base})
	if err != nil {
		t.Fatalf("NewCompletions: %v", err)
	}
	stream, err := p.Stream(context.Background(), testCompletionsRequest())
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	events := collect(t, stream)

	if options, _ := payload["stream_options"].(map[string]any); options["include_usage"] != true {
		t.Errorf("stream_options = %#v", payload["stream_options"])
	}
	if payload["reasoning_effort"] != "high" {
		t.Errorf("reasoning_effort = %#v", payload["reasoning_effort"])
	}
	messages, _ := payload["messages"].([]any)
	if len(messages) < 2 {
		t.Fatalf("messages = %#v", payload["messages"])
	}
	if first, _ := messages[0].(map[string]any); first["role"] != "system" {
		t.Errorf("messages[0] = %#v", messages[0])
	}

	var text strings.Builder
	var usage *pi.Usage
	for _, event := range events {
		switch event.Type {
		case provider.EventText:
			text.WriteString(event.Text)
		case provider.EventUsage:
			usage = event.Usage
		case provider.EventError:
			t.Fatalf("unexpected error: %v", event.Err)
		}
	}
	if text.String() != "Hello world" {
		t.Errorf("text = %q", text.String())
	}
	if usage == nil || usage.Input != 90 || usage.CacheRead != 10 || usage.TotalTokens != 102 {
		t.Errorf("usage = %+v", usage)
	}
}

func TestCompletionsToolCalls(t *testing.T) {
	base := newServer(t, fixture(t, "completions_tools.sse"), nil)
	p, _ := NewCompletions(provider.Options{ID: "test", APIKey: "k", BaseURL: base})
	stream, err := p.Stream(context.Background(), testCompletionsRequest())
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	events := collect(t, stream)

	var calls []*provider.ToolCall
	var stop pi.StopReason
	for _, event := range events {
		switch event.Type {
		case provider.EventToolCall:
			calls = append(calls, event.ToolCall)
		case provider.EventDone:
			stop = event.StopReason
		}
	}
	if len(calls) != 2 {
		t.Fatalf("calls = %#v", calls)
	}
	if calls[0].ID != "call_a" || calls[0].Name != "bash" || calls[0].Arguments["command"] != "pwd" {
		t.Errorf("call 0 = %+v", calls[0])
	}
	if calls[1].ID != "call_b" || calls[1].Arguments["command"] != "ls" {
		t.Errorf("call 1 = %+v", calls[1])
	}
	if stop != pi.StopReasonToolUse {
		t.Errorf("stop = %q", stop)
	}
}

func TestCompletionsReasoning(t *testing.T) {
	base := newServer(t, fixture(t, "completions_reasoning.sse"), nil)
	p, _ := NewCompletions(provider.Options{ID: "test", APIKey: "k", BaseURL: base})
	stream, err := p.Stream(context.Background(), testCompletionsRequest())
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	events := collect(t, stream)

	var thinking strings.Builder
	var usage *pi.Usage
	for _, event := range events {
		switch event.Type {
		case provider.EventThinking:
			thinking.WriteString(event.Text)
		case provider.EventUsage:
			usage = event.Usage
		}
	}
	if thinking.String() != "think first and more" {
		t.Errorf("thinking = %q", thinking.String())
	}
	if usage == nil || usage.Reasoning != 12 {
		t.Errorf("usage = %+v", usage)
	}
}

func TestCompletionsErrorEvent(t *testing.T) {
	base := newServer(t, fixture(t, "completions_error.sse"), nil)
	p, _ := NewCompletions(provider.Options{ID: "test", APIKey: "k", BaseURL: base})
	stream, err := p.Stream(context.Background(), testCompletionsRequest())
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

func TestCompletionsCompatMessages(t *testing.T) {
	request := testCompletionsRequest()
	request.Model.Compat = provider.Compat{
		SupportsDeveloperRole:                       boolPtr(true),
		RequiresToolResultName:                      boolPtr(true),
		RequiresAssistantAfterToolResult:            boolPtr(true),
		RequiresNonNullAssistantContent:             boolPtr(true),
		RequiresReasoningContentOnAssistantMessages: boolPtr(true),
		ThinkingFormat:                              "openrouter",
		SupportsReasoningEffort:                     boolPtr(true),
		MaxTokensField:                              "max_completion_tokens",
	}
	request.Messages = []pi.Message{
		pi.NewUserMessage("task"),
		{Role: pi.RoleAssistant, Content: []pi.ContentBlock{
			pi.NewThinkingBlock("why", "sig"),
			pi.NewToolCallBlock("call_a", "bash", map[string]any{"command": "pwd"}),
		}},
		pi.NewToolResultMessage("call_a", "bash", "/tmp", false),
	}
	body, err := buildCompletionsRequest(request)
	if err != nil {
		t.Fatalf("buildCompletionsRequest: %v", err)
	}
	if body.MaxCompletionTokens == nil || *body.MaxCompletionTokens != 4096 {
		t.Errorf("max_completion_tokens = %v", body.MaxCompletionTokens)
	}
	if body.Reasoning == nil || body.Reasoning.Effort != "high" {
		t.Errorf("reasoning = %+v", body.Reasoning)
	}
	roles := make([]string, 0, len(body.Messages))
	for _, message := range body.Messages {
		roles = append(roles, message.Role)
	}
	want := []string{"developer", "user", "assistant", "tool", "assistant"}
	if strings.Join(roles, ",") != strings.Join(want, ",") {
		t.Errorf("roles = %v", roles)
	}
	assistant := body.Messages[2]
	if assistant.ReasoningContent != "why" || len(assistant.ToolCalls) != 1 {
		t.Errorf("assistant = %+v", assistant)
	}
	tool := body.Messages[3]
	if tool.Name != "bash" || tool.ToolCallID != "call_a" {
		t.Errorf("tool = %+v", tool)
	}
	if body.Messages[4].Content != " " {
		t.Errorf("assistant after tool = %#v", body.Messages[4].Content)
	}
}

// TestCompletionsEmptyToolResult covers a tool that produced no text: an empty
// content string is ambiguous on OpenAI-compatible endpoints (some reject it,
// some treat it as a missing result), so the adapter sends the pi placeholder.
func TestCompletionsEmptyToolResult(t *testing.T) {
	request := testCompletionsRequest()
	request.Messages = []pi.Message{
		pi.NewUserMessage("run it"),
		{Role: pi.RoleAssistant, Content: []pi.ContentBlock{
			pi.NewToolCallBlock("call_a", "bash", map[string]any{"command": "true"}),
		}},
		pi.NewToolResultMessage("call_a", "bash", "   \n", false),
	}
	body, err := buildCompletionsRequest(request)
	if err != nil {
		t.Fatalf("buildCompletionsRequest: %v", err)
	}
	tool := body.Messages[len(body.Messages)-1]
	if tool.Role != "tool" || tool.ToolCallID != "call_a" {
		t.Fatalf("tool message = %+v", tool)
	}
	if tool.Content != provider.EmptyToolResultText {
		t.Errorf("content = %#v, want %q", tool.Content, provider.EmptyToolResultText)
	}
}

// TestCompletionsThinkingOffPayloads covers the per-format disable payload of
// task 036: --thinking off must reach endpoints whose reasoning is on by
// default. Unknown formats keep the old behavior of sending nothing, and
// reasoning_effort is never invented as "none".
func TestCompletionsThinkingOffPayloads(t *testing.T) {
	cases := []struct {
		format string
		want   string
	}{
		{"zai", `"thinking":{"type":"disabled"}`},
		{"deepseek", `"thinking":{"type":"disabled"}`},
		{"qwen", `"enable_thinking":false`},
		{"qwen-chat-template", `"chat_template_kwargs":{"enable_thinking":false,"preserve_thinking":true}`},
		{"openrouter", `"reasoning":{"effort":"none"}`},
		{"together", `"reasoning":{"enabled":false}`},
		{"string-thinking", `"thinking":"none"`},
		{"", ""},
		{"unknown", ""},
	}
	for _, tc := range cases {
		name := tc.format
		if name == "" {
			name = "unset"
		}
		t.Run(name, func(t *testing.T) {
			request := testCompletionsRequest()
			request.Model.Compat.ThinkingFormat = tc.format
			request.Thinking = provider.ThinkingOff
			body, err := buildCompletionsRequest(request)
			if err != nil {
				t.Fatalf("buildCompletionsRequest: %v", err)
			}
			data, err := json.Marshal(body)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			var payload map[string]any
			if err := json.Unmarshal(data, &payload); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if _, ok := payload["reasoning_effort"]; ok {
				t.Errorf("reasoning_effort sent on off: %s", data)
			}
			if tc.want == "" {
				for _, key := range []string{"thinking", "enable_thinking", "chat_template_kwargs", "reasoning"} {
					if _, ok := payload[key]; ok {
						t.Errorf("unexpected %q on off: %s", key, data)
					}
				}
				return
			}
			if !strings.Contains(string(data), tc.want) {
				t.Errorf("payload = %s, want %s", data, tc.want)
			}
		})
	}

	// A non-reasoning model gets no disable payload even when off is selected.
	request := testCompletionsRequest()
	request.Model.Reasoning = false
	request.Model.Compat.ThinkingFormat = "qwen"
	request.Thinking = provider.ThinkingOff
	body, err := buildCompletionsRequest(request)
	if err != nil {
		t.Fatalf("buildCompletionsRequest: %v", err)
	}
	if body.EnableThinking != nil || body.Thinking != nil || body.Reasoning != nil {
		t.Errorf("non-reasoning off sent thinking payload: %+v", body)
	}
}

// TestCompletionsReasoningEffortDefault covers the compat default: an unset
// supportsReasoningEffort means the endpoint supports it (pi's detectCompat
// default), so a reasoning model with a thinking level still sends
// reasoning_effort. Only an explicit false disables it.
func TestCompletionsReasoningEffortDefault(t *testing.T) {
	request := testCompletionsRequest()
	request.Model.Compat = provider.Compat{MaxTokensField: "max_tokens"}
	body, err := buildCompletionsRequest(request)
	if err != nil {
		t.Fatalf("buildCompletionsRequest: %v", err)
	}
	if body.ReasoningEffort != "high" {
		t.Errorf("reasoning_effort = %#v, want high", body.ReasoningEffort)
	}

	request.Model.Compat.SupportsReasoningEffort = boolPtr(false)
	body, err = buildCompletionsRequest(request)
	if err != nil {
		t.Fatalf("buildCompletionsRequest: %v", err)
	}
	if body.ReasoningEffort != "" || body.Reasoning != nil {
		t.Errorf("explicit false still sent reasoning: effort=%#v reasoning=%+v", body.ReasoningEffort, body.Reasoning)
	}
}

func TestCompletionsUserImages(t *testing.T) {
	request := testCompletionsRequest()
	request.Messages = []pi.Message{{Role: pi.RoleUser, Content: []pi.ContentBlock{
		pi.NewTextBlock("look"),
		pi.NewImageBlock("aGk=", "image/png"),
	}}}
	body, err := buildCompletionsRequest(request)
	if err != nil {
		t.Fatalf("buildCompletionsRequest: %v", err)
	}
	user := body.Messages[len(body.Messages)-1]
	parts, ok := user.Content.([]completionsPart)
	if !ok {
		t.Fatalf("content = %#v, want parts", user.Content)
	}
	if len(parts) != 2 || parts[0].Type != "text" || parts[0].Text != "look" {
		t.Fatalf("parts = %+v", parts)
	}
	if parts[1].Type != "image_url" || parts[1].ImageURL == nil || parts[1].ImageURL.URL != "data:image/png;base64,aGk=" {
		t.Errorf("image part = %+v", parts[1])
	}
	data, err := json.Marshal(user)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(data), `"content":[{"type":"text","text":"look"},{"type":"image_url","image_url":{"url":"data:image/png;base64,aGk="}}]`) {
		t.Errorf("encoded message = %s", data)
	}

	// A text-only message keeps the plain string content.
	request.Messages = []pi.Message{pi.NewUserMessage("plain")}
	body, err = buildCompletionsRequest(request)
	if err != nil {
		t.Fatalf("buildCompletionsRequest: %v", err)
	}
	if content := body.Messages[len(body.Messages)-1].Content; content != "plain" {
		t.Errorf("text-only content = %#v", content)
	}

	// An images-only message has no empty text part.
	request.Messages = []pi.Message{{Role: pi.RoleUser, Content: []pi.ContentBlock{
		pi.NewImageBlock("aGk=", "image/png"),
	}}}
	body, err = buildCompletionsRequest(request)
	if err != nil {
		t.Fatalf("buildCompletionsRequest: %v", err)
	}
	parts = body.Messages[len(body.Messages)-1].Content.([]completionsPart)
	if len(parts) != 1 || parts[0].Type != "image_url" {
		t.Errorf("image-only parts = %+v", parts)
	}
}

func TestCompletionsToolResultImages(t *testing.T) {
	request := testCompletionsRequest()
	request.Messages = []pi.Message{
		pi.NewUserMessage("take a shot"),
		{Role: pi.RoleAssistant, Content: []pi.ContentBlock{
			pi.NewToolCallBlock("call_a", "shot", map[string]any{}),
		}},
		{Role: pi.RoleToolResult, ToolCallID: "call_a", ToolName: "shot", Content: []pi.ContentBlock{
			pi.NewTextBlock("screenshot"),
			pi.NewImageBlock("aGk=", "image/png"),
		}},
	}
	body, err := buildCompletionsRequest(request)
	if err != nil {
		t.Fatalf("buildCompletionsRequest: %v", err)
	}
	var roles []string
	for _, message := range body.Messages {
		roles = append(roles, message.Role)
	}
	// system, user, assistant(tool call), tool, user(images)
	want := "system,user,assistant,tool,user"
	if strings.Join(roles, ",") != want {
		t.Fatalf("roles = %v, want %s", roles, want)
	}
	toolMsg := body.Messages[3]
	if toolMsg.Content != "screenshot" || toolMsg.ToolCallID != "call_a" {
		t.Errorf("tool message = %+v", toolMsg)
	}
	userMsg := body.Messages[4]
	parts, ok := userMsg.Content.([]completionsPart)
	if !ok {
		t.Fatalf("image user content = %#v", userMsg.Content)
	}
	if len(parts) != 2 || parts[0].Type != "text" || parts[0].Text != "Attached image(s) from tool result:" {
		t.Fatalf("parts = %+v", parts)
	}
	if parts[1].Type != "image_url" || parts[1].ImageURL == nil || parts[1].ImageURL.URL != "data:image/png;base64,aGk=" {
		t.Errorf("image part = %+v", parts[1])
	}

	// An images-only tool result sends the see-attached placeholder as the tool
	// text, and the image follows in the user message.
	request.Messages[2] = pi.Message{Role: pi.RoleToolResult, ToolCallID: "call_a", ToolName: "shot", Content: []pi.ContentBlock{
		pi.NewImageBlock("aGk=", "image/png"),
	}}
	body, err = buildCompletionsRequest(request)
	if err != nil {
		t.Fatalf("buildCompletionsRequest: %v", err)
	}
	if body.Messages[3].Content != provider.SeeAttachedImageText {
		t.Errorf("tool content = %#v, want %q", body.Messages[3].Content, provider.SeeAttachedImageText)
	}
	if parts := body.Messages[4].Content.([]completionsPart); parts[0].Text != "Attached image(s) from tool result:" {
		t.Errorf("parts = %+v", parts)
	}
}

func TestCompletionsToolResultImagesAssistantAfterTool(t *testing.T) {
	request := testCompletionsRequest()
	request.Model.Compat = provider.Compat{RequiresAssistantAfterToolResult: boolPtr(true)}
	request.Messages = []pi.Message{
		pi.NewUserMessage("take a shot"),
		{Role: pi.RoleAssistant, Content: []pi.ContentBlock{
			pi.NewToolCallBlock("call_a", "shot", map[string]any{}),
		}},
		{Role: pi.RoleToolResult, ToolCallID: "call_a", ToolName: "shot", Content: []pi.ContentBlock{
			pi.NewTextBlock("screenshot"),
			pi.NewImageBlock("aGk=", "image/png"),
		}},
	}
	body, err := buildCompletionsRequest(request)
	if err != nil {
		t.Fatalf("buildCompletionsRequest: %v", err)
	}
	var roles []string
	for _, message := range body.Messages {
		roles = append(roles, message.Role)
	}
	// system, user, assistant(call), tool, assistant(ack), user(images)
	want := "system,user,assistant,tool,assistant,user"
	if strings.Join(roles, ",") != want {
		t.Fatalf("roles = %v, want %s", roles, want)
	}
	if got := body.Messages[4].Content; got != "I have processed the tool results." {
		t.Errorf("assistant before images = %#v", got)
	}
	if parts, ok := body.Messages[5].Content.([]completionsPart); !ok || len(parts) != 2 {
		t.Errorf("image user message = %#v", body.Messages[5].Content)
	}
}
