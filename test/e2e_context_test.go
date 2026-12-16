package test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/geekjam/ezpi/internal/agent"
	ctxstore "github.com/geekjam/ezpi/internal/context"
	"github.com/geekjam/ezpi/internal/headless"
	"github.com/geekjam/ezpi/internal/pi"
	"github.com/geekjam/ezpi/internal/provider"
	"github.com/geekjam/ezpi/internal/provider/fake"
	"github.com/geekjam/ezpi/internal/tool"
	"github.com/geekjam/ezpi/internal/tool/bash"
)

// TestE2EMemoryOffload drives a full agent run that crosses the curation
// threshold, then asserts the offloaded turns became a memory page, that
// context.json only keeps the pointer, and that --json reported the curation.
func TestE2EMemoryOffload(t *testing.T) {
	shell := resolveTestShell(t)
	dir := t.TempDir()
	contextPath := filepath.Join(dir, "context.json")
	memoryDir := filepath.Join(dir, "memory")
	history := []pi.Message{}
	for i := 0; i < 4; i++ {
		history = append(history,
			pi.NewUserMessage(fmt.Sprintf("early-%d %s", i, strings.Repeat("a", 400))),
			pi.NewAssistantMessage(pi.NewTextBlock(fmt.Sprintf("early-%d %s", i, strings.Repeat("b", 400)))),
		)
	}
	bashTool, err := bash.New(bash.Config{
		ShellPath:      shell,
		Dir:            dir,
		DefaultTimeout: 30 * time.Second,
		MaxOutputChars: 65536,
		OutputsDir:     filepath.Join(dir, "outputs"),
	})
	if err != nil {
		t.Fatalf("bash.New: %v", err)
	}
	// First step: the curation call (no tools). Second: the real turn.
	p := fake.New(
		fake.Step{
			Text:  "<!-- topic: Early Work -->\n<!-- gist: the first half of the session -->\n## Body\n\nverbatim early detail\n<!-- end -->",
			Usage: &pi.Usage{Input: 2000, Output: 100, TotalTokens: 2100},
		},
		fake.Step{ToolCalls: []provider.ToolCall{{ID: "call_1", Name: "bash", Arguments: map[string]any{"command": "echo alive"}}}},
		fake.Step{Text: "done"},
	)
	ag, err := agent.New(agent.Options{
		Provider: p,
		Tools:    tool.NewRegistry(bashTool),
		Model:    provider.Model{ID: "fake-model", API: "fake", MaxTokens: 4096},
		Session: agent.SessionInfo{
			Schema: 1, ID: "e2e-memory", Path: filepath.Join(dir, "session.jsonl"), Version: 3,
		},
		InitialHistory:    history,
		ContextPath:       contextPath,
		ContextBackupPath: filepath.Join(dir, "context.bak.json"),
		ArchiveDir:        filepath.Join(dir, "outputs"),
		MemoryDir:         memoryDir,
		ContextWindow:     100_000,
		Retry:             agent.RetryPolicy{Enabled: false},
		// Threshold 800: the seeded turns (832 tokens) cross it, while the
		// post-curation context (~567 tokens) plus the bash declaration
		// (~100 tokens, counted when there is no usage anchor) stays below.
		Compaction: ctxstore.CompactionConfig{
			Enabled: true, ContextWindow: 900, ReserveTokens: 100, KeepRecentTokens: 450,
		},
	})
	if err != nil {
		t.Fatalf("agent.New: %v", err)
	}
	var out bytes.Buffer
	if err := headless.JSON(context.Background(), ag, "continue the work", &out); err != nil {
		t.Fatalf("JSON: %v", err)
	}

	var curated map[string]any
	for _, line := range nonEmptyLines(out.String()) {
		var event map[string]any
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("event %q: %v", line, err)
		}
		if event["type"] == "memory_curated" {
			curated = event
		}
		if event["type"] == "context_edit" {
			t.Errorf("--json still reports context_edit: %s", line)
		}
	}
	if curated == nil {
		t.Fatalf("no memory_curated event:\n%s", out.String())
	}
	if page, _ := curated["page"].(string); !strings.HasSuffix(page, "early-work.md") {
		t.Errorf("memory_curated = %#v", curated)
	}
	before, _ := curated["tokens_before"].(float64)
	after, _ := curated["tokens_after"].(float64)
	if before <= after {
		t.Errorf("curation did not shrink the context: %#v", curated)
	}

	// The offloaded detail lives in the page, not in the context.
	page, err := os.ReadFile(filepath.Join(memoryDir, "early-work.md"))
	if err != nil {
		t.Fatalf("memory page: %v", err)
	}
	if !strings.Contains(string(page), "verbatim early detail") {
		t.Errorf("page = %s", page)
	}
	index, err := os.ReadFile(filepath.Join(memoryDir, ctxstore.IndexName))
	if err != nil {
		t.Fatalf("memory index: %v", err)
	}
	if !strings.Contains(string(index), "[early-work](early-work.md)") {
		t.Errorf("index = %s", index)
	}

	// context.json keeps the pointer and the recent tail only.
	data, err := os.ReadFile(contextPath)
	if err != nil {
		t.Fatalf("read context: %v", err)
	}
	text := string(data)
	if !strings.Contains(text, "[memory]") || !strings.Contains(text, "early-work.md") {
		t.Errorf("context.json has no pointer: %s", text)
	}
	for _, gone := range []string{"early-0 ", "early-0 a"} {
		if strings.Contains(text, gone) {
			t.Errorf("context.json still holds offloaded turn %q:\n%s", gone, text)
		}
	}
	if !strings.Contains(text, "the first half of the session") {
		t.Errorf("pointer gist was not parsed:\n%s", text)
	}
	// The request the model actually saw carries the pointer too.
	requests := p.Requests()
	if len(requests) < 2 {
		t.Fatalf("requests = %d", len(requests))
	}
	found := false
	for _, message := range requests[len(requests)-1].Messages {
		if strings.Contains(message.TextContent(), "[memory]") {
			found = true
		}
	}
	if !found {
		t.Errorf("the model never saw the pointer: %+v", requests[len(requests)-1].Messages)
	}
	if _, err := os.Stat(filepath.Join(dir, "outputs")); err != nil {
		t.Errorf("outputs dir missing: %v", err)
	}
}

