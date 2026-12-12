package ext

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// logicHost loads a helper extension that exposes the ask extension's exported
// pure functions through the ordinary tool protocol.
func logicHost(t *testing.T) *Host {
	t.Helper()
	dir := t.TempDir()
	writeExtension(t, dir, "logic.js", `
import * as ask from "ezpi:ext/builtin/ask-user-question.js";

export default function (pi) {
  pi.registerTool({
    name: "ask_logic",
    description: "",
    parameters: { type: "object" },
    async execute(args) {
      const fn = ask[args.fn];
      if (typeof fn !== "function") throw new Error("no such export: " + args.fn);
      const out = fn(...(args.args || []));
      return { text: JSON.stringify(out === undefined ? null : out) };
    },
  });
}
`)
	return newTestHost(t, Options{ExtensionDir: dir, Disabled: []string{"ask-user-question"}})
}

// callLogic runs one exported pure function and decodes its JSON result.
func callLogic(t *testing.T, h *Host, fn string, args ...any) map[string]any {
	t.Helper()
	tool, ok := h.lookupTool("ask_logic")
	if !ok {
		t.Fatalf("logic extension did not load: %v %v", h.ToolNames(), h.Warnings())
	}
	payload, err := json.Marshal(map[string]any{"fn": fn, "args": args})
	if err != nil {
		t.Fatal(err)
	}
	out, err := h.invokeTool(context.Background(), tool.index, string(payload))
	if err != nil {
		t.Fatalf("%s: %v", fn, err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(out.Text), &decoded); err != nil {
		t.Fatalf("%s: result %q: %v", fn, out.Text, err)
	}
	return decoded
}

func question(text string, options ...map[string]any) map[string]any {
	labels := make([]map[string]any, len(options))
	for i, option := range options {
		labels[i] = option
	}
	return map[string]any{"question": text, "header": "H", "options": labels}
}

func option(label, description string) map[string]any {
	return map[string]any{"label": label, "description": description}
}

func TestAskValidationErrorCodes(t *testing.T) {
	h := logicHost(t)
	cases := []struct {
		name   string
		params map[string]any
		code   string
	}{
		{"no questions", map[string]any{"questions": []any{}}, "no_questions"},
		{"too many", map[string]any{"questions": []any{
			question("a", option("x", "x"), option("y", "y")),
			question("b", option("x", "x"), option("y", "y")),
			question("c", option("x", "x"), option("y", "y")),
			question("d", option("x", "x"), option("y", "y")),
			question("e", option("x", "x"), option("y", "y")),
		}}, "too_many_questions"},
		{"duplicate question", map[string]any{"questions": []any{
			question("same", option("x", "x"), option("y", "y")),
			question("same", option("x", "x"), option("y", "y")),
		}}, "duplicate_question"},
		{"one option", map[string]any{"questions": []any{
			question("q", option("x", "x")),
		}}, "empty_options"},
		{"reserved label", map[string]any{"questions": []any{
			question("q", option("Other", "x"), option("y", "y")),
		}}, "reserved_label"},
		{"reserved type something", map[string]any{"questions": []any{
			question("q", option("Type something.", "x"), option("y", "y")),
		}}, "reserved_label"},
		{"reserved next", map[string]any{"questions": []any{
			question("q", option("Next", "x"), option("y", "y")),
		}}, "reserved_label"},
		{"duplicate label", map[string]any{"questions": []any{
			question("q", option("x", "x"), option("x", "x")),
		}}, "duplicate_option_label"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := callLogic(t, h, "validateQuestionnaire", json.RawMessage(mustJSON(t, tc.params)))
			if got["ok"] != false || got["error"] != tc.code {
				t.Fatalf("got %v, want error %s", got, tc.code)
			}
		})
	}
	if got := callLogic(t, h, "validateQuestionnaire", json.RawMessage(mustJSON(t, map[string]any{
		"questions": []any{question("q", option("a", "a"), option("b", "b"))},
	}))); got["ok"] != true {
		t.Fatalf("valid questionnaire rejected: %v", got)
	}
	// reserved_label must win over duplicate_option_label.
	if got := callLogic(t, h, "validateQuestionnaire", json.RawMessage(mustJSON(t, map[string]any{
		"questions": []any{question("q", option("Other", "x"), option("Other", "y"))},
	}))); got["error"] != "reserved_label" {
		t.Fatalf("reserved check did not short-circuit: %v", got)
	}
}

