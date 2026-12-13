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
	"github.com/cnjam/ezpi/internal/headless"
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
	if note := second[1].TextContent(); !strings.Contains(note, "context.json updated:") || !strings.Contains(note, "messages") {
		t.Errorf("edit report = %q", note)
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
