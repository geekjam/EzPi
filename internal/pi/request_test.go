package pi

import "testing"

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