func TestAskNormalizationBeforeValidation(t *testing.T) {
	h := logicHost(t)
	params := map[string]any{"questions": []any{
		question("first\r\nsecond\rthird", option("x", "a\rb"), option("y", "y\r\nz")),
	}}
	got := callLogic(t, h, "normalizeQuestionParams", json.RawMessage(mustJSON(t, params)))
	questions := got["questions"].([]any)
	q := questions[0].(map[string]any)
	if q["question"] != "first\nsecondthird" {
		t.Fatalf("question = %q", q["question"])
	}
	opts := q["options"].([]any)
	if opts[0].(map[string]any)["description"] != "ab" {
		t.Fatalf("description = %q", opts[0].(map[string]any)["description"])
	}
	if opts[1].(map[string]any)["description"] != "y\nz" {
		t.Fatalf("description = %q", opts[1].(map[string]any)["description"])
	}
}

func TestAskEnvelope(t *testing.T) {
	h := logicHost(t)
	params := map[string]any{"questions": []any{
		question("Which library?", option("A", "a"), option("B", "b")),
		question("Which features?", option("Cache", "c"), option("Logs", "l")),
	}}
	answer := func(index int, question string, kind string, value any, extra map[string]any) map[string]any {
		out := map[string]any{"questionIndex": index, "question": question, "kind": kind, "answer": value}
		for key, v := range extra {
			out[key] = v
		}
		return out
	}

	t.Run("single option", func(t *testing.T) {
		got := callLogic(t, h, "buildQuestionnaireResponse", json.RawMessage(mustJSON(t, map[string]any{
			"answers": []any{answer(0, "Which library?", "option", "A", nil)}, "cancelled": false,
		})), json.RawMessage(mustJSON(t, params)))
		text := contentText(t, got)
		want := `User has answered your questions: "Which library?"="A". unanswered: "Which features?". You can now continue with the user's answers in mind.`
		if text != want {
			t.Fatalf("text = %q want %q", text, want)
		}
		details := got["details"].(map[string]any)
		if len(details["unanswered"].([]any)) != 1 {
			t.Fatalf("details = %v", details)
		}
	})

	t.Run("multi with custom text", func(t *testing.T) {
		got := callLogic(t, h, "buildQuestionnaireResponse", json.RawMessage(mustJSON(t, map[string]any{
			"answers":   []any{answer(1, "Which features?", "multi", "and", map[string]any{"selected": []string{"Cache", "Logs"}})},
			"cancelled": false,
		})), json.RawMessage(mustJSON(t, params)))
		want := `User has answered your questions: "Which features?"="Cache, Logs, and". unanswered: "Which library?". You can now continue with the user's answers in mind.`
		if text := contentText(t, got); text != want {
			t.Fatalf("text = %q want %q", text, want)
		}
	})

	t.Run("preview notes and global note", func(t *testing.T) {
		got := callLogic(t, h, "buildQuestionnaireResponse", json.RawMessage(mustJSON(t, map[string]any{
			"answers": []any{
				answer(0, "Which library?", "option", "A", map[string]any{"preview": "mockup", "notes": "my note"}),
				answer(1, "Which features?", "custom", "something else", nil),
			},
			"cancelled":  false,
			"globalNote": "whole questionnaire",
		})), json.RawMessage(mustJSON(t, params)))
		want := `User has answered your questions: "Which library?"="A". selected preview: mockup. user notes: my note. "Which features?"="something else". global note: whole questionnaire. You can now continue with the user's answers in mind.`
		if text := contentText(t, got); text != want {
			t.Fatalf("text = %q want %q", text, want)
		}
	})

	t.Run("global note alone is an answer", func(t *testing.T) {
		got := callLogic(t, h, "buildQuestionnaireResponse", json.RawMessage(mustJSON(t, map[string]any{
			"answers": []any{}, "cancelled": false, "globalNote": "hello",
		})), json.RawMessage(mustJSON(t, params)))
		text := contentText(t, got)
		if text == "User declined to answer questions" {
			t.Fatal("global note collapsed to a decline")
		}
		if !contains(text, "global note: hello.") {
			t.Fatalf("text = %q", text)
		}
	})

	t.Run("decline", func(t *testing.T) {
		got := callLogic(t, h, "buildQuestionnaireResponse", json.RawMessage(mustJSON(t, map[string]any{
			"answers": []any{}, "cancelled": true,
		})), json.RawMessage(mustJSON(t, params)))
		if text := contentText(t, got); text != "User declined to answer questions" {
			t.Fatalf("text = %q", text)
		}
	})

	t.Run("cancelled note survives in details", func(t *testing.T) {
		got := callLogic(t, h, "buildQuestionnaireResponse", json.RawMessage(mustJSON(t, map[string]any{
			"answers": []any{}, "cancelled": true, "globalNote": "note",
		})), json.RawMessage(mustJSON(t, params)))
		if text := contentText(t, got); text != "User declined to answer questions" {
			t.Fatalf("text = %q", text)
		}
		details := got["details"].(map[string]any)
		if details["globalNote"] != "note" {
			t.Fatalf("details = %v", details)
		}
	})

	t.Run("empty answers decline", func(t *testing.T) {
		got := callLogic(t, h, "buildQuestionnaireResponse", json.RawMessage(mustJSON(t, map[string]any{
			"answers": []any{}, "cancelled": false,
		})), json.RawMessage(mustJSON(t, params)))
		if text := contentText(t, got); text != "User declined to answer questions" {
			t.Fatalf("text = %q", text)
		}
	})
}

