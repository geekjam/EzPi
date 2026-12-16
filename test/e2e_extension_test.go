package test

// Extension host end-to-end coverage: the real QuickJS host loads the built-in
// ask-user-question extension, a fake provider calls it, a scripted presenter
// answers, and the model receives the envelope.

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/geekjam/ezpi/internal/agent"
	"github.com/geekjam/ezpi/internal/ext"
	"github.com/geekjam/ezpi/internal/headless"
	"github.com/geekjam/ezpi/internal/pi"
	"github.com/geekjam/ezpi/internal/provider"
	"github.com/geekjam/ezpi/internal/provider/fake"
	"github.com/geekjam/ezpi/internal/tool"
	"github.com/geekjam/ezpi/internal/tool/bash"
)

// answerScript answers one questionnaire by pressing keys, like a user would.
type answerScript struct {
	mu     sync.Mutex
	keys   []string
	frames []string
}

// RunComponent presents the component and plays the scripted keys.
func (s *answerScript) RunComponent(ctx context.Context, spec ext.ComponentSpec) error {
	for {
		lines, err := spec.Render(100, 40)
		if err != nil {
			return err
		}
		s.mu.Lock()
		s.frames = append(s.frames, strings.Join(lines, "\n"))
		if len(s.keys) == 0 {
			s.mu.Unlock()
			return nil
		}
		key := s.keys[0]
		s.keys = s.keys[1:]
		s.mu.Unlock()
		closed, err := spec.OnKey(key)
		if err != nil {
			return err
		}
		if closed {
			return nil
		}
	}
}

// sawFrame reports whether any rendered frame contains want.
func (s *answerScript) sawFrame(want string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, frame := range s.frames {
		if strings.Contains(frame, want) {
			return true
		}
	}
	return false
}

