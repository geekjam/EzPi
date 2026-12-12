package test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cnjam/ezpi/internal/agent"
	ctxstore "github.com/cnjam/ezpi/internal/context"
	"github.com/cnjam/ezpi/internal/headless"
	"github.com/cnjam/ezpi/internal/pi"
	"github.com/cnjam/ezpi/internal/provider"
	"github.com/cnjam/ezpi/internal/provider/fake"
	"github.com/cnjam/ezpi/internal/tool"
	"github.com/cnjam/ezpi/internal/tool/bash"
)

// TestE2EContextEditing drives a full agent run in which the model uses bash
// to shrink context.json, then asserts the next request really is smaller and
// that --json reported the edit.
func TestE2EContextEditing(t *testing.T) {
	shell := resolveTestShell(t)
	dir := t.TempDir()
	contextPath := filepath.Join(dir, "context.json")
	bashTool, err := bash.New(bash.Config{
		ShellPath:      shell,
		Dir:            dir,
		DefaultTimeout: 30 * time.Second,
		MaxOutputChars: 65536,
		OutputsDir:     filepath.Join(dir, "outputs"),
		Inject:         map[string]string{"PI_CONTEXT_FILE": contextPath},
	})
	if err != nil {
		t.Fatalf("bash.New: %v", err)
	}
	command := `printf '%s' '{"version":1,"messages":[{"role":"user","content":"short","timestamp":1}]}' > "$PI_CONTEXT_FILE"`
	p := fake.New(
		fake.Step{ToolCalls: []provider.ToolCall{{ID: "call_1", Name: "bash", Arguments: map[string]any{"command": command}}}},
		fake.Step{Text: "done"},
	)
	ag, err := agent.New(agent.Options{
		Provider: p,
		Tools:    tool.NewRegistry(bashTool),
		Model:    provider.Model{ID: "fake-model", API: "fake", MaxTokens: 4096},
		Session: agent.SessionInfo{
			Schema: 1, ID: "e2e-context", Path: filepath.Join(dir, "session.jsonl"), Version: 3,
		},
		ContextPath:       contextPath,
		ContextBackupPath: filepath.Join(dir, "context.bak.json"),
		ArchiveDir:        filepath.Join(dir, "outputs"),
		ContextWindow:     100_000,
		MeterEnabled:      false,
		Retry:             agent.RetryPolicy{Enabled: false},
	})
	if err != nil {
		t.Fatalf("agent.New: %v", err)
	}
	var out bytes.Buffer
	if err := headless.JSON(context.Background(), ag, "a long original prompt", &out); err != nil {
		t.Fatalf("JSON: %v", err)
	}

	var edit map[string]any
	for _, line := range nonEmptyLines(out.String()) {
		var event map[string]any
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("event %q: %v", line, err)
		}
		if event["type"] == "context_edit" {
			edit = event
		}
	}
	if edit == nil {
		t.Fatalf("no context_edit event:\n%s", out.String())
	}
	before, _ := edit["before_tokens"].(float64)
	after, _ := edit["after_tokens"].(float64)
	if before <= after || edit["when"] != "after_tool" {
		t.Errorf("context_edit = %#v", edit)
	}
	if edit["failed"] == true {
		t.Errorf("edit was reported as failed: %#v", edit)
	}

	// The second request uses the model's shortened context.
	requests := p.Requests()
	if len(requests) != 2 {
		t.Fatalf("requests = %d", len(requests))
	}
	second := requests[1].Messages
	if len(second) != 2 || second[0].TextContent() != "short" {
		t.Fatalf("second request = %+v", second)
	}
	if note := second[1].TextContent(); !strings.HasPrefix(note, "[ezpi] loaded your edited context.json") {
		t.Fatalf("adoption note = %q", note)
	}
	if len(requests[0].Messages[0].TextContent()) <= len(second[0].TextContent()) {
		t.Errorf("request content did not shrink: %q -> %q",
			requests[0].Messages[0].TextContent(), second[0].TextContent())
	}

	// context.json on disk holds the model's version, with a backup of the
	// previous one.
	data, err := os.ReadFile(contextPath)
	if err != nil {
		t.Fatalf("read context: %v", err)
	}
	if !strings.Contains(string(data), `"short"`) || strings.Contains(string(data), "original") {
		t.Errorf("context.json = %s", data)
	}
	backup, err := os.ReadFile(filepath.Join(dir, "context.bak.json"))
	if err != nil {
		t.Fatalf("read backup: %v", err)
	}
	if !strings.Contains(string(backup), "original") {
		t.Errorf("backup = %s", backup)
	}
}