// callLogicRaw runs one exported pure function and returns the raw JSON value.
func callLogicRaw(t *testing.T, h *Host, fn string, args ...any) json.RawMessage {
	t.Helper()
	tool, ok := h.lookupTool("ask_logic")
	if !ok {
		t.Fatalf("logic extension did not load: %v", h.Warnings())
	}
	payload, err := json.Marshal(map[string]any{"fn": fn, "args": args})
	if err != nil {
		t.Fatal(err)
	}
	out, err := h.invokeTool(context.Background(), tool.index, string(payload))
	if err != nil {
		t.Fatalf("%s: %v", fn, err)
	}
	return json.RawMessage(out.Text)
}

func TestAskFormatAnswerScalar(t *testing.T) {
	h := logicHost(t)
	cases := []struct {
		answer map[string]any
		want   string
	}{
		{map[string]any{"kind": "option", "answer": nil}, "(no input)"},
		{map[string]any{"kind": "option", "answer": "A"}, "A"},
		{map[string]any{"kind": "custom", "answer": ""}, "(no input)"},
		{map[string]any{"kind": "custom", "answer": "typed"}, "typed"},
		{map[string]any{"kind": "multi", "selected": []string{}}, "(no input)"},
		{map[string]any{"kind": "multi", "selected": []string{"A", "B"}}, "A, B"},
		{map[string]any{"kind": "multi", "selected": []string{"A"}, "answer": "and more"}, "A, and more"},
	}
	for _, tc := range cases {
		var got string
		if err := json.Unmarshal(callLogicRaw(t, h, "formatAnswerScalar", json.RawMessage(mustJSON(t, tc.answer))), &got); err != nil {
			t.Fatal(err)
		}
		if got != tc.want {
			t.Fatalf("formatAnswerScalar(%v) = %q want %q", tc.answer, got, tc.want)
		}
	}
}

func contentText(t *testing.T, result map[string]any) string {
	t.Helper()
	content, ok := result["content"].([]any)
	if !ok || len(content) == 0 {
		t.Fatalf("no content in %v", result)
	}
	block := content[0].(map[string]any)
	text, _ := block["text"].(string)
	return text
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func contains(text, want string) bool {
	return strings.Contains(text, want)
}
