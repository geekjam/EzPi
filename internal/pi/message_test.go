package pi

import (
	"encoding/json"
	"strings"
	"testing"
)

func roundTrip(t *testing.T, input string) []byte {
	t.Helper()
	var msg Message
	if err := json.Unmarshal([]byte(input), &msg); err != nil {
		t.Fatalf("unmarshal %s: %v", input, err)
	}
	data, err := json.Marshal(msg)
	if err != nil {
		t.Fatalf("marshal %s: %v", input, err)
	}
	return data
}

func TestMessageUserStringRoundTrip(t *testing.T) {
	input := `{"role":"user","content":"hello world","timestamp":1733234401000}`
	data := roundTrip(t, input)

	var got map[string]any
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("invalid JSON %s: %v", data, err)
	}
	if got["content"] != "hello world" {
		t.Errorf("content = %#v, want plain string", got["content"])
	}
	if _, ok := got["timestamp"]; !ok {
		t.Errorf("timestamp missing in %s", data)
	}
}

func TestMessageUserArrayRoundTrip(t *testing.T) {
	input := `{"role":"user","content":[{"type":"text","text":"a"},{"type":"text","text":"b"}]}`
	data := roundTrip(t, input)

	var got struct {
		Content []ContentBlock `json:"content"`
	}
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("invalid JSON %s: %v", data, err)
	}
	if len(got.Content) != 2 || got.Content[0].Text != "a" || got.Content[1].Text != "b" {
		t.Errorf("content = %#v", got.Content)
	}
}

func TestMessageAssistantBlocksRoundTrip(t *testing.T) {
	input := `{
		"role":"assistant",
		"content":[
			{"type":"thinking","thinking":"let me think","thinkingSignature":"sig1"},
			{"type":"text","text":"done"},
			{"type":"toolCall","id":"call_1","name":"bash","arguments":{"command":"ls"}}
		],
		"api":"anthropic-messages","provider":"anthropic-proxy","model":"claude-sonnet-5",
		"usage":{"input":100,"output":20,"cacheRead":10,"cacheWrite":5,"totalTokens":135,
		         "cost":{"input":0.001,"output":0.002,"cacheRead":0,"cacheWrite":0,"total":0.003}},
		"stopReason":"toolUse","timestamp":1733234402000
	}`
	data := roundTrip(t, input)

	var msg Message
	if err := json.Unmarshal(data, &msg); err != nil {
		t.Fatalf("unmarshal round-trip: %v", err)
	}
	if msg.Role != RoleAssistant || msg.API != "anthropic-messages" || msg.StopReason != StopReasonToolUse {
		t.Errorf("message metadata = %+v", msg)
	}
	if msg.Usage == nil || msg.Usage.Input != 100 || msg.Usage.TotalTokens != 135 {
		t.Errorf("usage = %+v", msg.Usage)
	}
	if msg.Usage.Cost == nil || msg.Usage.Cost.Total != 0.003 {
		t.Errorf("cost = %+v", msg.Usage.Cost)
	}
	if len(msg.Content) != 3 {
		t.Fatalf("blocks = %d, want 3", len(msg.Content))
	}
	if msg.Content[0].ThinkingSignature != "sig1" {
		t.Errorf("thinking signature = %q", msg.Content[0].ThinkingSignature)
	}
	calls := msg.ToolCalls()
	if len(calls) != 1 || calls[0].ID != "call_1" || calls[0].Arguments["command"] != "ls" {
		t.Errorf("tool calls = %#v", calls)
	}
}

func TestMessageToolResultRoundTrip(t *testing.T) {
	input := `{"role":"toolResult","toolCallId":"call_1","toolName":"bash",
	          "content":[{"type":"text","text":"output"}],"isError":true,"timestamp":3}`
	data := roundTrip(t, input)

	var msg Message
	if err := json.Unmarshal(data, &msg); err != nil {
		t.Fatalf("unmarshal round-trip: %v", err)
	}
	if msg.ToolCallID != "call_1" || msg.ToolName != "bash" || !msg.IsError {
		t.Errorf("message = %+v", msg)
	}
	var got map[string]any
	_ = json.Unmarshal(data, &got)
	if got["isError"] != true {
		t.Errorf("isError = %#v", got["isError"])
	}
}