func TestExtensionAskUserQuestionRoundTrip(t *testing.T) {
	shell := resolveTestShell(t)
	dir := t.TempDir()
	bashTool, err := bash.New(bash.Config{
		ShellPath:      shell,
		Dir:            dir,
		DefaultTimeout: 30 * time.Second,
		MaxOutputChars: 65536,
		OutputsDir:     t.TempDir(),
	})
	if err != nil {
		t.Fatalf("bash.New: %v", err)
	}

	script := &answerScript{}
	host, err := ext.New(ext.Options{
		Cwd:      dir,
		AgentDir: t.TempDir(),
		Mode:     "test",
		HasUI:    true,
		Timeout:  10 * time.Second,
		UI:       script,
	})
	if err != nil {
		t.Fatalf("ext.New: %v", err)
	}
	defer host.Close()
	if warnings := host.Warnings(); len(warnings) > 0 {
		t.Fatalf("warnings: %v", warnings)
	}

	questions := []any{
		map[string]any{
			"header":      "Library",
			"question":    "Which library should we use?",
			"multiSelect": false,
			"options": []any{
				map[string]any{"label": "Standard", "description": "stdlib only", "preview": "package main\n\nfunc main() {}\n"},
				map[string]any{"label": "Charm", "description": "bubbletea"},
			},
		},
		map[string]any{
			"header":      "Extras",
			"question":    "Which extras?",
			"multiSelect": true,
			"options": []any{
				map[string]any{"label": "Logging", "description": "structured logs"},
				map[string]any{"label": "Metrics", "description": "counters"},
			},
		},
	}
	// Q1: pick the first option (it has a preview). Q2: check both extras,
	// move to Next, commit, then submit.
	script.keys = []string{
		"enter",
		"space", "down", "space",
		"down", "down", "enter",
		"enter",
	}

	steps := []fake.Step{
		{ToolCalls: []provider.ToolCall{{
			ID: "call_ask", Name: "ask_user_question",
			Arguments: map[string]any{"questions": questions},
		}}},
		{Text: "done"},
	}
	p := fake.New(steps...)
	ag, err := agent.New(agent.Options{
		Provider: p,
		// bash first, then extension tools: the same order the CLI wires.
		Tools:          tool.NewRegistry(append([]tool.Tool{bashTool}, host.Tools()...)...),
		ExtensionHooks: host,
		Warn:           func(message string) { t.Logf("warning: %s", message) },
		Model:          provider.Model{ID: "fake-model", API: "fake", MaxTokens: 4096},
		Session: agent.SessionInfo{
			Schema: 1, ID: "e2e-ext-session",
			Path: filepath.Join(dir, "session.jsonl"), Version: 3,
		},
		Retry: agent.RetryPolicy{Enabled: true, MaxRetries: 1, BaseDelay: time.Millisecond},
	})
	if err != nil {
		t.Fatalf("agent.New: %v", err)
	}

	events, err := drainEvents(ag, "ask the user")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	defer ag.Close()
	var toolResult string
	var display *tool.Display
	for _, event := range events {
		if event.Type == agent.EventToolEnd && event.Tool != nil && event.Tool.Name == "ask_user_question" {
			toolResult = event.Tool.Result
			display = event.Tool.Display
		}
	}

	if !script.sawFrame("Which library should we use?") {
		t.Fatal("the dialog never rendered the first question")
	}
	if !script.sawFrame("preview") {
		t.Fatal("the option preview was not rendered")
	}
	if !strings.Contains(toolResult, `"Which library should we use?"="Standard"`) {
		t.Fatalf("tool result = %q", toolResult)
	}
	if !strings.Contains(toolResult, `"Which extras?"="Logging, Metrics"`) {
		t.Fatalf("tool result = %q", toolResult)
	}
	if !strings.Contains(toolResult, "selected preview: ") {
		t.Fatalf("tool result = %q", toolResult)
	}
	if !strings.Contains(toolResult, "You can now continue with the user's answers in mind.") {
		t.Fatalf("tool result = %q", toolResult)
	}
	if display == nil {
		t.Fatal("no display block for the ask tool")
	}
	if len(display.Lines) != 2 || !strings.Contains(display.Lines[0], "Library") {
		t.Fatalf("display = %+v", display)
	}

	// The model saw the envelope in its second request, and the transcript
	// recorded the tool call in the session file.
	reqs := p.Requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d", len(reqs))
	}
	last := reqs[1]
	if !strings.Contains(requestText(last), "Which extras?") {
		t.Fatal("the second request does not carry the answer envelope")
	}
	if !strings.Contains(requestText(last), "Logging, Metrics") {
		t.Fatal("the multi-select answer did not reach the model")
	}
}

