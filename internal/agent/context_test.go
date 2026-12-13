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
	session, err := pi.CreateSession(filepath.Join(dir, "session.jsonl"), pi.NewSessionHeader("s1", dir, time.UnixMilli(1)))
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	defer session.Close()
	ag, events := contextAgent(t, p, dir, contextPath, func(options *Options) {
		options.Tools = tool.NewRegistry(bashTool)
		options.SessionFile = session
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
	if len(requests[1].Messages) != 2 || requests[1].Messages[0].TextContent() != "short" {
		t.Fatalf("second request = %+v", requests[1].Messages)
	}
	// The applied edit is reported back to the model with counts and tokens.
	if note := requests[1].Messages[1].TextContent(); note != "[ezpi] context.json updated: 2 → 1 messages, 58 → 6 tokens." {
		t.Errorf("edit note = %q", note)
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
	if edit.BeforeCount != 2 || edit.AfterCount != 1 {
		t.Errorf("edit counts = %d → %d", edit.BeforeCount, edit.AfterCount)
	}
	// The previous valid version was backed up.
	backup, err := os.ReadFile(filepath.Join(dir, "context.bak.json"))
	if err != nil {
		t.Fatalf("backup: %v", err)
	}
	if !strings.Contains(string(backup), "much longer") {
		t.Errorf("backup does not contain the previous context: %s", backup)
	}
	// The success report is mirrored into the session under its own type.
	recorded := false
	for _, entry := range session.Entries() {
		if entry.Type == pi.EntryTypeCustomMessage && entry.CustomType == "ezpi.context_edit" {
			recorded = true
			if entry.Display == nil || *entry.Display {
				t.Errorf("context_edit entry is not hidden: %+v", entry)
			}
		}
	}
	if !recorded {
		t.Errorf("no ezpi.context_edit session entry: %+v", session.Entries())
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
	want := "[turn 1 · ctx 1.3k (cached 100) · msgs 2 · out 34 · $0.0013 · elapsed 0s]"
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

func TestRunAppendsMeterLineWithWindow(t *testing.T) {
	dir := t.TempDir()
	contextPath := filepath.Join(dir, "context.json")
	p := fake.New(fake.Step{
		Text:  "hello",
		Usage: &pi.Usage{Input: 100_000, Output: 34, TotalTokens: 100_034},
	})
	ag, _ := contextAgent(t, p, dir, contextPath, func(options *Options) {
		options.MeterEnabled = true
		options.MeterPricing = pricingForTest()
		options.ContextWindow = 262_144
	})
	if _, err := ag.Run(context.Background(), "hi"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	messages := ag.History()
	if len(messages) != 3 {
		t.Fatalf("messages = %d", len(messages))
	}
	line := messages[2].TextContent()
	want := "[turn 1 · ctx 100.0k/262k (38%, 162k left) · msgs 2 · out 34 · $0.10 · elapsed 0s]"
	if line != want {
		t.Errorf("meter line = %q, want %q", line, want)
	}
}

// TestRunMeterLineAsksToTrim pins the prompt's 76% rule: the dashboard line
// tells the model to trim once utilization passes the threshold.
func TestRunMeterLineAsksToTrim(t *testing.T) {
	dir := t.TempDir()
	contextPath := filepath.Join(dir, "context.json")
	p := fake.New(fake.Step{
		Text:  "hello",
		Usage: &pi.Usage{Input: 210_000, Output: 34, TotalTokens: 210_034},
	})
	ag, _ := contextAgent(t, p, dir, contextPath, func(options *Options) {
		options.MeterEnabled = true
		options.MeterPricing = pricingForTest()
		options.ContextWindow = 262_144
	})
	if _, err := ag.Run(context.Background(), "hi"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	line := ag.History()[2].TextContent()
	if !strings.Contains(line, "(80%, 52k left, trim context.json)") {
		t.Errorf("meter line = %q", line)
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
		fake.Step{
			Text:  "summary of the older work",
			Usage: &pi.Usage{Input: 2000, Output: 100, TotalTokens: 2100},
		},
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
		options.MeterPricing = pricingForTest()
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
			if entry.Usage == nil || entry.Usage.TotalTokens != 2100 {
				t.Errorf("compaction entry usage = %+v", entry.Usage)
			}
		}
	}
	if compactionEntries != 1 {
		t.Errorf("session compaction entries = %d", compactionEntries)
	}
	// The summary call is part of the dashboard cost: 2000 in at $1/M plus
	// 100 out at $2/M = $0.0022.
	if cost, known := ag.Cost(); !known || cost < 0.00219 || cost > 0.00221 {
		t.Errorf("cost = %v (known %v), want ~0.0022", cost, known)
	}
	data, err := os.ReadFile(journal.Path())
	if err != nil {
		t.Fatalf("journal: %v", err)
	}
	if !strings.Contains(string(data), `"kind":"compaction"`) {
		t.Errorf("journal has no compaction line:\n%s", data)
	}
}

func TestSeedMeterIncludesCompactionUsage(t *testing.T) {
	dir := t.TempDir()
	contextPath := filepath.Join(dir, "context.json")
	session, err := pi.CreateSession(filepath.Join(dir, "session.jsonl"), pi.NewSessionHeader("s1", dir, time.UnixMilli(1)))
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	defer session.Close()
	usage := pi.Usage{Input: 1000, Output: 100, TotalTokens: 1100}
	if err := session.Append(&pi.Entry{Type: pi.EntryTypeCompaction, Summary: "old", Usage: &usage}); err != nil {
		t.Fatalf("append compaction: %v", err)
	}
	p := fake.New(fake.Step{Text: "done"})
	ag, _ := contextAgent(t, p, dir, contextPath, func(options *Options) {
		options.SessionFile = session
		options.MeterPricing = pricingForTest()
	})
	if _, err := ag.Run(context.Background(), "continue"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	// The seeded run must include the earlier summary call: 1000 in at $1/M
	// plus 100 out at $2/M = $0.0012.
	cost, known := ag.Cost()
	if !known {
		t.Fatal("cost is unknown")
	}
	if cost < 0.00119 || cost > 0.00121 {
		t.Errorf("cost = %v, want ~0.0012", cost)
	}
}

func TestRunSurvivesThresholdCompactionFailure(t *testing.T) {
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
		fake.Step{Err: &provider.Error{Kind: provider.ErrorTransient, Message: "summary unavailable"}},
		fake.Step{Text: "done"},
	)
	ag, events := contextAgent(t, p, dir, contextPath, func(options *Options) {
		options.InitialHistory = history
		options.Compaction = compactConfigForTest()
	})
	result, err := ag.Run(context.Background(), "continue")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.Status != "ok" {
		t.Errorf("status = %q", result.Status)
	}
	var failed, compacted bool
	for _, event := range *events {
		switch event.Type {
		case EventCompactionFailed:
			failed = true
		case EventCompaction:
			compacted = true
		}
	}
	if !failed || compacted {
		t.Errorf("compaction events: failed=%v compacted=%v", failed, compacted)
	}
}

func TestCompactionWaitsForToolBatch(t *testing.T) {
	dir := t.TempDir()
	contextPath := filepath.Join(dir, "context.json")
	big := strings.Repeat("x", 300)
	p := fake.New(
		fake.Step{ToolCalls: []provider.ToolCall{
			{ID: "call_1", Name: "echo", Arguments: map[string]any{"value": big}},
			{ID: "call_2", Name: "echo", Arguments: map[string]any{"value": big}},
		}},
		fake.Step{Text: "summary"},
		fake.Step{Text: "done"},
	)
	ag, events := contextAgent(t, p, dir, contextPath, func(options *Options) {
		options.Tools = tool.NewRegistry(&echoTool{})
		options.InitialHistory = []pi.Message{pi.NewUserMessage(strings.Repeat("a", 400))}
		options.Compaction = compactConfigForTest()
	})
	if _, err := ag.Run(context.Background(), "continue"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	lastToolEnd, firstCompactionStart := -1, -1
	for i, event := range *events {
		switch event.Type {
		case EventToolEnd:
			lastToolEnd = i
		case EventCompactionStart:
			if firstCompactionStart < 0 {
				firstCompactionStart = i
			}
		}
	}
	if firstCompactionStart < 0 || lastToolEnd < 0 {
		t.Fatalf("missing events: compaction=%d toolEnd=%d", firstCompactionStart, lastToolEnd)
	}
	if firstCompactionStart < lastToolEnd {
		t.Errorf("compaction started at event %d, before the last tool_end at %d", firstCompactionStart, lastToolEnd)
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

// TestRunSanitizesMissingToolResult covers a model edit that deleted a tool
// result: the next request must still pair the call with a synthetic error.
func TestRunSanitizesMissingToolResult(t *testing.T) {
	dir := t.TempDir()
	contextPath := filepath.Join(dir, "context.json")
	orphan := ctxstore.New()
	orphan.Messages = []pi.Message{
		pi.NewUserMessage("original"),
		func() pi.Message {
			message := pi.NewAssistantMessage(pi.NewToolCallBlock("call_1", "bash", map[string]any{"command": "true"}))
			message.StopReason = pi.StopReasonToolUse
			return message
		}(),
	}
	if err := orphan.Save(contextPath); err != nil {
		t.Fatalf("Save: %v", err)
	}
	p := fake.New(fake.Step{Text: "done"})
	ag, _ := contextAgent(t, p, dir, contextPath, nil)
	if _, err := ag.Run(context.Background(), "continue"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	requests := p.Requests()
	if len(requests) != 1 {
		t.Fatalf("requests = %d", len(requests))
	}
	messages := requests[0].Messages
	if len(messages) != 4 {
		t.Fatalf("request messages = %d, want user+assistant+result+user", len(messages))
	}
	result := messages[2]
	if result.Role != pi.RoleToolResult || result.ToolCallID != "call_1" || !result.IsError {
		t.Fatalf("synthetic result = %+v", result)
	}
	if !strings.Contains(result.TextContent(), "No result provided") {
		t.Errorf("synthetic result text = %q", result.TextContent())
	}
}

// TestRunResumeDropsAbortedAssistant covers a resumed session whose last
// assistant turn was aborted: it stays in the session but never reaches
// context.json or a request.
func TestRunResumeDropsAbortedAssistant(t *testing.T) {
	dir := t.TempDir()
	contextPath := filepath.Join(dir, "context.json")
	session, err := pi.CreateSession(filepath.Join(dir, "session.jsonl"), pi.NewSessionHeader("s1", dir, time.UnixMilli(1)))
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	defer session.Close()
	if _, err := session.AppendMessage(pi.NewSystemMessage(map[string]string{"preamble": "sys"}, nil)); err != nil {
		t.Fatalf("system: %v", err)
	}
	if _, err := session.AppendMessage(pi.NewUserMessage("earlier question")); err != nil {
		t.Fatalf("user: %v", err)
	}
	partial := pi.NewAssistantMessage(pi.NewTextBlock("half an answer"))
	partial.StopReason = pi.StopReasonAborted
	if _, err := session.AppendMessage(partial); err != nil {
		t.Fatalf("assistant: %v", err)
	}
	history, err := pi.BuildContext(session)
	if err != nil {
		t.Fatalf("BuildContext: %v", err)
	}
	p := fake.New(fake.Step{Text: "done"})
	ag, _ := contextAgent(t, p, dir, contextPath, func(options *Options) {
		options.SessionFile = session
		options.InitialHistory = history
	})
	if _, err := ag.Run(context.Background(), "continue"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	requests := p.Requests()
	if len(requests) != 1 {
		t.Fatalf("requests = %d", len(requests))
	}
	for _, message := range requests[0].Messages {
		if strings.Contains(message.TextContent(), "half an answer") {
			t.Errorf("aborted assistant reached the request: %+v", requests[0].Messages)
		}
	}
	seeded, err := ctxstore.Load(contextPath)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	for _, message := range seeded.Messages {
		if strings.Contains(message.TextContent(), "half an answer") {
			t.Errorf("aborted assistant was seeded into context.json: %+v", seeded.Messages)
		}
	}
	// The session keeps the full record.
	found := false
	for _, entry := range session.Entries() {
		if entry.Message != nil && strings.Contains(entry.Message.TextContent(), "half an answer") {
			found = true
		}
	}
	if !found {
		t.Errorf("session lost the aborted assistant: %+v", session.Entries())
	}
}

func pricingForTest() meter.Pricing {
	return meter.Pricing{Model: &pi.Cost{Input: 1, Output: 2, CacheRead: 0.5}}
}

func compactConfigForTest() ctxstore.CompactionConfig {
	return ctxstore.CompactionConfig{Enabled: false, ReserveTokens: 50, KeepRecentTokens: 100, ContextWindow: 200}
}