// TestE2EDuplicateToolCallIDResume drives a full run against a context.json
// that holds the same tool call id twice (a proxy derived id from the call's
// content hash, task 031). The run must proceed, the model must see unique
// ids, and the stored context must keep the ids the provider handed out.
func TestE2EDuplicateToolCallIDResume(t *testing.T) {
	shell := resolveTestShell(t)
	dir := t.TempDir()
	contextPath := filepath.Join(dir, "context.json")
	bashTool, err := bash.New(bash.Config{
		ShellPath:      shell,
		Dir:            dir,
		DefaultTimeout: 30 * time.Second,
		MaxOutputChars: 65536,
		OutputsDir:     filepath.Join(dir, "outputs"),
	})
	if err != nil {
		t.Fatalf("bash.New: %v", err)
	}
	call := func() pi.Message {
		message := pi.NewAssistantMessage(pi.NewToolCallBlock("call_0_aad84d7bf4c53dbb", "bash",
			map[string]any{"command": "echo before"}))
		message.StopReason = pi.StopReasonToolUse
		return message
	}
	result := func() pi.Message {
		return pi.NewToolResultMessage("call_0_aad84d7bf4c53dbb", "bash", "before", false)
	}
	stored := ctxstore.New()
	stored.Messages = []pi.Message{
		pi.NewUserMessage("first"), call(), result(),
		pi.NewUserMessage("again"), call(), result(),
	}
	if err := stored.Save(contextPath); err != nil {
		t.Fatalf("Save: %v", err)
	}
	p := fake.New(
		fake.Step{ToolCalls: []provider.ToolCall{{ID: "call_0_aad84d7bf4c53dbb", Name: "bash",
			Arguments: map[string]any{"command": "echo alive"}}}},
		fake.Step{Text: "done"},
	)
	ag, err := agent.New(agent.Options{
		Provider: p,
		Tools:    tool.NewRegistry(bashTool),
		Model:    provider.Model{ID: "fake-model", API: "fake", MaxTokens: 4096},
		Session: agent.SessionInfo{
			Schema: 1, ID: "e2e-dup-id", Path: filepath.Join(dir, "session.jsonl"), Version: 3,
		},
		ContextPath:       contextPath,
		ContextBackupPath: filepath.Join(dir, "context.bak.json"),
		ArchiveDir:        filepath.Join(dir, "outputs"),
		MemoryDir:         filepath.Join(dir, "memory"),
		Retry:             agent.RetryPolicy{Enabled: false},
	})
	if err != nil {
		t.Fatalf("agent.New: %v", err)
	}
	if _, err := ag.Run(context.Background(), "continue"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	requests := p.Requests()
	if len(requests) != 2 {
		t.Fatalf("requests = %d, want 2", len(requests))
	}
	ids := map[string]int{}
	for _, message := range requests[1].Messages {
		switch message.Role {
		case pi.RoleAssistant:
			for _, block := range message.ToolCalls() {
				ids[block.ID]++
			}
		case pi.RoleToolResult:
			ids[message.ToolCallID]--
		}
	}
	// The two seeded pairs plus the new call: the third occurrence is _3.
	for _, id := range []string{"call_0_aad84d7bf4c53dbb", "call_0_aad84d7bf4c53dbb_2", "call_0_aad84d7bf4c53dbb_3"} {
		if ids[id] != 0 {
			t.Errorf("request tool call id %q = %d, want a balanced pair", id, ids[id])
		}
	}
	if len(ids) != 3 {
		t.Errorf("request tool call ids = %v, want 3 balanced pairs", ids)
	}
	reloaded, err := ctxstore.Load(contextPath)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(reloaded.Messages) != 10 {
		t.Errorf("context messages = %d, want 10", len(reloaded.Messages))
	}
}

// TestE2ECrossModelThinkingNotReplayed drives a full run against a
// context.json that holds thinking blocks from another model (task 032): the
// foreign thinking block must not reach the request, the seeded tool call pair
// must still be replayed, the new tool call must still run, and the stored
// context must keep the foreign thinking block.
func TestE2ECrossModelThinkingNotReplayed(t *testing.T) {
	shell := resolveTestShell(t)
	dir := t.TempDir()
	contextPath := filepath.Join(dir, "context.json")
	bashTool, err := bash.New(bash.Config{
		ShellPath:      shell,
		Dir:            dir,
		DefaultTimeout: 30 * time.Second,
		MaxOutputChars: 65536,
		OutputsDir:     filepath.Join(dir, "outputs"),
	})
	if err != nil {
		t.Fatalf("bash.New: %v", err)
	}
	foreignThinking := pi.NewThinkingBlock("foreign reasoning", "sig-foreign")
	foreignThinking.EncryptedContent = "enc-foreign"
	call := pi.NewAssistantMessage(
		foreignThinking,
		pi.NewToolCallBlock("call_1", "bash", map[string]any{"command": "echo before"}),
	)
	call.Provider, call.API, call.Model = "other", "other-api", "other-model"
	call.StopReason = pi.StopReasonToolUse
	stored := ctxstore.New()
	stored.Messages = []pi.Message{
		pi.NewUserMessage("first"),
		call,
		pi.NewToolResultMessage("call_1", "bash", "before", false),
	}
	if err := stored.Save(contextPath); err != nil {
		t.Fatalf("Save: %v", err)
	}
	p := fake.New(
		fake.Step{ToolCalls: []provider.ToolCall{{ID: "call_2", Name: "bash",
			Arguments: map[string]any{"command": "echo alive"}}}},
		fake.Step{Text: "done"},
	)
	ag, err := agent.New(agent.Options{
		Provider: p,
		Tools:    tool.NewRegistry(bashTool),
		Model:    provider.Model{ID: "fake-model", API: "fake", MaxTokens: 4096},
		Session: agent.SessionInfo{
			Schema: 1, ID: "e2e-cross-model", Path: filepath.Join(dir, "session.jsonl"), Version: 3,
		},
		ContextPath:       contextPath,
		ContextBackupPath: filepath.Join(dir, "context.bak.json"),
		ArchiveDir:        filepath.Join(dir, "outputs"),
		MemoryDir:         filepath.Join(dir, "memory"),
		Retry:             agent.RetryPolicy{Enabled: false},
	})
	if err != nil {
		t.Fatalf("agent.New: %v", err)
	}
	if _, err := ag.Run(context.Background(), "continue"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	requests := p.Requests()
	if len(requests) != 2 {
		t.Fatalf("requests = %d, want 2", len(requests))
	}
	// The first request replays the seeded pair without the foreign thinking.
	pairs := map[string]int{}
	for _, message := range requests[0].Messages {
		switch message.Role {
		case pi.RoleAssistant:
			for _, block := range message.Content {
				if block.Type == pi.BlockThinking {
					t.Errorf("foreign thinking reached the request: %q", block.Thinking)
				}
				if block.Type == pi.BlockToolCall {
					pairs[block.ID]++
				}
			}
		case pi.RoleToolResult:
			pairs[message.ToolCallID]--
		}
	}
	if len(pairs) != 1 || pairs["call_1"] != 0 {
		t.Errorf("seeded tool call pairing = %v, want call_1 balanced", pairs)
	}
	// The new tool call ran: its result is in the second request.
	alive := false
	for _, message := range requests[1].Messages {
		if message.Role == pi.RoleToolResult && message.ToolCallID == "call_2" &&
			strings.Contains(message.TextContent(), "alive") {
			alive = true
		}
	}
	if !alive {
		t.Errorf("new tool call did not run: %+v", requests[1].Messages)
	}
	// The stored context keeps the foreign thinking block: nothing is rewritten.
	reloaded, err := ctxstore.Load(contextPath)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	kept := 0
	for _, message := range reloaded.Messages {
		for _, block := range message.Content {
			if block.Type == pi.BlockThinking && block.ThinkingSignature == "sig-foreign" &&
				block.EncryptedContent == "enc-foreign" {
				kept++
			}
		}
	}
	if kept != 1 {
		t.Errorf("stored foreign thinking blocks = %d, want 1", kept)
	}
}