// TestExtensionAskHeadlessJSON drives the same questionnaire through
// `--json` and asserts the event stream and the session file.
func TestExtensionAskHeadlessJSON(t *testing.T) {
	shell := resolveTestShell(t)
	dir := t.TempDir()
	session := filepath.Join(dir, "session.jsonl")
	script := &answerScript{keys: []string{"enter", "enter"}}
	host, err := ext.New(ext.Options{
		Cwd: dir, AgentDir: t.TempDir(), Mode: "test", HasUI: true, Timeout: 10 * time.Second, UI: script,
	})
	if err != nil {
		t.Fatalf("ext.New: %v", err)
	}
	defer host.Close()

	questions := []any{map[string]any{
		"header": "Library", "question": "Which library?",
		"options": []any{
			map[string]any{"label": "Standard", "description": "stdlib"},
			map[string]any{"label": "Charm", "description": "bubbletea"},
		},
	}}
	steps := []fake.Step{
		{ToolCalls: []provider.ToolCall{{
			ID: "call_ask", Name: "ask_user_question",
			Arguments: map[string]any{"questions": questions},
		}}},
		{Text: "thanks"},
	}
	p := fake.New(steps...)
	bashTool, err := bash.New(bash.Config{
		ShellPath: shell, Dir: dir, DefaultTimeout: 30 * time.Second,
		MaxOutputChars: 65536, OutputsDir: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("bash.New: %v", err)
	}
	sessionFile, err := pi.CreateSession(session, pi.NewSessionHeader("e2e-json-session", dir, time.UnixMilli(1_700_000_000_000)))
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	ag, err := agent.New(agent.Options{
		Provider:       p,
		Tools:          tool.NewRegistry(append([]tool.Tool{bashTool}, host.Tools()...)...),
		ExtensionHooks: host,
		Model:          provider.Model{ID: "fake-model", API: "fake", MaxTokens: 4096},
		Session: agent.SessionInfo{
			Schema: 1, ID: "e2e-json-session", Path: session, Version: 3,
		},
		SessionFile: sessionFile,
		Retry:       agent.RetryPolicy{Enabled: true, MaxRetries: 1, BaseDelay: time.Millisecond},
	})
	if err != nil {
		t.Fatalf("agent.New: %v", err)
	}
	defer ag.Close()

	var out bytes.Buffer
	if err := headless.JSON(context.Background(), ag, "ask", &out); err != nil {
		t.Fatalf("JSON: %v", err)
	}
	types := map[string]int{}
	var toolEnd string
	for _, line := range nonEmptyLines(out.String()) {
		var event map[string]any
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("event line %q: %v", line, err)
		}
		kind, _ := event["type"].(string)
		types[kind]++
		if kind == "tool_end" {
			toolEnd, _ = event["result"].(string)
		}
	}
	if types["tool_start"] != 1 || types["tool_end"] != 1 {
		t.Fatalf("event types = %v", types)
	}
	if !strings.Contains(toolEnd, `"Which library?"="Standard"`) {
		t.Fatalf("tool_end result = %q", toolEnd)
	}
	data, err := os.ReadFile(session)
	if err != nil {
		t.Fatalf("session: %v", err)
	}
	if !strings.Contains(string(data), "ask_user_question") {
		t.Fatal("the session file does not record the extension tool call")
	}
	if !strings.Contains(string(data), "Which library?") {
		t.Fatal("the session file does not record the tool result")
	}
}

func TestExtensionAskWithoutUI(t *testing.T) {
	host, err := ext.New(ext.Options{Cwd: t.TempDir(), Mode: "test"})
	if err != nil {
		t.Fatalf("ext.New: %v", err)
	}
	defer host.Close()
	tools := host.Tools()
	if len(tools) != 1 {
		t.Fatalf("tools = %v", host.ToolNames())
	}
	result, err := tools[0].Call(context.Background(), map[string]any{
		"questions": []any{map[string]any{
			"header": "H", "question": "Q?",
			"options": []any{
				map[string]any{"label": "A", "description": "a"},
				map[string]any{"label": "B", "description": "b"},
			},
		}},
	})
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	// The reference returns the guidance as an ordinary result, so the model
	// reads it instead of seeing a bare tool failure.
	if !strings.Contains(result.Text, "UI not available") {
		t.Fatalf("text = %q", result.Text)
	}
	if result.Display == nil {
		t.Fatal("expected a display block")
	}
}

func TestExtensionDisableList(t *testing.T) {
	host, err := ext.New(ext.Options{Cwd: t.TempDir(), Mode: "test", Disabled: []string{"ask-user-question"}})
	if err != nil {
		t.Fatalf("ext.New: %v", err)
	}
	defer host.Close()
	if names := host.ToolNames(); len(names) != 0 {
		t.Fatalf("disabled extension still loaded: %v", names)
	}
}

// drainEvents runs one turn and returns every event.
func drainEvents(ag *agent.Agent, prompt string) ([]agent.Event, error) {
	var mu sync.Mutex
	var out []agent.Event
	ag.SetOnEvent(func(event agent.Event) {
		mu.Lock()
		out = append(out, event)
		mu.Unlock()
	})
	if _, err := ag.Run(context.Background(), prompt); err != nil {
		return nil, err
	}
	mu.Lock()
	defer mu.Unlock()
	return out, nil
}

// requestText flattens a provider request's content for substring checks.
func requestText(req provider.Request) string {
	data, err := json.Marshal(req)
	if err != nil {
		return ""
	}
	return string(data)
}
