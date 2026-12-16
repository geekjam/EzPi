package pi

import (
	"strings"
	"testing"
)

type sanitizedView struct {
	Role       string
	ToolCallID string
	Text       string
	IsError    bool
}

func viewMessages(messages []Message) []sanitizedView {
	views := make([]sanitizedView, 0, len(messages))
	for _, message := range messages {
		views = append(views, sanitizedView{
			Role:       message.Role,
			ToolCallID: message.ToolCallID,
			Text:       message.TextContent(),
			IsError:    message.IsError,
		})
	}
	return views
}

func TestSanitizeForRequest(t *testing.T) {
	assistantCall := func(stop StopReason, ids ...string) Message {
		blocks := make([]ContentBlock, 0, len(ids))
		for _, id := range ids {
			blocks = append(blocks, NewToolCallBlock(id, "bash", map[string]any{"command": "true"}))
		}
		message := NewAssistantMessage(blocks...)
		message.StopReason = stop
		return message
	}
	result := func(id, text string) Message {
		return NewToolResultMessage(id, "bash", text, false)
	}

	noResult := "No result provided"

	tests := []struct {
		name  string
		input []Message
		want  []sanitizedView
	}{
		{
			name:  "empty input",
			input: nil,
			want:  nil,
		},
		{
			name:  "user only",
			input: []Message{NewUserMessage("hello")},
			want:  []sanitizedView{{Role: RoleUser, Text: "hello"}},
		},
		{
			name: "well paired messages unchanged",
			input: []Message{
				NewUserMessage("run it"),
				assistantCall(StopReasonToolUse, "c1"),
				result("c1", "ok"),
			},
			want: []sanitizedView{
				{Role: RoleUser, Text: "run it"},
				{Role: RoleAssistant},
				{Role: RoleToolResult, ToolCallID: "c1", Text: "ok"},
			},
		},
		{
			name: "orphan call gets synthetic result",
			input: []Message{
				NewUserMessage("run it"),
				assistantCall(StopReasonToolUse, "c1"),
			},
			want: []sanitizedView{
				{Role: RoleUser, Text: "run it"},
				{Role: RoleAssistant},
				{Role: RoleToolResult, ToolCallID: "c1", Text: noResult, IsError: true},
			},
		},
		{
			name: "orphan result is dropped",
			input: []Message{
				NewUserMessage("run it"),
				result("c9", "late"),
			},
			want: []sanitizedView{{Role: RoleUser, Text: "run it"}},
		},
		{
			name: "empty tool call id is dropped",
			input: []Message{
				NewUserMessage("run it"),
				result("", "late"),
			},
			want: []sanitizedView{{Role: RoleUser, Text: "run it"}},
		},
		{
			name: "aborted assistant and its result are dropped",
			input: []Message{
				NewUserMessage("run it"),
				assistantCall(StopReasonAborted, "c1"),
				result("c1", "partial"),
				NewUserMessage("again"),
			},
			want: []sanitizedView{
				{Role: RoleUser, Text: "run it"},
				{Role: RoleUser, Text: "again"},
			},
		},
		{
			name: "empty assistant is dropped",
			input: []Message{
				NewUserMessage("run it"),
				NewAssistantMessage(),
				NewUserMessage("again"),
			},
			want: []sanitizedView{
				{Role: RoleUser, Text: "run it"},
				{Role: RoleUser, Text: "again"},
			},
		},
		{
			name: "error assistant and its result are dropped",
			input: []Message{
				assistantCall(StopReasonError, "c1"),
				result("c1", "partial"),
			},
			want: nil,
		},
		{
			name: "partial results only missing calls are filled",
			input: []Message{
				NewUserMessage("run it"),
				assistantCall(StopReasonToolUse, "c1", "c2", "c3"),
				result("c1", "one"),
				result("c3", "three"),
			},
			want: []sanitizedView{
				{Role: RoleUser, Text: "run it"},
				{Role: RoleAssistant},
				{Role: RoleToolResult, ToolCallID: "c1", Text: "one"},
				{Role: RoleToolResult, ToolCallID: "c3", Text: "three"},
				{Role: RoleToolResult, ToolCallID: "c2", Text: noResult, IsError: true},
			},
		},
		{
			name: "next assistant flushes pending calls",
			input: []Message{
				assistantCall(StopReasonToolUse, "c1"),
				NewAssistantMessage(NewTextBlock("done")),
				result("c1", "late"),
			},
			want: []sanitizedView{
				{Role: RoleAssistant},
				{Role: RoleToolResult, ToolCallID: "c1", Text: noResult, IsError: true},
				{Role: RoleAssistant, Text: "done"},
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			before := viewMessages(test.input)
			got := viewMessages(SanitizeForRequest(test.input))
			if len(got) != len(test.want) {
				t.Fatalf("got %d messages %#v, want %d %#v", len(got), got, len(test.want), test.want)
			}
			for i := range test.want {
				if got[i] != test.want[i] {
					t.Errorf("message %d = %#v, want %#v", i, got[i], test.want[i])
				}
			}
			// The input must not be modified.
			if after := viewMessages(test.input); len(after) != len(before) {
				t.Fatalf("input length changed: %d -> %d", len(before), len(after))
			} else {
				for i := range before {
					if before[i] != after[i] {
						t.Errorf("input message %d mutated: %#v -> %#v", i, before[i], after[i])
					}
				}
			}
		})
	}
}

