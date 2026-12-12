package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ctxstore "github.com/cnjam/ezpi/internal/context"
	"github.com/cnjam/ezpi/internal/log"
	"github.com/cnjam/ezpi/internal/meter"
	"github.com/cnjam/ezpi/internal/pi"
	"github.com/cnjam/ezpi/internal/provider"
	"github.com/cnjam/ezpi/internal/provider/fake"
	"github.com/cnjam/ezpi/internal/tool"
)

// TestContextTokensReusesRealUsage proves the calibrated path: while the
// measured prefix still matches, the context size is the real provider count
// plus an estimate of the appended tail; rewriting the prefix invalidates it.
func TestContextTokensReusesRealUsage(t *testing.T) {
	ag := &Agent{options: Options{Tools: tool.NewRegistry()}}
	messages := []pi.Message{pi.NewUserMessage("abcdefgh")}
	request := ag.nextRequest(messages)
	ag.rememberContextUsage(messages, request, pi.Usage{Input: 900, CacheRead: 100})
	ag.history = messages
	if got, want := ag.contextTokens(), 1000; got != want {
		t.Fatalf("contextTokens with matching prefix = %d, want the real 1000", got)
	}
	ag.history = append(messages, pi.NewUserMessage(strings.Repeat("a", 400)))
	tail := meter.CountMessages(ag.history[1:])
	if got, want := ag.contextTokens(), 1000+tail; got != want {
		t.Errorf("contextTokens with tail = %d, want %d", got, want)
	}
	// A changed prefix (model rewrite, compaction) drops the measurement.
	ag.history = []pi.Message{pi.NewUserMessage("replaced"), ag.history[1]}
	if got, want := ag.contextTokens(), meter.CountMessages(ag.history); got != want {
		t.Errorf("contextTokens after prefix rewrite = %d, want %d", got, want)
	}
	// A different model/tool shape also invalidates it.
	ag.history = messages
	ag.options.Model.ID = "other-model"
	if got, want := ag.contextTokens(), meter.CountMessages(messages); got != want {
		t.Errorf("contextTokens after model change = %d, want %d", got, want)
	}
}

// TestContextEditsAreJournaledAndAcknowledged checks the audit trail and the
// receipt the model gets after a rewrite it made.
func TestContextEditsAreJournaledAndAcknowledged(t *testing.T) {
	dir := t.TempDir()
	contextPath := filepath.Join(dir, "context.json")
	journalPath := filepath.Join(dir, "journal.jsonl")
	journal, err := log.OpenJournal(journalPath)
	if err != nil {
		t.Fatalf("OpenJournal: %v", err)
	}
	bashTool := bashToolForTest(t, dir, contextPath)
	command := `printf '%s' '{"version":1,"messages":[{"role":"user","content":"short","timestamp":1}]}' > "$PI_CONTEXT_FILE"`
	p := fake.New(
		fake.Step{ToolCalls: []provider.ToolCall{{ID: "call_1", Name: "bash", Arguments: map[string]any{"command": command}}}},
		fake.Step{Text: "done"},
	)
	session, err := pi.CreateSession(filepath.Join(dir, "session.jsonl"), pi.NewSessionHeader("s1", dir, time.UnixMilli(1)))
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	defer session.Close()
	ag, _ := contextAgent(t, p, dir, contextPath, func(options *Options) {
		options.Tools = tool.NewRegistry(bashTool)
		options.Journal = journal
		options.SessionFile = session
	})
	if _, err := ag.Run(context.Background(), "a much longer original question that should be replaced"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	data, err := os.ReadFile(journalPath)
	if err != nil {
		t.Fatalf("read journal: %v", err)
	}
	var edit map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("journal line %q: %v", line, err)
		}
		if entry["kind"] == "context_edit" {
			edit = entry
		}
	}
	if edit == nil {
		t.Fatalf("no context_edit journal entry:\n%s", data)
	}
	if edit["when"] != "after_tool" {
		t.Errorf("when = %v", edit["when"])
	}
	if before, _ := edit["messages_before"].(float64); before != 2 {
		t.Errorf("messages_before = %v, want 2", edit["messages_before"])
	}
	if after, _ := edit["messages_after"].(float64); after != 1 {
		t.Errorf("messages_after = %v, want 1", edit["messages_after"])
	}
	var note string
	for _, message := range ag.History() {
		if text := message.TextContent(); strings.HasPrefix(text, "[ezpi] loaded your edited context.json") {
			note = text
		}
	}
	if !strings.HasPrefix(note, "[ezpi] loaded your edited context.json (2 -> 1 messages") {
		t.Errorf("adoption note = %q", note)
	}
	// The receipt is recorded in the session as a hidden custom message.
	var receipts int
	for _, entry := range session.Entries() {
		if entry.Type == pi.EntryTypeCustomMessage && entry.CustomType == "ezpi.context_error" {
			receipts++
		}
	}
	if receipts == 0 {
		t.Errorf("no adoption note in the session")
	}
}

// TestRunCompactsFromRealUsageNotEstimate isolates the Plan A trigger fix: the
// local estimator stays far below the threshold, but the provider reports a
// request that exceeds it, so compaction must run before the next request.
func TestRunCompactsFromRealUsageNotEstimate(t *testing.T) {
	dir := t.TempDir()
	contextPath := filepath.Join(dir, "context.json")
	bashTool := bashToolForTest(t, dir, contextPath)
	history := []pi.Message{
		pi.NewUserMessage(strings.Repeat("a", 400)),
		pi.NewAssistantMessage(pi.NewTextBlock(strings.Repeat("b", 400))),
	}
	p := fake.New(
		fake.Step{
			ToolCalls: []provider.ToolCall{{ID: "call_1", Name: "bash", Arguments: map[string]any{"command": "true"}}},
			Usage:     &pi.Usage{Input: 9_000, Output: 100},
		},
		fake.Step{Text: "## Goal\n\nsummarize the earlier work so the next assistant can continue", Usage: &pi.Usage{Input: 500, Output: 100}},
		fake.Step{Text: "done"},
	)
	ag, events := contextAgent(t, p, dir, contextPath, func(options *Options) {
		options.Tools = tool.NewRegistry(bashTool)
		options.InitialHistory = history
		options.Compaction = ctxstore.CompactionConfig{Enabled: true, ReserveTokens: 50, KeepRecentTokens: 100, ContextWindow: 400}
		options.ArchiveDir = filepath.Join(dir, "outputs")
	})
	if _, err := ag.Run(context.Background(), "continue"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	var compacted bool
	for _, event := range *events {
		if event.Type == EventCompaction {
			compacted = true
		}
	}
	if !compacted {
		t.Fatalf("the real 9k-token request did not trigger compaction")
	}
	if first := ag.History()[0].TextContent(); !strings.Contains(first, "Summary of earlier conversation") {
		t.Errorf("first message = %q", first)
	}
}
