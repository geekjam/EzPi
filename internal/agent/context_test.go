package agent

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	ctxstore "github.com/cnjam/ezpi/internal/context"
	"github.com/cnjam/ezpi/internal/meter"

	"github.com/cnjam/ezpi/internal/log"
	"github.com/cnjam/ezpi/internal/pi"
	"github.com/cnjam/ezpi/internal/provider"
	"github.com/cnjam/ezpi/internal/provider/fake"
	"github.com/cnjam/ezpi/internal/tool"
	"github.com/cnjam/ezpi/internal/tool/bash"
)

func bashToolForTest(t *testing.T, dir, contextPath string) *bash.Bash {
	t.Helper()
	shell, err := bash.ResolveShell("", runtime.GOOS, os.Getenv, exec.LookPath)
	if err != nil {
		t.Skipf("bash is not available: %v", err)
	}
	tool, err := bash.New(bash.Config{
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
	return tool
}

func contextAgent(t *testing.T, p *fake.Provider, dir, contextPath string, mutate func(*Options)) (*Agent, *[]Event) {
	t.Helper()
	events := &[]Event{}
	options := Options{
		Provider:          p,
		Model:             provider.Model{ID: "fake-model", API: "fake", MaxTokens: 4096},
		Session:           SessionInfo{Schema: 1, ID: "s1", Path: filepath.Join(dir, "session.jsonl"), Version: 3},
		ContextPath:       contextPath,
		ContextBackupPath: filepath.Join(dir, "context.bak.json"),
		ArchiveDir:        filepath.Join(dir, "outputs"),
		MeterEnabled:      false,
		Retry:             RetryPolicy{Enabled: false},
		Now:               func() time.Time { return time.UnixMilli(1_700_000_000_000) },
		OnEvent:           func(event Event) { *events = append(*events, event) },
	}
	if mutate != nil {
		mutate(&options)
	}
	agent, err := New(options)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return agent, events
}

func TestRunModelRewritesContext(t *testing.T) {
	dir := t.TempDir()
	contextPath := filepath.Join(dir, "context.json")
	bashTool := bashToolForTest(t, dir, contextPath)
	command := `printf '%s' '{"version":1,"messages":[{"role":"user","content":"short","timestamp":1}]}' > "$PI_CONTEXT_FILE"`
	p := fake.New(
		fake.Step{ToolCalls: []provider.ToolCall{{ID: "call_1", Name: "bash", Arguments: map[string]any{"command": command}}}},
		fake.Step{Text: "done"},
	)
	ag, events := contextAgent(t, p, dir, contextPath, func(options *Options) {
		options.Tools = tool.NewRegistry(bashTool)
	})
	if _, err := ag.Run(context.Background(), "a much longer original question that should be replaced"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	requests := p.Requests()
	if len(requests) != 2 {
		t.Fatalf("requests = %d", len(requests))
	}
	if len(requests[0].Messages) != 1 || !strings.Contains(requests[0].Messages[0].TextContent(), "much longer") {
		t.Fatalf("first request = %+v", requests[0].Messages)
	}
	if len(requests[1].Messages) != 1 || requests[1].Messages[0].TextContent() != "short" {
		t.Fatalf("second request = %+v", requests[1].Messages)
	}
	var edit *ContextEditEvent
	for _, event := range *events {
		if event.Type == EventContextEdit {
			edit = event.ContextEdit
		}
	}
	if edit == nil {
		t.Fatalf("no context_edit event")
	}
	if edit.Failed || edit.BeforeTokens <= edit.AfterTokens {
		t.Errorf("edit = %+v", edit)
	}
	// The previous valid version was backed up.
	backup, err := os.ReadFile(filepath.Join(dir, "context.bak.json"))
	if err != nil {
		t.Fatalf("backup: %v", err)
	}
	if !strings.Contains(string(backup), "much longer") {
		t.Errorf("backup does not contain the previous context: %s", backup)
	}
}

func TestRunRejectsBrokenContextEdit(t *testing.T) {
	dir := t.TempDir()
	contextPath := filepath.Join(dir, "context.json")
	bashTool := bashToolForTest(t, dir, contextPath)
	command := `printf '%s' '{not json' > "$PI_CONTEXT_FILE"`
	p := fake.New(
		fake.Step{ToolCalls: []provider.ToolCall{{ID: "call_1", Name: "bash", Arguments: map[string]any{"command": command}}}},
		fake.Step{Text: "done"},
	)
	session, err := pi.CreateSession(filepath.Join(dir, "session.jsonl"), pi.NewSessionHeader("s1", dir, time.UnixMilli(1)))
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	defer session.Close()
	ag, events := contextAgent(t, p, dir, contextPath, func(options *Options) {
		options.Tools = tool.NewRegistry(bashTool)
		options.SessionFile = session
	})
	if _, err := ag.Run(context.Background(), "original"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	requests := p.Requests()
	if len(requests) != 2 {
		t.Fatalf("requests = %d", len(requests))
	}
	second := requests[1].Messages
	if second[0].TextContent() != "original" {
		t.Fatalf("second request = %+v", second)
	}
	note := ""
	for _, message := range second {
		if strings.Contains(message.TextContent(), "using the last valid version") {
			note = message.TextContent()
		}
	}
	if note == "" {
		t.Errorf("second request has no failure note: %+v", second)
	}
	failed := false
	for _, event := range *events {
		if event.Type == EventContextEdit && event.ContextEdit != nil && event.ContextEdit.Failed {
			failed = true
		}
	}
	if !failed {
		t.Errorf("no failed context_edit event: %+v", *events)
	}
	// The framework mirrors the note into the session as a hidden message.
	recorded := false
	for _, entry := range session.Entries() {
		if entry.Type == pi.EntryTypeCustomMessage && entry.CustomType == "ezpi.context_error" {
			recorded = true
			if entry.Display == nil || *entry.Display {
				t.Errorf("context_error entry is not hidden: %+v", entry)
			}
		}
	}
	if !recorded {
		t.Errorf("no ezpi.context_error session entry: %+v", session.Entries())
	}
}

func TestRunAppendsMeterLine(t *testing.T) {
	dir := t.TempDir()
	contextPath := filepath.Join(dir, "context.json")
	p := fake.New(fake.Step{
		Text:  "hello",
		Usage: &pi.Usage{Input: 1200, Output: 34, CacheRead: 100, TotalTokens: 1334},
	})
	sessionPath := filepath.Join(dir, "session.jsonl")
	session, err := pi.CreateSession(sessionPath, pi.NewSessionHeader("s1", dir, time.UnixMilli(1)))
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	defer session.Close()
	ag, _ := contextAgent(t, p, dir, contextPath, func(options *Options) {
		options.SessionFile = session
		options.MeterEnabled = true
		options.MeterPricing = pricingForTest()
	})
	if _, err := ag.Run(context.Background(), "hi"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	messages := ag.History()
	if len(messages) != 3 {
		t.Fatalf("messages = %d", len(messages))
	}
	line := messages[2].TextContent()
	want := "[turn 1 · ctx 1.3k (cached 100) · out 34 · $0.0013 · elapsed 0s]"
	if line != want {
		t.Errorf("meter line = %q, want %q", line, want)
	}
	var meterEntry *pi.Entry
	for _, entry := range session.Entries() {
		if entry.Type == pi.EntryTypeCustomMessage && entry.CustomType == "ezpi.meter" {
			meterEntry = entry
		}
	}
	if meterEntry == nil || meterEntry.Display == nil || *meterEntry.Display {
		t.Fatalf("meter custom_message = %+v", meterEntry)
	}
	if meterEntry.ContentText() != want {
		t.Errorf("custom message = %q", meterEntry.ContentText())
	}
}

func TestRunMeterDisabledAppendsNothing(t *testing.T) {
	dir := t.TempDir()
	contextPath := filepath.Join(dir, "context.json")
	ag, _ := contextAgent(t, fake.New(fake.Step{Text: "hello"}), dir, contextPath, nil)
	if _, err := ag.Run(context.Background(), "hi"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if messages := ag.History(); len(messages) != 2 {
		t.Errorf("messages = %d, want user+assistant only", len(messages))
	}
}

func TestRunCompactsAtThreshold(t *testing.T) {
	dir := t.TempDir()
	contextPath := filepath.Join(dir, "context.json")
	history := []pi.Message{}
	for i := 0; i < 4; i++ {
		history = append(history,
			pi.NewUserMessage(strings.Repeat("a", 400)),
			pi.NewAssistantMessage(pi.NewTextBlock(strings.Repeat("b", 400))),
		)
	}
	p := fake.New(
		fake.Step{Text: "summary of the older work"},
		fake.Step{Text: "done"},
	)
	sessionPath := filepath.Join(dir, "session.jsonl")
	session, err := pi.CreateSession(sessionPath, pi.NewSessionHeader("s1", dir, time.UnixMilli(1)))
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	defer session.Close()
	journal, err := log.OpenJournal(filepath.Join(dir, "journal.jsonl"))
	if err != nil {
		t.Fatalf("OpenJournal: %v", err)
	}
	ag, events := contextAgent(t, p, dir, contextPath, func(options *Options) {
		options.InitialHistory = history
		options.SessionFile = session
		options.Journal = journal
		options.Compaction = compactConfigForTest()
		options.ArchiveDir = filepath.Join(dir, "outputs")
	})
	if _, err := ag.Run(context.Background(), "continue"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	messages := ag.History()
	if len(messages) >= len(history)+1 {
		t.Errorf("context was not compacted: %d messages", len(messages))
	}
	if !strings.Contains(messages[0].TextContent(), "Summary of earlier conversation") {
		t.Errorf("first message = %q", messages[0].TextContent())
	}
	var start, done bool
	for _, event := range *events {
		switch event.Type {
		case EventCompactionStart:
			start = true
		case EventCompaction:
			done = true
		}
	}
	if !start || !done {
		t.Errorf("compaction events missing: %+v", *events)
	}
	files, err := filepath.Glob(filepath.Join(dir, "outputs", "compaction-*.json"))
	if err != nil || len(files) != 1 {
		t.Errorf("archive files = %v, %v", files, err)
	}
	compactionEntries := 0
	for _, entry := range session.Entries() {
		if entry.Type == pi.EntryTypeCompaction {
			compactionEntries++
			if entry.FirstKeptEntryID == "" || entry.TokensBefore == 0 {
				t.Errorf("compaction entry = %+v", entry)
			}
		}
	}
	if compactionEntries != 1 {
		t.Errorf("session compaction entries = %d", compactionEntries)
	}
	data, err := os.ReadFile(journal.Path())
	if err != nil {
		t.Fatalf("journal: %v", err)
	}
	if !strings.Contains(string(data), `"kind":"compaction"`) {
		t.Errorf("journal has no compaction line:\n%s", data)
	}
}

func TestRunRecoversFromOverflow(t *testing.T) {
	dir := t.TempDir()
	contextPath := filepath.Join(dir, "context.json")
	history := []pi.Message{
		pi.NewUserMessage(strings.Repeat("a", 400)),
		pi.NewAssistantMessage(pi.NewTextBlock(strings.Repeat("b", 400))),
	}
	p := fake.New(
		fake.Step{Err: &provider.Error{Kind: provider.ErrorContextOverflow, Message: "too long"}},
		fake.Step{Text: "summary"},
		fake.Step{Text: "done"},
	)
	ag, events := contextAgent(t, p, dir, contextPath, func(options *Options) {
		options.InitialHistory = history
		options.Compaction = compactConfigForTest()
		options.Compaction.ContextWindow = 1_000_000
		options.ArchiveDir = filepath.Join(dir, "outputs")
	})
	result, err := ag.Run(context.Background(), "continue")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.Status != "ok" || result.Summary != "done" {
		t.Errorf("result = %+v", result)
	}
	var overflow bool
	for _, event := range *events {
		if event.Type == EventCompaction && event.Compaction != nil && event.Compaction.Reason == "overflow" {
			overflow = true
		}
	}
	if !overflow {
		t.Errorf("no overflow compaction event: %+v", *events)
	}
}

func pricingForTest() meter.Pricing {
	return meter.Pricing{Model: &pi.Cost{Input: 1, Output: 2, CacheRead: 0.5}}
}

func compactConfigForTest() ctxstore.CompactionConfig {
	return ctxstore.CompactionConfig{Enabled: false, ReserveTokens: 50, KeepRecentTokens: 100, ContextWindow: 200}
}