// toolCallView renders one message as "role:id" pairs so a test can assert
// which ids a request carries: assistant messages list their tool call ids in
// order, tool results their toolCallId.
func toolCallView(messages []Message) []string {
	views := make([]string, 0, len(messages))
	for _, message := range messages {
		switch message.Role {
		case RoleAssistant:
			ids := make([]string, 0, len(message.Content))
			for _, call := range message.ToolCalls() {
				ids = append(ids, call.ID)
			}
			if len(ids) > 0 {
				views = append(views, RoleAssistant+":"+strings.Join(ids, ","))
				continue
			}
			views = append(views, RoleAssistant)
		case RoleToolResult:
			views = append(views, RoleToolResult+":"+message.ToolCallID)
		default:
			views = append(views, message.Role+":"+message.TextContent())
		}
	}
	return views
}

// TestSanitizeForRequestToolCallIDs covers the id repair: a proxy can derive
// the tool call id from the call's content hash, so the same tool with the
// same arguments gets the same id twice (task 031).
func TestSanitizeForRequestToolCallIDs(t *testing.T) {
	call := func(id string) ContentBlock { return NewToolCallBlock(id, "bash", map[string]any{"command": "true"}) }
	assistant := func(ids ...string) Message {
		blocks := make([]ContentBlock, 0, len(ids))
		for _, id := range ids {
			blocks = append(blocks, call(id))
		}
		message := NewAssistantMessage(blocks...)
		message.StopReason = StopReasonToolUse
		return message
	}
	result := func(id string) Message { return NewToolResultMessage(id, "bash", "ok", false) }
	longID := strings.Repeat("x", 64)

	tests := []struct {
		name  string
		input []Message
		want  []string
	}{
		{
			name: "repeated id across turns gets a counter suffix",
			input: []Message{
				assistant("call_0_aad84d7bf4c53dbb"),
				result("call_0_aad84d7bf4c53dbb"),
				assistant("call_0_aad84d7bf4c53dbb"),
				result("call_0_aad84d7bf4c53dbb"),
			},
			want: []string{
				RoleAssistant + ":call_0_aad84d7bf4c53dbb",
				RoleToolResult + ":call_0_aad84d7bf4c53dbb",
				RoleAssistant + ":call_0_aad84d7bf4c53dbb_2",
				RoleToolResult + ":call_0_aad84d7bf4c53dbb_2",
			},
		},
		{
			name: "repeated id inside one message and its results keep the order",
			input: []Message{
				assistant("dup", "dup", "dup"),
				result("dup"),
				result("dup"),
			},
			want: []string{
				RoleAssistant + ":dup,dup_2,dup_3",
				RoleToolResult + ":dup",
				RoleToolResult + ":dup_2",
				RoleToolResult + ":dup_3",
			},
		},
		{
			name: "empty id is generated and pairs with the empty result",
			input: []Message{
				assistant("", ""),
				result(""),
			},
			want: []string{
				RoleAssistant + ":call_1,call_2",
				RoleToolResult + ":call_1",
				RoleToolResult + ":call_2",
			},
		},
		{
			name: "generated id steps around a provider id with the same name",
			input: []Message{
				assistant("call_1"),
				result("call_1"),
				assistant(""),
				result(""),
			},
			// call_<n> counts the generated ids per request (n = 1 here), so
			// the collision is resolved with the usual counter suffix.
			want: []string{
				RoleAssistant + ":call_1",
				RoleToolResult + ":call_1",
				RoleAssistant + ":call_1_2",
				RoleToolResult + ":call_1_2",
			},
		},
		{
			name: "characters outside the provider set become underscores",
			input: []Message{
				assistant("call/1:2"),
				result("call/1:2"),
			},
			want: []string{
				RoleAssistant + ":call_1_2",
				RoleToolResult + ":call_1_2",
			},
		},
		{
			name: "normalization collisions are de-duplicated",
			input: []Message{
				assistant("a.b"),
				result("a.b"),
				assistant("a_b"),
				result("a_b"),
			},
			want: []string{
				RoleAssistant + ":a_b",
				RoleToolResult + ":a_b",
				RoleAssistant + ":a_b_2",
				RoleToolResult + ":a_b_2",
			},
		},
		{
			name: "long ids are truncated and the suffix stays inside the budget",
			input: []Message{
				assistant(longID+"/tail", longID+"/tail"),
				result(longID + "/tail"),
			},
			want: []string{
				RoleAssistant + ":" + longID + "," + longID[:62] + "_2",
				RoleToolResult + ":" + longID,
				RoleToolResult + ":" + longID[:62] + "_2",
			},
		},
		{
			name: "normalized id keeps the first occurrence untouched",
			input: []Message{
				assistant("call_1"),
				result("call_1"),
				assistant("call_1"),
				result("call_1"),
				assistant("call_1"),
				result("call_1"),
			},
			want: []string{
				RoleAssistant + ":call_1",
				RoleToolResult + ":call_1",
				RoleAssistant + ":call_1_2",
				RoleToolResult + ":call_1_2",
				RoleAssistant + ":call_1_3",
				RoleToolResult + ":call_1_3",
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			before := toolCallView(test.input)
			got := toolCallView(SanitizeForRequest(test.input))
			if strings.Join(got, "|") != strings.Join(test.want, "|") {
				t.Fatalf("got %v, want %v", got, test.want)
			}
			// The repair is idempotent: running it again changes nothing.
			again := toolCallView(SanitizeForRequest(SanitizeForRequest(test.input)))
			if strings.Join(again, "|") != strings.Join(test.want, "|") {
				t.Errorf("second pass = %v, want %v", again, test.want)
			}
			// The input must not be modified.
			if after := toolCallView(test.input); strings.Join(after, "|") != strings.Join(before, "|") {
				t.Errorf("input mutated: %v -> %v", before, after)
			}
		})
	}
}

// TestSanitizeForRequestToolCallIDsDeterministic pins that the generated ids
// depend only on the input, so a growing context keeps the ids it already sent
// (prompt cache) instead of renumbering them.
func TestSanitizeForRequestToolCallIDsDeterministic(t *testing.T) {
	message := NewAssistantMessage(
		NewToolCallBlock("", "bash", map[string]any{"command": "true"}),
		NewToolCallBlock("dup", "bash", map[string]any{"command": "true"}),
		NewToolCallBlock("dup", "bash", map[string]any{"command": "true"}),
	)
	message.StopReason = StopReasonToolUse
	input := []Message{NewUserMessage("run it"), message}

	first := toolCallView(SanitizeForRequest(input))
	second := toolCallView(SanitizeForRequest(append(append([]Message{}, input...), NewUserMessage("again"))))
	if len(second) < len(first) || strings.Join(second[:len(first)], "|") != strings.Join(first, "|") {
		t.Fatalf("prefix changed: %v -> %v", first, second)
	}
	if first[1] != RoleAssistant+":call_1,dup,dup_2" {
		t.Fatalf("ids = %v", first)
	}
}
