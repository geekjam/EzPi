package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cnjam/ezpi/internal/log"
	"github.com/cnjam/ezpi/internal/pi"
	"github.com/cnjam/ezpi/internal/provider"
	"github.com/cnjam/ezpi/internal/provider/fake"
)

func newSessionForTest(t *testing.T) *pi.Session {
	t.Helper()
	path := filepath.Join(t.TempDir(), "--proj--", "session.jsonl")
	session, err := pi.CreateSession(path, pi.NewSessionHeader("test-session", "/proj", time.UnixMilli(1_700_000_000_000)))
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	t.Cleanup(func() { session.Close() })
	return session
}

func messageEntries(t *testing.T, session *pi.Session) []*pi.Entry {
	t.Helper()
	var messages []*pi.Entry
	for _, entry := range session.Entries() {
		if entry.Type == pi.EntryTypeMessage {
			messages = append(messages, entry)
		}
	}
	return messages
}

func TestRunPersistsSessionEntries(t *testing.T) {
	session := newSessionForTest(t)
	p := fake.New(fake.Step{
		Text: "hello",
		Usage: &pi.Usage{
			Input: 10, Output: 5, TotalTokens: 15,
			Cost: &pi.Cost{Input: 0.1, Output: 0.2, Total: 0.3},
		},
	})
	a, _, _ := newTestAgent(t, p, func(options *Options) {
		options.SessionFile = session
		options.SessionSections = map[string]string{"preamble": "you are ezpi"}
	})

	if _, err := a.Run(context.Background(), "hi"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	entries := messageEntries(t, session)
	if len(entries) != 3 {
		t.Fatalf("message entries = %d", len(entries))
	}
	wantRoles := []string{pi.RoleSystem, pi.RoleUser, pi.RoleAssistant}
	for i, want := range wantRoles {
		if entries[i].Message == nil || entries[i].Message.Role != want {
			t.Errorf("entry %d role = %+v, want %s", i, entries[i].Message, want)
		}
	}
	system := entries[0].Message
	if system.Sections["preamble"] != "you are ezpi" {
		t.Errorf("sections = %v", system.Sections)
	}
	if len(system.ToolsAdded) == 0 {
		t.Errorf("toolsAdded is empty")
	}
	assistant := entries[2].Message
	if assistant.API != "fake" || assistant.Provider != "fake" || assistant.Model != "fake-model" {
		t.Errorf("assistant metadata = %+v", assistant)
	}
	if assistant.Usage == nil || assistant.Usage.TotalTokens != 15 {
		t.Errorf("assistant usage = %+v", assistant.Usage)
	}
	if assistant.StopReason != pi.StopReasonStop {
		t.Errorf("assistant stop reason = %q", assistant.StopReason)
	}
	if entries[1].ParentID == nil || *entries[1].ParentID != entries[0].ID {
		t.Errorf("user parent = %v", entries[1].ParentID)
	}
}

func TestRunPersistsToolResults(t *testing.T) {
	session := newSessionForTest(t)
	p := fake.New(
		fake.Step{ToolCalls: []provider.ToolCall{
			{ID: "call_1", Name: "echo", Arguments: map[string]any{"value": "x"}},
		}},
		fake.Step{Text: "done"},
	)
	a, _, _ := newTestAgent(t, p, func(options *Options) {
		options.SessionFile = session
	})
	if _, err := a.Run(context.Background(), "go"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	entries := messageEntries(t, session)
	if len(entries) != 5 {
		t.Fatalf("message entries = %d", len(entries))
	}
	wantRoles := []string{pi.RoleSystem, pi.RoleUser, pi.RoleAssistant, pi.RoleToolResult, pi.RoleAssistant}
	for i, want := range wantRoles {
		if entries[i].Message.Role != want {
			t.Errorf("entry %d role = %q, want %q", i, entries[i].Message.Role, want)
		}
	}
	result := entries[3].Message
	if result.ToolCallID != "call_1" || result.ToolName != "echo" || result.IsError {
		t.Errorf("tool result = %+v", result)
	}
	if !strings.Contains(result.TextContent(), "echo:x") {
		t.Errorf("tool result text = %q", result.TextContent())
	}
}

func TestRunDoesNotPersistPartialStream(t *testing.T) {
	session := newSessionForTest(t)
	p := fake.New(fake.Step{
		Text:      "partial answer",
		StreamErr: &provider.Error{Kind: provider.ErrorInvalidRequest, Message: "boom"},
	})
	a, _, _ := newTestAgent(t, p, func(options *Options) {
		options.SessionFile = session
		options.Retry.Enabled = false
	})
	if _, err := a.Run(context.Background(), "go"); err == nil {
		t.Fatal("expected the stream error")
	}
	entries := messageEntries(t, session)
	if len(entries) != 2 {
		t.Fatalf("message entries = %d, want system+user only", len(entries))
	}
	if entries[1].Message.Role != pi.RoleUser {
		t.Errorf("entry 1 role = %q", entries[1].Message.Role)
	}
}

func TestRunResumeUsesInitialHistory(t *testing.T) {
	session := newSessionForTest(t)
	// Simulate the state left by an earlier run.
	if _, err := session.AppendMessage(pi.NewSystemMessage(map[string]string{"preamble": "sys"}, nil)); err != nil {
		t.Fatalf("system: %v", err)
	}
	if _, err := session.AppendMessage(pi.NewUserMessage("earlier question")); err != nil {
		t.Fatalf("user: %v", err)
	}
	messages, err := pi.BuildContext(session)
	if err != nil {
		t.Fatalf("BuildContext: %v", err)
	}
	p := fake.New(fake.Step{Text: "answer"})
	a, _, _ := newTestAgent(t, p, func(options *Options) {
		options.SessionFile = session
		options.InitialHistory = messages
	})
	if _, err := a.Run(context.Background(), "follow up"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	requests := p.Requests()
	if len(requests) != 1 {
		t.Fatalf("requests = %d", len(requests))
	}
	if len(requests[0].Messages) != 2 {
		t.Fatalf("request messages = %d", len(requests[0].Messages))
	}
	if requests[0].Messages[0].TextContent() != "earlier question" ||
		requests[0].Messages[1].TextContent() != "follow up" {
		t.Errorf("request messages = %+v", requests[0].Messages)
	}
	// The resumed session keeps a single system message.
	systems := 0
	for _, entry := range session.Entries() {
		if entry.Message != nil && entry.Message.Role == pi.RoleSystem {
			systems++
		}
	}
	if systems != 1 {
		t.Errorf("system messages = %d", systems)
	}
}

func TestAgentMetadataEntries(t *testing.T) {
	session := newSessionForTest(t)
	a, _, _ := newTestAgent(t, fake.New(fake.Step{Text: "x"}), func(options *Options) {
		options.SessionFile = session
	})
	if err := a.SetSessionName("my session"); err != nil {
		t.Fatalf("SetSessionName: %v", err)
	}
	if err := a.SetModel("anthropic", "claude-sonnet-5"); err != nil {
		t.Fatalf("SetModel: %v", err)
	}
	if err := a.SetThinkingLevel(provider.ThinkingHigh); err != nil {
		t.Fatalf("SetThinkingLevel: %v", err)
	}
	entries := session.Entries()
	if len(entries) != 3 {
		t.Fatalf("entries = %d", len(entries))
	}
	if entries[0].Type != pi.EntryTypeSessionInfo || entries[0].Name != "my session" {
		t.Errorf("session_info = %+v", entries[0])
	}
	if entries[1].Type != pi.EntryTypeModelChange || entries[1].Provider != "anthropic" || entries[1].ModelID != "claude-sonnet-5" {
		t.Errorf("model_change = %+v", entries[1])
	}
	if entries[2].Type != pi.EntryTypeThinkingLevelChange || entries[2].ThinkingLevel != "high" {
		t.Errorf("thinking_level_change = %+v", entries[2])
	}
}

func TestRunWritesJournal(t *testing.T) {
	journal, err := log.OpenJournal(filepath.Join(t.TempDir(), "sessions", "id", "journal.jsonl"))
	if err != nil {
		t.Fatalf("OpenJournal: %v", err)
	}
	p := fake.New(fake.Step{Text: "ok", Usage: &pi.Usage{Input: 10, Output: 5, TotalTokens: 15}})
	a, _, _ := newTestAgent(t, p, func(options *Options) {
		options.Journal = journal
		options.Cost = &pi.Cost{Input: 1, Output: 2}
	})
	if _, err := a.Run(context.Background(), "hi"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	file, err := os.Open(journal.Path())
	if err != nil {
		t.Fatalf("open journal: %v", err)
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	if !scanner.Scan() {
		t.Fatalf("journal is empty: %v", scanner.Err())
	}
	var entry map[string]any
	if err := json.Unmarshal(scanner.Bytes(), &entry); err != nil {
		t.Fatalf("journal line: %v", err)
	}
	if entry["kind"] != "model_call" || entry["provider"] != "fake" || entry["model"] != "fake-model" {
		t.Errorf("journal entry = %v", entry)
	}
	if entry["stop_reason"] != "stop" {
		t.Errorf("stop_reason = %v", entry["stop_reason"])
	}
	// 10 input tokens at $1/M + 5 output at $2/M = 0.00002
	cost, _ := entry["cost_usd"].(float64)
	if cost < 0.000019 || cost > 0.000021 {
		t.Errorf("cost_usd = %v", entry["cost_usd"])
	}
}
