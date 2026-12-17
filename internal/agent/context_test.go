package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	ctxstore "github.com/geekjam/ezpi/internal/context"
	"github.com/geekjam/ezpi/internal/meter"

	"github.com/geekjam/ezpi/internal/log"
	"github.com/geekjam/ezpi/internal/pi"
	"github.com/geekjam/ezpi/internal/provider"
	"github.com/geekjam/ezpi/internal/provider/fake"
	"github.com/geekjam/ezpi/internal/tool"
	"github.com/geekjam/ezpi/internal/tool/bash"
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
	curationReply := "<!-- topic: Session Start -->\n<!-- gist: the older work said a lot -->\n## Body\n\nverbatim detail\n<!-- end -->"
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
			// The summary is the pointer text only: it names the page but
			// carries no absolute path (task 035).
			if !strings.Contains(entry.Summary, "[memory]") || !strings.Contains(entry.Summary, "session-start.md") {
				t.Errorf("compaction entry summary = %q", entry.Summary)
			}
			if strings.Contains(entry.Summary, dir) {
				t.Errorf("compaction entry summary leaks an absolute path: %q", entry.Summary)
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
	reply := "<!-- topic: Overflow Page -->\n<!-- gist: recovered from overflow -->\n## Body\\detail\n<!-- end -->"
	p := fake.New(
		fake.Step{Err: &provider.Error{Kind: provider.ErrorContextOverflow, Message: "too long"}},
		fake.Step{Text: reply},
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

// TestRunRepairsDuplicateToolCallIDs resumes the context that used to break a
// session: a proxy derived the tool call id from the call's content, so the
// same tool with the same arguments appeared twice with one id (task 031). The
// run must continue, and the request must carry unique ids.
func TestRunRepairsDuplicateToolCallIDs(t *testing.T) {
	dir := t.TempDir()
	contextPath := filepath.Join(dir, "context.json")
	stored := ctxstore.New()
	call := func() pi.Message {
		message := pi.NewAssistantMessage(pi.NewToolCallBlock("call_0_aad84d7bf4c53dbb", "bash",
			map[string]any{"command": "true"}))
		message.StopReason = pi.StopReasonToolUse
		return message
	}
	result := func() pi.Message {
		return pi.NewToolResultMessage("call_0_aad84d7bf4c53dbb", "bash", "ok", false)
	}
	stored.Messages = []pi.Message{
		pi.NewUserMessage("first"), call(), result(),
		pi.NewUserMessage("again"), call(), result(),
	}
	if err := stored.Save(contextPath); err != nil {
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
	ids := map[string]int{}
	for _, message := range requests[0].Messages {
		switch message.Role {
		case pi.RoleAssistant:
			for _, block := range message.ToolCalls() {
				ids[block.ID]++
			}
		case pi.RoleToolResult:
			ids[message.ToolCallID]--
		}
	}
	if len(ids) != 2 || ids["call_0_aad84d7bf4c53dbb"] != 0 || ids["call_0_aad84d7bf4c53dbb_2"] != 0 {
		t.Fatalf("request tool call ids = %v, want two balanced pairs", ids)
	}
	// The stored context keeps the ids the provider handed out.
	reloaded, err := ctxstore.Load(contextPath)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(reloaded.Messages) != 8 {
		t.Fatalf("context messages = %d, want 8 (6 seeded + prompt + reply)", len(reloaded.Messages))
	}
}

// TestRunDropsForeignModelThinking resumes a context.json that holds thinking
// blocks from two models (task 032): the current model's blocks are replayed,
// the other model's are not, and the stored file keeps both.
func TestRunDropsForeignModelThinking(t *testing.T) {
	dir := t.TempDir()
	contextPath := filepath.Join(dir, "context.json")
	stored := ctxstore.New()
	thinking := func(text, signature string) pi.ContentBlock {
		block := pi.NewThinkingBlock(text, signature)
		block.EncryptedContent = "enc-" + signature
		block.ID = "rs-" + signature
		return block
	}
	ownCall := pi.NewAssistantMessage(
		thinking("own reasoning", "sig-own"),
		pi.NewToolCallBlock("call_1", "bash", map[string]any{"command": "echo hi"}),
	)
	ownCall.Provider, ownCall.API, ownCall.Model = "fake", "fake", "fake-model"
	ownCall.StopReason = pi.StopReasonToolUse
	foreign := pi.NewAssistantMessage(
		thinking("foreign reasoning", "sig-foreign"),
		pi.NewTextBlock("foreign answer"),
	)
	foreign.Provider, foreign.API, foreign.Model = "other", "other-api", "other-model"
	foreign.StopReason = pi.StopReasonStop
	stored.Messages = []pi.Message{
		pi.NewUserMessage("first"),
		ownCall,
		pi.NewToolResultMessage("call_1", "bash", "hi", false),
		foreign,
		pi.NewUserMessage("again"),
	}
	if err := stored.Save(contextPath); err != nil {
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
	var ownThinking, foreignThinking int
	ids := map[string]int{}
	for _, message := range requests[0].Messages {
		switch message.Role {
		case pi.RoleAssistant:
			for _, block := range message.Content {
				switch block.Type {
				case pi.BlockThinking:
					switch block.ThinkingSignature {
					case "sig-own":
						ownThinking++
					case "sig-foreign":
						foreignThinking++
					}
				case pi.BlockToolCall:
					ids[block.ID]++
				}
			}
		case pi.RoleToolResult:
			ids[message.ToolCallID]--
		}
	}
	if ownThinking != 1 {
		t.Errorf("current model thinking = %d, want 1", ownThinking)
	}
	if foreignThinking != 0 {
		t.Errorf("foreign model thinking = %d, want 0", foreignThinking)
	}
	if len(ids) != 1 || ids["call_1"] != 0 {
		t.Errorf("tool call ids = %v, want one balanced pair", ids)
	}
	// The stored context is not rewritten: both thinking blocks are still on
	// disk, so switching back to the other model replays them again.
	reloaded, err := ctxstore.Load(contextPath)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	storedSignatures := map[string]int{}
	for _, message := range reloaded.Messages {
		for _, block := range message.Content {
			if block.Type == pi.BlockThinking {
				storedSignatures[block.ThinkingSignature]++
			}
		}
	}
	if storedSignatures["sig-own"] != 1 || storedSignatures["sig-foreign"] != 1 {
		t.Errorf("stored thinking signatures = %v, want both models kept", storedSignatures)
	}
	if len(reloaded.Messages) != 7 {
		t.Errorf("context messages = %d, want 7 (5 seeded + prompt + reply)", len(reloaded.Messages))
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
	curationReply := "<!-- topic: Anchored Curate -->\n<!-- gist: anchored by provider usage -->\n## Body\n\ndetail\n<!-- end -->"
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
	curationReply := "<!-- topic: Overhead Curate -->\n<!-- gist: overhead counts -->\n## Body\n\ndetail\n<!-- end -->"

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
	curationReply := "<!-- topic: Tail Usage -->\n<!-- gist: kept tail usage cleared -->\n## Body\n\ndetail\n<!-- end -->"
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
	prompt := buildCurationPrompt(messages, "")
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

// TestCurationPromptCarriesIndexAndSummaryIsPointerOnly pins task 035: the
// curation request carries memory/INDEX.md when the session has one (and no
// "Existing memory pages" block when it has none), and the compaction entry's
// Summary is the pointer text with no absolute path.
func TestCurationPromptCarriesIndexAndSummaryIsPointerOnly(t *testing.T) {
	reply := curationPage("Session Start", "the older work said a lot", "## Body\n\nverbatim detail")
	run := func(t *testing.T, seedIndex bool) (requests []provider.Request, entry *pi.Entry, dir string) {
		t.Helper()
		dir = t.TempDir()
		contextPath := filepath.Join(dir, "context.json")
		if seedIndex {
			memoryDir := filepath.Join(dir, "memory")
			if err := os.MkdirAll(memoryDir, 0o755); err != nil {
				t.Fatal(err)
			}
			index := "# Memory index\n\n| page | source | gist |\n|---|---|---|\n" +
				"| [old](old.md) | 4 messages | the old gist |\n"
			if err := os.WriteFile(filepath.Join(memoryDir, ctxstore.IndexName), []byte(index), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		sessionPath := filepath.Join(dir, "session.jsonl")
		session, err := pi.CreateSession(sessionPath, pi.NewSessionHeader("s1", dir, time.UnixMilli(1)))
		if err != nil {
			t.Fatalf("CreateSession: %v", err)
		}
		defer session.Close()
		p := fake.New(
			fake.Step{Text: reply, Usage: &pi.Usage{Input: 2000, Output: 100, TotalTokens: 2100}},
			fake.Step{Text: "done"},
		)
		ag, _ := contextAgent(t, p, dir, contextPath, func(options *Options) {
			options.InitialHistory = curationTestHistory()
			options.SessionFile = session
			options.Compaction = compactConfigForTest()
		})
		if _, err := ag.Run(context.Background(), "continue"); err != nil {
			t.Fatalf("Run: %v", err)
		}
		for _, e := range session.Entries() {
			if e.Type == pi.EntryTypeCompaction {
				entry = e
			}
		}
		// A resume rebuilds the request from the JSONL: the compaction entry
		// projects into the first message as the pointer text alone.
		rebuilt, err := pi.BuildRequestContext(session)
		if err != nil {
			t.Fatalf("BuildRequestContext: %v", err)
		}
		if len(rebuilt) == 0 || !strings.Contains(rebuilt[0].TextContent(), "session-start.md") ||
			strings.Contains(rebuilt[0].TextContent(), dir) {
			t.Errorf("resumed first message = %q", rebuilt[0].TextContent())
		}
		return p.Requests(), entry, dir
	}

	requests, entry, dir := run(t, true)
	if got := curationRequests(requests); got != 1 {
		t.Fatalf("curation requests = %d, want 1", got)
	}
	var curationBody string
	for _, request := range requests {
		if request.System == curationSystemPrompt && len(request.Messages) > 0 {
			curationBody = request.Messages[0].TextContent()
		}
	}
	if !strings.Contains(curationBody, "Existing memory pages (memory/INDEX.md):") ||
		!strings.Contains(curationBody, "[old](old.md)") {
		t.Errorf("curation prompt has no index block:\n%s", curationBody)
	}
	if entry == nil {
		t.Fatal("no compaction entry")
	}
	if !strings.Contains(entry.Summary, "[memory]") || !strings.Contains(entry.Summary, "session-start.md") {
		t.Errorf("summary = %q, want the pointer text", entry.Summary)
	}
	if strings.Contains(entry.Summary, dir) {
		t.Errorf("summary leaks an absolute path: %q", entry.Summary)
	}

	requests, _, _ = run(t, false)
	for _, request := range requests {
		if request.System == curationSystemPrompt && len(request.Messages) > 0 {
			if body := request.Messages[0].TextContent(); strings.Contains(body, "Existing memory pages") {
				t.Errorf("curation prompt has an index block without an index:\n%s", body)
			}
		}
	}
}

// curationPage builds a complete curation reply: the end marker is what proves
// the reply was not cut off by the output token limit (task 025).
func curationPage(topic, gist, body string) string {
	return "<!-- topic: " + topic + " -->" + nl + "<!-- gist: " + gist + " -->" + nl + body + nl + curationEndMarker
}

const nl = string(rune(10))

// truncatedCuration is a reply that stopped mid-body: no end marker.
const truncatedCuration = `<!-- topic: Cut Off -->
<!-- gist: the body stopped mid-sentence -->
## Body

verbatim detail that stops`

// TestParseCurationRequiresEndMarker pins the truncation sentinel: the body
// must end with the marker, which is stripped; a missing marker or text after
// it is truncation (task 025).
func TestParseCurationRequiresEndMarker(t *testing.T) {
	cases := []struct {
		name string
		text string
		body string
		err  error
	}{
		{
			name: "marker stripped",
			text: "<!-- topic: A -->" + nl + "<!-- gist: g -->" + nl + "body line" + nl + "<!-- end -->",
			body: "body line",
		},
		{
			name: "blank lines after the marker are fine",
			text: "<!-- topic: A -->" + nl + "body line" + nl + "<!-- end -->" + nl + nl,
			body: "body line",
		},
		{
			name: "missing marker is truncation",
			text: "<!-- topic: A -->" + nl + "body line",
			err:  errCurationTruncated,
		},
		{
			name: "text after the marker is truncation",
			text: "<!-- topic: A -->" + nl + "body line" + nl + "<!-- end -->" + nl + "trailing prose",
			err:  errCurationTruncated,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			curation, err := parseCuration(tc.text)
			if tc.err != nil {
				if !errors.Is(err, tc.err) {
					t.Fatalf("err = %v, want %v", err, tc.err)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseCuration: %v", err)
			}
			if curation.Body != tc.body {
				t.Errorf("body = %q, want %q", curation.Body, tc.body)
			}
		})
	}
}

// curationTestHistory is large enough to cross compactConfigForTest's
// threshold (150 tokens) on the first request.
func curationTestHistory() []pi.Message {
	history := []pi.Message{}
	for i := 0; i < 4; i++ {
		history = append(history,
			pi.NewUserMessage(strings.Repeat("a", 400)),
			pi.NewAssistantMessage(pi.NewTextBlock(strings.Repeat("b", 400))),
		)
	}
	return history
}

// curationRequests counts the model calls that carried the curation prompt.
func curationRequests(requests []provider.Request) int {
	count := 0
	for _, request := range requests {
		if request.System == curationSystemPrompt {
			count++
		}
	}
	return count
}

// TestCurationTruncationKeepsContext pins that a reply without the end marker
// is not written: no page, no context change, and a failure event (task 025).
func TestCurationTruncationKeepsContext(t *testing.T) {
	dir := t.TempDir()
	contextPath := filepath.Join(dir, "context.json")
	history := curationTestHistory()
	p := fake.New(
		fake.Step{Text: truncatedCuration, Usage: &pi.Usage{Input: 900, Output: 40, TotalTokens: 940}},
		fake.Step{Text: "done"},
	)
	ag, events := contextAgent(t, p, dir, contextPath, func(options *Options) {
		options.InitialHistory = history
		options.Compaction = compactConfigForTest()
	})
	if _, err := ag.Run(context.Background(), "continue"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	loaded, err := ctxstore.Load(contextPath)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(loaded.Messages) != len(history)+2 {
		t.Errorf("context.json = %d messages, want %d (prompt and answer, nothing offloaded)",
			len(loaded.Messages), len(history)+2)
	}
	if files, err := filepath.Glob(filepath.Join(dir, "memory", "*.md")); err == nil && len(files) != 0 {
		t.Errorf("truncated curation wrote pages: %v", files)
	}
	var failed bool
	for _, event := range *events {
		if event.Type == EventMemoryCurateFail && strings.Contains(event.Compaction.Error, "truncat") {
			failed = true
		}
	}
	if !failed {
		t.Errorf("no truncation failure event: %v", eventTypes(*events))
	}
}

// TestCurationLengthStopRejected pins that a length stop is truncation even
// when the reply happens to end with the marker (task 025).
func TestCurationLengthStopRejected(t *testing.T) {
	dir := t.TempDir()
	contextPath := filepath.Join(dir, "context.json")
	p := fake.New(
		fake.Step{
			Text:       curationPage("Length Stop", "the reply hit the limit", "## Body"+nl+nl+"detail"),
			StopReason: pi.StopReasonLength,
			Usage:      &pi.Usage{Input: 900, Output: 16000, TotalTokens: 16900},
		},
		fake.Step{Text: "done"},
	)
	ag, events := contextAgent(t, p, dir, contextPath, func(options *Options) {
		options.InitialHistory = curationTestHistory()
		options.Compaction = compactConfigForTest()
	})
	if _, err := ag.Run(context.Background(), "continue"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if files, err := filepath.Glob(filepath.Join(dir, "memory", "*.md")); err == nil && len(files) != 0 {
		t.Errorf("a length stop wrote pages: %v", files)
	}
	var failed bool
	for _, event := range *events {
		if event.Type == EventMemoryCurateFail {
			failed = true
			if !strings.Contains(event.Compaction.Error, "output token limit") {
				t.Errorf("error = %q", event.Compaction.Error)
			}
		}
	}
	if !failed {
		t.Errorf("a length stop was not reported: %v", eventTypes(*events))
	}
}

// TestCurationFailureRecordsUsage pins that a failed curation is billed: the
// totals, the journal line, and the event all carry the usage it spent
// (task 025).
func TestCurationFailureRecordsUsage(t *testing.T) {
	dir := t.TempDir()
	contextPath := filepath.Join(dir, "context.json")
	journal, err := log.OpenJournal(filepath.Join(dir, "journal.jsonl"))
	if err != nil {
		t.Fatalf("OpenJournal: %v", err)
	}
	spent := pi.Usage{Input: 1000, Output: 50, TotalTokens: 1050}
	p := fake.New(
		fake.Step{Text: truncatedCuration, Usage: &spent},
		fake.Step{Text: "done"},
	)
	ag, events := contextAgent(t, p, dir, contextPath, func(options *Options) {
		options.InitialHistory = curationTestHistory()
		options.Compaction = compactConfigForTest()
		options.Journal = journal
		options.MeterPricing = pricingForTest()
		options.Cost = &pi.Cost{Input: 1, Output: 2}
	})
	if _, err := ag.Run(context.Background(), "continue"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := ag.Usage(); got.Input != spent.Input || got.Output != spent.Output {
		t.Errorf("session usage = %+v, want the failed curation included", got)
	}
	if cost, known := ag.Cost(); !known || cost <= 0 {
		t.Errorf("cost = %v (known %v), want the failed call billed", cost, known)
	}
	var failed *CompactionEvent
	for _, event := range *events {
		if event.Type == EventMemoryCurateFail {
			failed = event.Compaction
		}
	}
	if failed == nil || failed.Usage == nil || failed.Usage.Output != spent.Output {
		t.Fatalf("failure event = %+v, want the spent usage", failed)
	}
	data, err := os.ReadFile(journal.Path())
	if err != nil {
		t.Fatalf("journal: %v", err)
	}
	var entry log.JournalEntry
	found := false
	for _, line := range strings.Split(strings.TrimSpace(string(data)), nl) {
		var candidate log.JournalEntry
		if err := json.Unmarshal([]byte(line), &candidate); err != nil {
			t.Fatalf("journal line: %v", err)
		}
		if candidate.Kind == "compaction" {
			entry, found = candidate, true
		}
	}
	if !found {
		t.Fatalf("journal has no compaction line: %s", data)
	}
	if entry.Usage == nil || entry.Usage.Output != spent.Output || entry.CostUSD <= 0 {
		t.Errorf("journal usage = %+v, cost %v", entry.Usage, entry.CostUSD)
	}
	if entry.StopReason != string(pi.StopReasonStop) {
		t.Errorf("journal stop_reason = %q, want %q", entry.StopReason, pi.StopReasonStop)
	}
}

// curationFailureSteps scripts two failed curations separated by tool turns,
// followed by the steps that observe the pause.
func curationFailureSteps(tail ...fake.Step) []fake.Step {
	steps := []fake.Step{
		{Text: truncatedCuration, Usage: &pi.Usage{Input: 900, Output: 40, TotalTokens: 940}},
		{ToolCalls: []provider.ToolCall{{ID: "call_1", Name: "echo", Arguments: map[string]any{"value": "one"}}}},
		{Text: truncatedCuration, Usage: &pi.Usage{Input: 900, Output: 40, TotalTokens: 940}},
		{ToolCalls: []provider.ToolCall{{ID: "call_2", Name: "echo", Arguments: map[string]any{"value": "two"}}}},
	}
	return append(steps, tail...)
}

// TestCurationPausesAfterTwoFailures pins the failure cap: after two failed
// curations the next request boundary does not try again (task 025).
func TestCurationPausesAfterTwoFailures(t *testing.T) {
	dir := t.TempDir()
	contextPath := filepath.Join(dir, "context.json")
	p := fake.New(curationFailureSteps(fake.Step{Text: "done"})...)
	ag, events := contextAgent(t, p, dir, contextPath, func(options *Options) {
		options.Tools = tool.NewRegistry(&echoTool{})
		options.InitialHistory = curationTestHistory()
		options.Compaction = compactConfigForTest()
	})
	if _, err := ag.Run(context.Background(), "continue"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := curationRequests(p.Requests()); got != maxConsecutiveCurationFailures {
		t.Errorf("curation requests = %d, want %d (paused after the second failure)",
			got, maxConsecutiveCurationFailures)
	}
	if ag.curateFailures != maxConsecutiveCurationFailures {
		t.Errorf("curateFailures = %d", ag.curateFailures)
	}
	if ag.curatePausedUntil <= 0 {
		t.Errorf("curatePausedUntil = %d, want a pause threshold", ag.curatePausedUntil)
	}
	var failures int
	var paused bool
	for _, event := range *events {
		if event.Type != EventMemoryCurateFail {
			continue
		}
		failures++
		paused = event.Compaction.Paused
	}
	if failures != maxConsecutiveCurationFailures {
		t.Errorf("failure events = %d, want %d", failures, maxConsecutiveCurationFailures)
	}
	if !paused {
		t.Errorf("the last failure event does not report the pause")
	}
}

// TestCompactNowClearsCurationPause pins that /compact is an explicit retry:
// it lifts the pause and curates again (task 025).
func TestCompactNowClearsCurationPause(t *testing.T) {
	dir := t.TempDir()
	contextPath := filepath.Join(dir, "context.json")
	recovered := curationPage("Recovered Page", "the manual retry worked", "## Body"+nl+nl+"detail")
	p := fake.New(curationFailureSteps(
		fake.Step{Text: "done"},
		fake.Step{Text: recovered, Usage: &pi.Usage{Input: 500, Output: 50, TotalTokens: 550}},
	)...)
	ag, events := contextAgent(t, p, dir, contextPath, func(options *Options) {
		options.Tools = tool.NewRegistry(&echoTool{})
		options.InitialHistory = curationTestHistory()
		options.Compaction = compactConfigForTest()
	})
	if _, err := ag.Run(context.Background(), "continue"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if ag.curatePausedUntil <= 0 {
		t.Fatalf("setup: curation was not paused")
	}
	if err := ag.CompactNow(context.Background()); err != nil {
		t.Fatalf("CompactNow: %v", err)
	}
	if ag.curateFailures != 0 || ag.curatePausedUntil != 0 {
		t.Errorf("after /compact: failures=%d pausedUntil=%d", ag.curateFailures, ag.curatePausedUntil)
	}
	if !curatedEvent(*events) {
		t.Errorf("the manual retry did not curate: %v", eventTypes(*events))
	}
	if _, err := os.Stat(filepath.Join(dir, "memory", "recovered-page.md")); err != nil {
		t.Errorf("memory page: %v", err)
	}
}

// TestCurationPauseResumesAfterGrowth pins that growing the context by
// RetryGrowthTokens lifts the pause on its own (task 025).
func TestCurationPauseResumesAfterGrowth(t *testing.T) {
	dir := t.TempDir()
	contextPath := filepath.Join(dir, "context.json")
	recovered := curationPage("Grown Page", "growth resumed curation", "## Body"+nl+nl+"detail")
	p := fake.New(curationFailureSteps(
		fake.Step{Text: "done"},
		fake.Step{Text: recovered, Usage: &pi.Usage{Input: 500, Output: 50, TotalTokens: 550}},
		fake.Step{Text: "done again"},
	)...)
	ag, events := contextAgent(t, p, dir, contextPath, func(options *Options) {
		options.Tools = tool.NewRegistry(&echoTool{})
		options.InitialHistory = curationTestHistory()
		options.Compaction = compactConfigForTest()
	})
	if _, err := ag.Run(context.Background(), "continue"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if ag.curatePausedUntil <= 0 {
		t.Fatalf("setup: curation was not paused")
	}
	// The prompt alone grows the context past the pause threshold: the test
	// config's small window still gets the 4096-token floor.
	if _, err := ag.Run(context.Background(), strings.Repeat("x", 20000)); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !curatedEvent(*events) {
		t.Fatalf("growth did not resume curation: %v", eventTypes(*events))
	}
	if ag.curateFailures != 0 || ag.curatePausedUntil != 0 {
		t.Errorf("after growth: failures=%d pausedUntil=%d", ag.curateFailures, ag.curatePausedUntil)
	}
}

// TestClampMaxTokensToWindow pins the pi-equivalent clamp (task 036): unknown
// windows keep the budget, large windows keep the 15% safety margin, and small
// or nearly full windows fall back to the fixed 4096 margin with a 32768 cap.
func TestClampMaxTokensToWindow(t *testing.T) {
	cases := []struct {
		name                     string
		input, window, maxTokens int
		want                     int
	}{
		{"unknown window keeps budget", 1000, 0, 4096, 4096},
		{"unknown window floors at 1", 1000, 0, 0, 1},
		{"large window keeps budget", 1000, 385000, 65536, 65536},
		{"ratio margin clamps", 100000, 200000, 100000, 85000},
		{"ratio margin leaves budget intact", 100000, 385000, 65536, 65536},
		{"small window uses fixed margin", 10000, 32000, 65536, 17904},
		{"small room capped at 32768", 150000, 200000, 65536, 32768},
		{"negative room floors at 1", 100000, 32000, 65536, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := clampMaxTokensToWindow(tc.input, tc.window, tc.maxTokens); got != tc.want {
				t.Errorf("clampMaxTokensToWindow(%d, %d, %d) = %d, want %d",
					tc.input, tc.window, tc.maxTokens, got, tc.want)
			}
		})
	}
}

// TestRunTurnClampsMaxTokensToWindow pins that the agent clamps the request's
// max_tokens to the remaining context window and leaves it untouched when the
// window is unknown (task 036).
func TestRunTurnClampsMaxTokensToWindow(t *testing.T) {
	t.Run("window clamps", func(t *testing.T) {
		p := fake.New(fake.Step{Text: "ok"})
		ag, _, _ := newTestAgent(t, p, func(options *Options) {
			options.ContextWindow = 8192
			options.System = "sys"
		})
		if _, err := ag.Run(context.Background(), "hi"); err != nil {
			t.Fatalf("Run: %v", err)
		}
		requests := p.Requests()
		if len(requests) != 1 {
			t.Fatalf("requests = %d, want 1", len(requests))
		}
		input := meter.CountMessages([]pi.Message{pi.NewUserMessage("hi")}) +
			requestOverheadTokens("sys", ag.options.Tools.Specs())
		want := clampMaxTokensToWindow(input, 8192, 4096)
		if want >= 4096 {
			t.Fatalf("test setup does not clamp: want %d", want)
		}
		if requests[0].MaxTokens != want {
			t.Errorf("max_tokens = %d, want %d", requests[0].MaxTokens, want)
		}
	})
	t.Run("unknown window keeps the model budget", func(t *testing.T) {
		p := fake.New(fake.Step{Text: "ok"})
		ag, _, _ := newTestAgent(t, p, nil)
		if _, err := ag.Run(context.Background(), "hi"); err != nil {
			t.Fatalf("Run: %v", err)
		}
		if got := p.Requests()[0].MaxTokens; got != 4096 {
			t.Errorf("max_tokens = %d, want 4096", got)
		}
	})
}

// TestCurationClampsMaxTokensToWindow pins that the curation call uses the
// same remaining-window clamp as the main turn (task 036).
func TestCurationClampsMaxTokensToWindow(t *testing.T) {
	dir := t.TempDir()
	contextPath := filepath.Join(dir, "context.json")
	p := fake.New(
		fake.Step{Text: curationPage("Window Clamp", "curation max tokens clamped", "## Body\n\ndetail")},
		fake.Step{Text: "done"},
	)
	ag, _ := contextAgent(t, p, dir, contextPath, func(options *Options) {
		options.InitialHistory = curationTestHistory()
		options.Compaction = compactConfigForTest()
		options.ContextWindow = 8192
	})
	if _, err := ag.Run(context.Background(), "continue"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	var curation *provider.Request
	for _, request := range p.Requests() {
		if request.System == curationSystemPrompt {
			request := request
			curation = &request
		}
	}
	if curation == nil {
		t.Fatal("no curation request")
	}
	prompt := curation.Messages[0].TextContent()
	input := meter.Estimate(curationSystemPrompt) +
		meter.CountMessages([]pi.Message{pi.NewUserMessage(prompt)})
	want := clampMaxTokensToWindow(input, 8192, 4096)
	if want >= 4096 {
		t.Fatalf("test setup does not clamp: want %d", want)
	}
	if curation.MaxTokens != want {
		t.Errorf("curation max_tokens = %d, want %d", curation.MaxTokens, want)
	}
}
