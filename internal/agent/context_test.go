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
		MemoryDir:         filepath.Join(dir, "memory"),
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

// TestRunKeepsUsageOutOfContext pins the rule that usage reporting never
// enters the conversation: context.json holds only the real user and assistant
// messages, and the totals stay available to the interface.
func TestRunKeepsUsageOutOfContext(t *testing.T) {
	dir := t.TempDir()
	contextPath := filepath.Join(dir, "context.json")
	session, err := pi.CreateSession(filepath.Join(dir, "session.jsonl"), pi.NewSessionHeader("s1", dir, time.UnixMilli(1)))
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	defer session.Close()
	p := fake.New(fake.Step{
		Text:  "hello",
		Usage: &pi.Usage{Input: 1200, Output: 34, CacheRead: 100, TotalTokens: 1334},
	})
	ag, _ := contextAgent(t, p, dir, contextPath, func(options *Options) {
		options.SessionFile = session
		options.MeterPricing = pricingForTest()
		options.ContextWindow = 262_144
	})
	if _, err := ag.Run(context.Background(), "hi"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	messages := ag.History()
	if len(messages) != 2 {
		t.Fatalf("messages = %d, want user+assistant only", len(messages))
	}
	for _, message := range messages {
		if strings.Contains(message.TextContent(), "[turn ") || strings.Contains(message.TextContent(), "ctx ") {
			t.Errorf("usage leaked into context: %q", message.TextContent())
		}
	}
	// The totals are still reported to the interface.
	if ag.Usage().Output != 34 {
		t.Errorf("usage = %+v", ag.Usage())
	}
	if cost, known := ag.Cost(); !known || cost <= 0 {
		t.Errorf("cost = %v (known %v)", cost, known)
	}
	for _, entry := range session.Entries() {
		if entry.Type == pi.EntryTypeCustomMessage && entry.CustomType == "ezpi.meter" {
			t.Errorf("meter custom_message should not be written: %+v", entry)
		}
	}
}

func TestRunCuratesToMemoryAtThreshold(t *testing.T) {
	dir := t.TempDir()
	contextPath := filepath.Join(dir, "context.json")
	history := []pi.Message{}
	for i := 0; i < 4; i++ {
		history = append(history,
			pi.NewUserMessage(strings.Repeat("a", 400)),
			pi.NewAssistantMessage(pi.NewTextBlock(strings.Repeat("b", 400))),
		)
	}
	curationReply := "<!-- topic: Session Start -->\n<!-- gist: the older work said a lot -->\n## Body\n\nverbatim detail"
	p := fake.New(
		fake.Step{
			Text:  curationReply,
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
		t.Errorf("context was not curated: %d messages", len(messages))
	}
	if !strings.Contains(messages[0].TextContent(), "[memory]") ||
		!strings.Contains(messages[0].TextContent(), "session-start.md") {
		t.Errorf("first message = %q", messages[0].TextContent())
	}
	// The offloaded detail lives in a memory page, not in the context.
	pagePath := filepath.Join(dir, "memory", "session-start.md")
	page, err := os.ReadFile(pagePath)
	if err != nil {
		t.Fatalf("memory page: %v", err)
	}
	if !strings.Contains(string(page), "verbatim detail") {
		t.Errorf("page = %s", page)
	}
	index, err := os.ReadFile(filepath.Join(dir, "memory", ctxstore.IndexName))
	if err != nil {
		t.Fatalf("memory index: %v", err)
	}
	if !strings.Contains(string(index), "session-start.md") {
		t.Errorf("index = %s", index)
	}
	var start, done bool
	for _, event := range *events {
		switch event.Type {
		case EventMemoryCurateStart:
			start = true
		case EventMemoryCurated:
			done = true
		}
	}
	if !start || !done {
		t.Errorf("memory curation events missing: %+v", *events)
	}
	files, err := filepath.Glob(filepath.Join(dir, "outputs", "memory-archive-*.json"))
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
			if !strings.Contains(entry.Summary, "session-start.md") {
				t.Errorf("compaction entry summary = %q", entry.Summary)
			}
		}
	}
	if compactionEntries != 1 {
		t.Errorf("session compaction entries = %d", compactionEntries)
	}
	// The curation call is part of the dashboard cost: 2000 in at $1/M plus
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
		case EventMemoryCurateFail:
			failed = true
		case EventMemoryCurated:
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
		case EventMemoryCurateStart:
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
		if event.Type == EventMemoryCurated && event.Compaction != nil && event.Compaction.Reason == "overflow" {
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

// curatedEvent reports whether a memory curation completed.
func curatedEvent(events []Event) bool {
	for _, event := range events {
		if event.Type == EventMemoryCurated {
			return true
		}
	}
	return false
}

// usageTokens is the context size a message reports, or 0 when it has none.
func usageTokens(message pi.Message) int {
	if message.Usage == nil {
		return 0
	}
	return message.Usage.ContextTokens()
}

// TestMaybeCompactUsesUsageAnchor pins the anchor rule: the text estimate sits
// below the threshold, but the latest provider usage report is above it, so
// curation must start anyway (task 023).
func TestMaybeCompactUsesUsageAnchor(t *testing.T) {
	dir := t.TempDir()
	curationReply := "<!-- topic: Anchored Curate -->\n<!-- gist: anchored by provider usage -->\n## Body\n\ndetail"
	history := []pi.Message{
		pi.NewUserMessage(strings.Repeat("a", 400)), // 4 + 100
		{
			Role:       pi.RoleAssistant,
			Content:    []pi.ContentBlock{pi.NewTextBlock("ok")},
			Usage:      &pi.Usage{Input: 500, Output: 100, TotalTokens: 600},
			StopReason: pi.StopReasonStop,
		},
		pi.NewUserMessage(strings.Repeat("b", 400)), // 4 + 100
	}
	config := ctxstore.CompactionConfig{ReserveTokens: 50, KeepRecentTokens: 100, ContextWindow: 500}
	if estimated := meter.CountMessages(history); estimated >= config.Threshold() {
		t.Fatalf("setup: text estimate %d already crosses threshold %d", estimated, config.Threshold())
	}
	p := fake.New(fake.Step{Text: curationReply}, fake.Step{Text: "done"})
	ag, events := contextAgent(t, p, dir, filepath.Join(dir, "context.json"), func(options *Options) {
		options.InitialHistory = history
		options.Compaction = config
	})
	if _, err := ag.Run(context.Background(), "continue"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !curatedEvent(*events) {
		t.Fatalf("no curation despite the usage anchor (text estimate %d < threshold %d): %v",
			meter.CountMessages(history), config.Threshold(), eventTypes(*events))
	}
	messages := ag.History()
	if len(messages) == 0 || !strings.Contains(messages[0].TextContent(), "[memory]") {
		t.Errorf("first message = %+v, want the pointer", messages)
	}
}

// TestMaybeCompactCountsRequestOverhead pins the no-anchor path: the system
// prompt and tool declarations are not in context.json, so they are added to
// the estimate and can push a run over the threshold on their own.
func TestMaybeCompactCountsRequestOverhead(t *testing.T) {
	history := []pi.Message{
		pi.NewUserMessage(strings.Repeat("a", 400)),
		pi.NewUserMessage(strings.Repeat("b", 400)),
	}
	config := ctxstore.CompactionConfig{ReserveTokens: 100, KeepRecentTokens: 100, ContextWindow: 400}
	if estimated := meter.CountMessages(history); estimated >= config.Threshold() {
		t.Fatalf("setup: text estimate %d already crosses threshold %d", estimated, config.Threshold())
	}
	system := strings.Repeat("s", 800) // 200 estimated tokens
	if tokens := meter.CountMessages(history) + requestOverheadTokens(system, nil); tokens <= config.Threshold() {
		t.Fatalf("setup: estimate %d with overhead does not cross %d", tokens, config.Threshold())
	}
	curationReply := "<!-- topic: Overhead Curate -->\n<!-- gist: overhead counts -->\n## Body\n\ndetail"

	t.Run("counts system and tools", func(t *testing.T) {
		dir := t.TempDir()
		p := fake.New(fake.Step{Text: curationReply}, fake.Step{Text: "done"})
		ag, events := contextAgent(t, p, dir, filepath.Join(dir, "context.json"), func(options *Options) {
			options.InitialHistory = history
			options.System = system
			options.Compaction = config
		})
		if _, err := ag.Run(context.Background(), "continue"); err != nil {
			t.Fatalf("Run: %v", err)
		}
		if !curatedEvent(*events) {
			t.Fatalf("no curation despite the request overhead: %v", eventTypes(*events))
		}
	})

	t.Run("below threshold without the overhead", func(t *testing.T) {
		dir := t.TempDir()
		p := fake.New(fake.Step{Text: "done"})
		ag, events := contextAgent(t, p, dir, filepath.Join(dir, "context.json"), func(options *Options) {
			options.InitialHistory = history
			options.Compaction = config
		})
		if _, err := ag.Run(context.Background(), "continue"); err != nil {
			t.Fatalf("Run: %v", err)
		}
		if curatedEvent(*events) {
			t.Errorf("curated without the request overhead: %v", eventTypes(*events))
		}
	})
}

// TestCompactionClearsKeptTailUsage pins the stale-anchor rule: the kept tail
// was generated in a larger context, so its usage must not survive the
// replacement (Standards.md §7.3).
func TestCompactionClearsKeptTailUsage(t *testing.T) {
	dir := t.TempDir()
	curationReply := "<!-- topic: Tail Usage -->\n<!-- gist: kept tail usage cleared -->\n## Body\n\ndetail"
	history := []pi.Message{
		pi.NewUserMessage(strings.Repeat("a", 400)),                       // 4 + 100
		pi.NewAssistantMessage(pi.NewTextBlock(strings.Repeat("b", 400))), // 4 + 100
		pi.NewUserMessage(strings.Repeat("c", 400)),                       // 4 + 100
		{
			Role:       pi.RoleAssistant,
			Content:    []pi.ContentBlock{pi.NewTextBlock("latest answer")},
			Usage:      &pi.Usage{Input: 600, Output: 100, TotalTokens: 700},
			StopReason: pi.StopReasonStop,
		},
	}
	config := ctxstore.CompactionConfig{ReserveTokens: 50, KeepRecentTokens: 100, ContextWindow: 500}
	if estimated := meter.CountMessages(history); estimated >= config.Threshold() {
		t.Fatalf("setup: text estimate %d already crosses threshold %d", estimated, config.Threshold())
	}
	p := fake.New(fake.Step{Text: curationReply}, fake.Step{Text: "done"})
	ag, events := contextAgent(t, p, dir, filepath.Join(dir, "context.json"), func(options *Options) {
		options.InitialHistory = history
		options.Compaction = config
	})
	if _, err := ag.Run(context.Background(), "continue"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !curatedEvent(*events) {
		t.Fatalf("setup: no curation happened: %v", eventTypes(*events))
	}
	messages := ag.History()
	var kept *pi.Message
	for i := range messages {
		if messages[i].Role == pi.RoleAssistant && messages[i].TextContent() == "latest answer" {
			kept = &messages[i]
		}
	}
	if kept == nil {
		t.Fatalf("kept assistant missing from the context: %+v", messages)
	}
	if tokens := usageTokens(*kept); tokens != 0 {
		t.Errorf("kept tail usage = %d, want 0", tokens)
	}
	if _, anchored := meter.ContextTokens(messages); anchored {
		t.Errorf("the replacement context is still anchored by a stale usage report")
	}
}

func pricingForTest() meter.Pricing {
	return meter.Pricing{Model: &pi.Cost{Input: 1, Output: 2, CacheRead: 0.5}}
}

func compactConfigForTest() ctxstore.CompactionConfig {
	return ctxstore.CompactionConfig{Enabled: false, ReserveTokens: 50, KeepRecentTokens: 100, ContextWindow: 200}
}

// TestFirstKeptEntryIDAlignsKeptTailSuffix pins the fix for duplicate message
// text: the kept tail is aligned from the end of the active path, so an
// identical earlier turn can never move the pointer onto the wrong message.
func TestFirstKeptEntryIDAlignsKeptTailSuffix(t *testing.T) {
	dir := t.TempDir()
	session, err := pi.CreateSession(filepath.Join(dir, "session.jsonl"),
		pi.NewSessionHeader("kept", dir, time.UnixMilli(1)))
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	defer session.Close()
	appendMessage := func(message pi.Message) *pi.Entry {
		t.Helper()
		entry, err := session.AppendMessage(message)
		if err != nil {
			t.Fatalf("AppendMessage: %v", err)
		}
		return entry
	}
	appendMessage(pi.Message{Role: pi.RoleSystem, Content: []pi.ContentBlock{pi.NewTextBlock("sys")}})
	appendMessage(pi.NewUserMessage("q1"))
	a1 := appendMessage(assistantForTest("DUP ANSWER"))
	u2 := appendMessage(pi.NewUserMessage("q2"))
	a2 := appendMessage(assistantForTest("DUP ANSWER"))
	u3 := appendMessage(pi.NewUserMessage("q3"))
	a3 := appendMessage(assistantForTest("tail"))
	p := fake.New()
	ag, _ := contextAgent(t, p, dir, filepath.Join(dir, "context.json"), func(options *Options) {
		options.SessionFile = session
	})
	// A full kept tail must resolve to the first kept message even though its
	// text repeats later on the same branch.
	full := []pi.Message{*a1.Message, *u2.Message, *a2.Message, *u3.Message, *a3.Message}
	if got := ag.firstKeptEntryID(full); got != a1.ID {
		t.Errorf("full tail = %q, want the first kept entry %q", got, a1.ID)
	}
	// A shorter tail anchored later resolves to that anchor, not to the
	// earliest copy of its text.
	short := []pi.Message{*a2.Message, *u3.Message, *a3.Message}
	if got := ag.firstKeptEntryID(short); got != a2.ID {
		t.Errorf("short tail = %q, want %q", got, a2.ID)
	}
	if got := ag.firstKeptEntryID(nil); got != "" {
		t.Errorf("empty tail = %q, want an empty firstKeptEntryId", got)
	}
}

func assistantForTest(text string) pi.Message {
	message := pi.NewAssistantMessage(pi.NewTextBlock(text))
	message.StopReason = pi.StopReasonStop
	return message
}

// TestBuildCurationPromptSkipsEmptyToolResult covers a silent command (bash
// "true") in the offloaded range: an empty "[Tool result]: " line carries no
// detail into the memory page, so the prompt leaves it out, as pi's
// serializeConversation does.
func TestBuildCurationPromptSkipsEmptyToolResult(t *testing.T) {
	messages := []pi.Message{
		pi.NewAssistantMessage(pi.NewToolCallBlock("call_1", "bash", map[string]any{"command": "true"})),
		pi.NewToolResultMessage("call_1", "bash", "", false),
		pi.NewAssistantMessage(pi.NewToolCallBlock("call_2", "bash", map[string]any{"command": "ls"})),
		pi.NewToolResultMessage("call_2", "bash", "a.txt", false),
	}
	prompt := buildCurationPrompt(messages)
	if strings.Contains(prompt, "[Tool result]: \n") || strings.HasSuffix(prompt, "[Tool result]: ") {
		t.Errorf("prompt kept an empty tool result line:\n%s", prompt)
	}
	if !strings.Contains(prompt, "[Tool result]: a.txt") {
		t.Errorf("prompt dropped the non-empty result:\n%s", prompt)
	}
	if got := strings.Count(prompt, "[Tool result]:"); got != 1 {
		t.Errorf("tool result lines = %d, want 1:\n%s", got, prompt)
	}
}