// TestE2ECompactionRetriesEmptySummary drives a run in which the first summary
// request comes back empty and the second one is usable: the run must compact
// once, report no compaction_failed, and keep the summary + recent tail.
func TestE2ECompactionRetriesEmptySummary(t *testing.T) {
	dir := t.TempDir()
	contextPath := filepath.Join(dir, "context.json")
	history := testBigHistory(8, 4000)
	p := fake.New(
		fake.Step{Text: "", Usage: &pi.Usage{Input: 900, Output: 0}},
		fake.Step{Text: "## Goal\n\nfinish the compaction hardening work", Usage: &pi.Usage{Input: 900, Output: 120}},
		fake.Step{Text: "done"},
	)
	sessionPath := filepath.Join(dir, "session.jsonl")
	sessionFile, err := pi.CreateSession(sessionPath, pi.NewSessionHeader("e2e-compaction", dir, time.UnixMilli(1_700_000_000_000)))
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	defer sessionFile.Close()
	ag, err := agent.New(agent.Options{
		Provider:          p,
		Tools:             tool.NewRegistry(),
		Model:             provider.Model{ID: "fake-model", API: "fake", MaxTokens: 4096},
		Session:           agent.SessionInfo{Schema: 1, ID: "e2e-compaction", Path: sessionPath, Version: 3},
		SessionFile:       sessionFile,
		ContextPath:       contextPath,
		ContextBackupPath: filepath.Join(dir, "context.bak.json"),
		ContextWindow:     20000,
		ArchiveDir:        filepath.Join(dir, "outputs"),
		InitialHistory:    history,
		Retry:             agent.RetryPolicy{Enabled: false},
		Compaction: ctxstore.CompactionConfig{
			Enabled: true, ReserveTokens: 15000, KeepRecentTokens: 100, ContextWindow: 20000,
		},
	})
	if err != nil {
		t.Fatalf("agent.New: %v", err)
	}
	defer ag.Close()

	var out bytes.Buffer
	if err := headless.JSON(context.Background(), ag, "continue", &out); err != nil {
		t.Fatalf("JSON: %v", err)
	}
	types := map[string]int{}
	var failure string
	for _, line := range nonEmptyLines(out.String()) {
		var event map[string]any
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("event line %q: %v", line, err)
		}
		kind, _ := event["type"].(string)
		types[kind]++
		if kind == "compaction_failed" {
			failure, _ = event["error"].(string)
		}
	}
	if types["compaction"] != 1 {
		t.Errorf("compaction events = %d, want 1 after the retry", types["compaction"])
	}
	if types["compaction_failed"] != 0 {
		t.Errorf("compaction_failed events = %d, want 0 (failure: %s)", types["compaction_failed"], failure)
	}
	if p.Calls() != 3 {
		t.Errorf("model calls = %d, want summary, retry, turn", p.Calls())
	}
	data, err := os.ReadFile(contextPath)
	if err != nil {
		t.Fatalf("read context: %v", err)
	}
	if !strings.Contains(string(data), "finish the compaction hardening work") {
		t.Errorf("context.json lost the summary: %s", data)
	}
}

// TestE2ECompactionGivesUpWhenSummaryStaysEmpty checks the failure path: two
// empty summaries leave context.json untouched and still let the turn run.
func TestE2ECompactionGivesUpWhenSummaryStaysEmpty(t *testing.T) {
	dir := t.TempDir()
	contextPath := filepath.Join(dir, "context.json")
	history := testBigHistory(8, 4000)
	p := fake.New(
		fake.Step{Text: ""},
		fake.Step{Text: "  "},
		fake.Step{Text: "done"},
	)
	sessionPath := filepath.Join(dir, "session.jsonl")
	sessionFile, err := pi.CreateSession(sessionPath, pi.NewSessionHeader("e2e-compaction-empty", dir, time.UnixMilli(1_700_000_000_000)))
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	defer sessionFile.Close()
	ag, err := agent.New(agent.Options{
		Provider:          p,
		Tools:             tool.NewRegistry(),
		Model:             provider.Model{ID: "fake-model", API: "fake", MaxTokens: 4096},
		Session:           agent.SessionInfo{Schema: 1, ID: "e2e-compaction-empty", Path: sessionPath, Version: 3},
		SessionFile:       sessionFile,
		ContextPath:       contextPath,
		ContextBackupPath: filepath.Join(dir, "context.bak.json"),
		ContextWindow:     20000,
		ArchiveDir:        filepath.Join(dir, "outputs"),
		InitialHistory:    history,
		Retry:             agent.RetryPolicy{Enabled: false},
		Compaction: ctxstore.CompactionConfig{
			Enabled: true, ReserveTokens: 15000, KeepRecentTokens: 100, ContextWindow: 20000,
		},
	})
	if err != nil {
		t.Fatalf("agent.New: %v", err)
	}
	defer ag.Close()

	var out bytes.Buffer
	if err := headless.JSON(context.Background(), ag, "continue", &out); err != nil {
		t.Fatalf("JSON: %v", err)
	}
	types := map[string]int{}
	var failure string
	for _, line := range nonEmptyLines(out.String()) {
		var event map[string]any
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("event line %q: %v", line, err)
		}
		kind, _ := event["type"].(string)
		types[kind]++
		if kind == "compaction_failed" {
			failure, _ = event["error"].(string)
		}
	}
	if types["compaction_failed"] != 1 || types["compaction"] != 0 {
		t.Errorf("events = %v (failure %q)", types, failure)
	}
	if !strings.Contains(failure, "empty") {
		t.Errorf("failure = %q", failure)
	}
	data, err := os.ReadFile(contextPath)
	if err != nil {
		t.Fatalf("read context: %v", err)
	}
	if strings.Contains(string(data), "[Summary of earlier conversation]") {
		t.Errorf("context.json was replaced by a rejected summary: %s", data)
	}
	if !strings.Contains(string(data), strings.Repeat("a", 100)) {
		t.Errorf("original history was lost: %s", data)
	}
}

func testBigHistory(n, chars int) []pi.Message {
	history := make([]pi.Message, 0, 2*n)
	for i := 0; i < n; i++ {
		history = append(history,
			pi.NewUserMessage(strings.Repeat("a", chars)),
			pi.NewAssistantMessage(pi.NewTextBlock(strings.Repeat("b", chars))),
		)
	}
	return history
}