func TestMessagePreservesUnknownFields(t *testing.T) {
	input := `{"role":"assistant","content":[{"type":"text","text":"hi","grounding":{"x":1}}],
	          "futureField":{"a":[1,2]},"usage":{"input":1,"output":2,"cacheRead":0,"cacheWrite":0,
	          "totalTokens":3,"futureUsage":"kept"},
	          "stopReason":"stop"}`
	data := roundTrip(t, input)
	text := string(data)

	for _, want := range []string{`"futureField":{"a":[1,2]}`, `"grounding":{"x":1}`, `"futureUsage":"kept"`} {
		if !strings.Contains(text, want) {
			t.Errorf("round-trip %s lost %s", text, want)
		}
	}
}

func TestMessageStopReasonValidation(t *testing.T) {
	for _, reason := range []StopReason{
		StopReasonStop, StopReasonLength, StopReasonToolUse,
		StopReasonError, StopReasonAborted, StopReasonDeferred,
	} {
		if !reason.Valid() {
			t.Errorf("%q should be valid", reason)
		}
	}
	if StopReason("pending").Valid() {
		t.Error("pending should be invalid")
	}
	if StopReason("").Valid() != true {
		t.Error("empty stopReason should stay valid for non-assistant messages")
	}

	var msg Message
	err := json.Unmarshal([]byte(`{"role":"assistant","content":[],"stopReason":"pending"}`), &msg)
	if err == nil {
		t.Fatal("expected invalid stopReason error")
	}
	if !strings.Contains(err.Error(), "stopReason") {
		t.Errorf("error = %v", err)
	}
}

func TestMessageStringsAndBlocks(t *testing.T) {
	msg := NewAssistantMessage(
		NewThinkingBlock("think", "sig"),
		NewTextBlock("part one "),
		NewTextBlock("part two"),
		NewToolCallBlock("id1", "bash", nil),
		NewImageBlock("aGk=", "image/png"),
	)
	if got := msg.TextContent(); got != "part one part two" {
		t.Errorf("TextContent = %q", got)
	}
	if !msg.HasToolCalls() || len(msg.ToolCalls()) != 1 {
		t.Errorf("HasToolCalls = %v", msg.HasToolCalls())
	}
	if msg.Content[3].Arguments == nil {
		t.Error("tool call arguments should default to an empty object")
	}

	clone := msg.Clone()
	clone.Content[3].Arguments["command"] = "changed"
	if msg.Content[3].Arguments["command"] != nil {
		t.Error("Clone should deep copy tool arguments")
	}
}

func TestMessageArgumentsAsJSONString(t *testing.T) {
	input := `{"role":"assistant","content":[{"type":"toolCall","id":"c1","name":"bash","arguments":"{\"command\":\"pwd\"}"}]}`
	data := roundTrip(t, input)

	var msg Message
	if err := json.Unmarshal(data, &msg); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if msg.Content[0].Arguments["command"] != "pwd" {
		t.Errorf("arguments = %#v", msg.Content[0].Arguments)
	}
}

func TestUsageContextTokens(t *testing.T) {
	cases := []struct {
		name  string
		usage Usage
		want  int
	}{
		{"total wins", Usage{Input: 10, Output: 5, CacheRead: 100, CacheWrite: 2, TotalTokens: 117}, 117},
		{"falls back to parts", Usage{Input: 10, Output: 5, CacheRead: 100, CacheWrite: 2}, 117},
		{"zero", Usage{}, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.usage.ContextTokens(); got != c.want {
				t.Errorf("ContextTokens() = %d, want %d", got, c.want)
			}
		})
	}
}
