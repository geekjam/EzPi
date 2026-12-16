package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ctxstore "github.com/geekjam/ezpi/internal/context"
	"github.com/geekjam/ezpi/internal/pi"
	"github.com/geekjam/ezpi/internal/provider"
	"github.com/geekjam/ezpi/internal/provider/fake"
)

// twoTurnTreeAgent runs two turns (user/assistant each) and returns the agent,
// its session, and the temp directory. Extra steps are appended to the fake
// provider script for curation calls.
func twoTurnTreeAgent(t *testing.T, extra ...fake.Step) (*Agent, *pi.Session, string) {
	t.Helper()
	dir := t.TempDir()
	session, err := pi.CreateSession(filepath.Join(dir, "session.jsonl"),
		pi.NewSessionHeader("s1", dir, time.UnixMilli(1)))
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	t.Cleanup(func() { session.Close() })
	steps := []fake.Step{
		{Text: "first answer", Usage: &pi.Usage{Input: 10, Output: 5, TotalTokens: 15}},
		{Text: "second answer", Usage: &pi.Usage{Input: 20, Output: 6, TotalTokens: 26}},
	}
	steps = append(steps, extra...)
	p := fake.New(steps...)
	ag, _ := contextAgent(t, p, dir, filepath.Join(dir, "context.json"), func(options *Options) {
		options.SessionFile = session
		options.MeterPricing = pricingForTest()
	})
	for _, prompt := range []string{"first question", "second question"} {
		if _, err := ag.Run(context.Background(), prompt); err != nil {
			t.Fatalf("Run %q: %v", prompt, err)
		}
	}
	return ag, session, dir
}

func lastEntry(session *pi.Session) *pi.Entry {
	entries := session.Entries()
	if len(entries) == 0 {
		return nil
	}
	return entries[len(entries)-1]
}

func TestNavigateTreeRebuildsContext(t *testing.T) {
	ag, session, dir := twoTurnTreeAgent(t)
	entries := messageEntries(t, session)
	if len(entries) != 5 {
		t.Fatalf("message entries = %d", len(entries))
	}
	assistant1 := entries[2]
	if _, err := ag.NavigateTree(context.Background(), assistant1.ID, false); err != nil {
		t.Fatalf("NavigateTree: %v", err)
	}
	if got := session.PositionID(); got != assistant1.ID {
		t.Errorf("position = %q, want %q", got, assistant1.ID)
	}
	messages := ag.History()
	if len(messages) != 2 {
		t.Fatalf("history = %+v", messages)
	}
	if messages[0].TextContent() != "first question" || messages[1].TextContent() != "first answer" {
		t.Errorf("history = %q, %q", messages[0].TextContent(), messages[1].TextContent())
	}
	data, err := os.ReadFile(filepath.Join(dir, "context.json"))
	if err != nil {
		t.Fatalf("read context: %v", err)
	}
	onDisk, err := ctxstore.Parse(data)
	if err != nil {
		t.Fatalf("parse context: %v", err)
	}
	if len(onDisk.Messages) != 2 {
		t.Errorf("context.json messages = %d: %s", len(onDisk.Messages), data)
	}

	marker := lastEntry(session)
	if marker.Type != pi.EntryTypeCustom || marker.CustomType != pi.CustomTypeTreePosition {
		t.Fatalf("tail entry = %+v", marker)
	}
	if marker.ParentID == nil || *marker.ParentID != assistant1.ID {
		t.Errorf("marker parent = %v, want %s", marker.ParentID, assistant1.ID)
	}
	if leaf, _ := marker.Data["leaf"].(string); leaf != assistant1.ID {
		t.Errorf("marker leaf = %v", marker.Data["leaf"])
	}

	reopened, err := pi.ReadSession(session.FilePath())
	if err != nil {
		t.Fatalf("ReadSession: %v", err)
	}
	if got := reopened.PositionID(); got != assistant1.ID {
		t.Errorf("reopened position = %q", got)
	}
}

func TestNavigateTreeToUserMessageReturnsEditorText(t *testing.T) {
	ag, session, _ := twoTurnTreeAgent(t)
	entries := messageEntries(t, session)
	assistant1, user2 := entries[2], entries[3]
	result, err := ag.NavigateTree(context.Background(), user2.ID, false)
	if err != nil {
		t.Fatalf("NavigateTree: %v", err)
	}
	if result.EditorText != "second question" {
		t.Errorf("editor text = %q", result.EditorText)
	}
	if result.Curated {
		t.Errorf("no curation was requested")
	}
	if got := session.PositionID(); got != assistant1.ID {
		t.Errorf("position = %q, want the parent %q", got, assistant1.ID)
	}
	messages := ag.History()
	if len(messages) != 2 || messages[1].TextContent() != "first answer" {
		t.Errorf("history = %+v", messages)
	}
}

func TestNavigateTreeCuratesLeftBranch(t *testing.T) {
	reply := "<!-- topic: First Branch -->\n<!-- gist: the first branch said a lot -->\n## Body\n\nverbatim branch detail\n<!-- end -->"
	ag, session, dir := twoTurnTreeAgent(t, fake.Step{
		Text:  reply,
		Usage: &pi.Usage{Input: 100, Output: 50, TotalTokens: 150},
	})
	entries := messageEntries(t, session)
	assistant1 := entries[2]
	result, err := ag.NavigateTree(context.Background(), assistant1.ID, true)
	if err != nil {
		t.Fatalf("NavigateTree: %v", err)
	}
	if !result.Curated || filepath.Base(result.Page) != "first-branch.md" {
		t.Fatalf("result = %+v", result)
	}
	if !strings.Contains(result.Pointer, "[memory]") || !strings.Contains(result.Pointer, "first-branch.md") {
		t.Errorf("pointer = %q", result.Pointer)
	}
	page, err := os.ReadFile(filepath.Join(dir, "memory", "first-branch.md"))
	if err != nil {
		t.Fatalf("memory page: %v", err)
	}
	if !strings.Contains(string(page), "verbatim branch detail") {
		t.Errorf("page = %s", page)
	}
	index, err := os.ReadFile(filepath.Join(dir, "memory", ctxstore.IndexName))
	if err != nil {
		t.Fatalf("memory index: %v", err)
	}
	if !strings.Contains(string(index), "[first-branch](first-branch.md)") {
		t.Errorf("index = %s", index)
	}

	var pointer *pi.Entry
	for _, entry := range session.Entries() {
		if entry.Type == pi.EntryTypeCustomMessage && entry.CustomType == pi.CustomTypeBranchPointer {
			pointer = entry
		}
	}
	if pointer == nil {
		t.Fatal("no branch pointer custom_message")
	}
	if pointer.Display == nil || *pointer.Display {
		t.Errorf("pointer display = %v, want false", pointer.Display)
	}
	marker := lastEntry(session)
	if marker.ParentID == nil || *marker.ParentID != pointer.ID {
		t.Errorf("marker parent = %v, want the pointer %s", marker.ParentID, pointer.ID)
	}
	// The pointer is the recorded position so the tree's active path matches
	// the context the model receives.
	if got := session.PositionID(); got != pointer.ID {
		t.Errorf("position = %q, want the pointer %q", got, pointer.ID)
	}
	if got := session.LeafID(); got != marker.ID {
		t.Errorf("leaf = %q, want the marker %q", got, marker.ID)
	}

	// The pointer is the only trace of the abandoned branch in the context.
	messages := ag.History()
	if len(messages) != 3 {
		t.Fatalf("history = %d messages", len(messages))
	}
	if messages[0].TextContent() != "first question" || messages[1].TextContent() != "first answer" {
		t.Errorf("kept branch = %q, %q", messages[0].TextContent(), messages[1].TextContent())
	}
	if !strings.Contains(messages[2].TextContent(), "[memory]") {
		t.Errorf("pointer message = %q", messages[2].TextContent())
	}
	for _, message := range messages {
		if strings.Contains(message.TextContent(), "second question") {
			t.Errorf("abandoned branch is still in context: %q", message.TextContent())
		}
	}
	// Two turns (5+6 output) plus the curation call (50).
	if got := ag.Usage().Output; got != 61 {
		t.Errorf("output usage = %d, want 61", got)
	}
}

func TestNavigateTreeCurateFailureKeepsPosition(t *testing.T) {
	ag, session, _ := twoTurnTreeAgent(t, fake.Step{
		Err: &provider.Error{Kind: provider.ErrorTransient, Message: "no curation"},
	})
	entries := messageEntries(t, session)
	before := session.PositionID()
	if _, err := ag.NavigateTree(context.Background(), entries[2].ID, true); err == nil {
		t.Fatal("expected the curation error")
	}
	if got := session.PositionID(); got != before {
		t.Errorf("position moved to %q, want %q", got, before)
	}
	for _, entry := range session.Entries() {
		if entry.Type == pi.EntryTypeCustomMessage && entry.CustomType == pi.CustomTypeBranchPointer {
			t.Errorf("a failed curation wrote a pointer: %+v", entry)
		}
	}
	if messages := ag.History(); len(messages) != 4 {
		t.Errorf("history = %d messages, want the untouched four", len(messages))
	}
}

func TestSetLabelRestoresPosition(t *testing.T) {
	ag, session, _ := twoTurnTreeAgent(t)
	entries := messageEntries(t, session)
	user1 := entries[1]
	position := session.PositionID()
	if err := ag.SetLabel(user1.ID, "  start  "); err != nil {
		t.Fatalf("SetLabel: %v", err)
	}
	if labels := session.Labels(); labels[user1.ID] != "start" {
		t.Errorf("labels = %v", labels)
	}
	if got := session.PositionID(); got != position {
		t.Errorf("position moved to %q, want %q", got, position)
	}
	tree := ag.Tree()
	if tree.LeafID != position || tree.Labels[user1.ID] != "start" {
		t.Errorf("tree = %+v", tree)
	}
	if err := ag.SetLabel(user1.ID, ""); err != nil {
		t.Fatalf("clear label: %v", err)
	}
	if _, ok := session.Labels()[user1.ID]; ok {
		t.Errorf("label survived the clear: %v", session.Labels())
	}
}

func TestNavigateTreeAlreadyThere(t *testing.T) {
	ag, session, _ := twoTurnTreeAgent(t)
	entries := messageEntries(t, session)
	current := entries[len(entries)-1]
	if _, err := ag.NavigateTree(context.Background(), current.ID, false); !errors.Is(err, ErrAlreadyThere) {
		t.Fatalf("err = %v, want ErrAlreadyThere", err)
	}
	if got := session.PositionID(); got != current.ID {
		t.Errorf("position = %q", got)
	}
}

// TestNavigateTreeToMemoryPointerKeepsLink pins that selecting a curated
// memory pointer is a position move, not a user-message edit: the editor stays
// empty and the pointer remains on the active path.
func TestNavigateTreeToMemoryPointerKeepsLink(t *testing.T) {
	reply := "<!-- topic: Kept Page -->\n<!-- gist: the kept page gist -->\n## Body\n\nkept detail\n<!-- end -->"
	ag, session, _ := twoTurnTreeAgent(t, fake.Step{Text: reply})
	entries := messageEntries(t, session)
	assistant1 := entries[2]
	if _, err := ag.NavigateTree(context.Background(), assistant1.ID, true); err != nil {
		t.Fatalf("NavigateTree curate: %v", err)
	}
	var pointer *pi.Entry
	for _, entry := range session.Entries() {
		if entry.Type == pi.EntryTypeCustomMessage && entry.CustomType == pi.CustomTypeBranchPointer {
			pointer = entry
		}
	}
	if pointer == nil {
		t.Fatal("no branch pointer")
	}
	// Move back to the branch point, then to the pointer.
	if _, err := ag.NavigateTree(context.Background(), assistant1.ID, false); err != nil {
		t.Fatalf("NavigateTree back: %v", err)
	}
	result, err := ag.NavigateTree(context.Background(), pointer.ID, false)
	if err != nil {
		t.Fatalf("NavigateTree to pointer: %v", err)
	}
	if result.EditorText != "" {
		t.Errorf("pointer filled the editor with %q", result.EditorText)
	}
	if got := session.PositionID(); got != pointer.ID {
		t.Errorf("position = %q, want the pointer %q", got, pointer.ID)
	}
	messages := ag.History()
	found := false
	for _, message := range messages {
		if strings.Contains(message.TextContent(), "[memory]") {
			found = true
		}
	}
	if !found {
		t.Errorf("pointer left the context: %+v", messages)
	}
}

// TestCompactionFirstKeptSurvivesTreeNavigation is the end-to-end regression
// for the duplicate-text bug: a compaction whose kept tail starts with a
// message that repeats later on the same branch must keep the whole tail after
// a /tree navigation, not shrink to the pointer plus one message.
func TestCompactionFirstKeptSurvivesTreeNavigation(t *testing.T) {
	dir := t.TempDir()
	contextPath := filepath.Join(dir, "context.json")
	session, err := pi.CreateSession(filepath.Join(dir, "session.jsonl"),
		pi.NewSessionHeader("dup-nav", dir, time.UnixMilli(1)))
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	defer session.Close()
	big := strings.Repeat("A", 4000)
	p := fake.New(
		fake.Step{Text: big},
		fake.Step{Text: "middle"},
		fake.Step{Text: big},
		fake.Step{Text: "<!-- topic: Dup Page -->\n<!-- gist: dup gist -->\n## Body\n\ndetail\n<!-- end -->"},
		fake.Step{Text: "after"},
	)
	ag, _ := contextAgent(t, p, dir, contextPath, func(options *Options) {
		options.SessionFile = session
		options.Compaction = ctxstore.CompactionConfig{
			Enabled:          true,
			KeepRecentTokens: 1500,
			ContextWindow:    1_000_000,
		}
	})
	if _, err := ag.Run(context.Background(), strings.Repeat("Q", 4000)); err != nil {
		t.Fatalf("Run: %v", err)
	}
	for _, prompt := range []string{"q2", "q3"} {
		if _, err := ag.Run(context.Background(), prompt); err != nil {
			t.Fatalf("Run %q: %v", prompt, err)
		}
	}
	if err := ag.CompactNow(context.Background()); err != nil {
		t.Fatalf("CompactNow: %v", err)
	}
	committed := readContextMessages(t, contextPath)
	if len(committed) != 6 {
		t.Fatalf("after compaction context = %d messages: %+v", len(committed), committed)
	}
	var compaction *pi.Entry
	for _, entry := range session.Entries() {
		if entry.Type == pi.EntryTypeCompaction {
			compaction = entry
		}
	}
	if compaction == nil {
		t.Fatal("no compaction entry")
	}
	// Advance past the compaction so navigation has a different tip to move
	// from; the next turn also proves the kept tail is still usable.
	if _, err := ag.Run(context.Background(), "q4"); err != nil {
		t.Fatalf("Run q4: %v", err)
	}
	// The first kept entry is the first big assistant reply, not its later
	// duplicate at the tail.
	if compaction.FirstKeptEntryID == "" {
		t.Fatal("firstKeptEntryId is empty")
	}
	if _, err := ag.NavigateTree(context.Background(), compaction.ID, false); err != nil {
		t.Fatalf("NavigateTree: %v", err)
	}
	after := readContextMessages(t, contextPath)
	if len(after) != 6 {
		t.Fatalf("navigation lost the kept tail: %d messages: %+v", len(after), after)
	}
	if after[0].Role != pi.RoleUser || !strings.Contains(after[0].TextContent(), "[memory]") {
		t.Errorf("context does not start with the pointer: %+v", after[0])
	}
	if after[1].TextContent() != big {
		t.Errorf("first kept message = %.20q..., want the big reply", after[1].TextContent())
	}
}

func readContextMessages(t *testing.T, path string) []pi.Message {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read context: %v", err)
	}
	parsed, err := ctxstore.Parse(data)
	if err != nil {
		t.Fatalf("parse context: %v", err)
	}
	return parsed.Messages
}

// TestNavigateTreeKeepsPositionWhenProjectionFails pins the ordering fix: a
// branch that cannot be projected (here a compaction pointing off-branch) must
// leave the session position untouched instead of writing a marker onto a
// broken position.
func TestNavigateTreeKeepsPositionWhenProjectionFails(t *testing.T) {
	ag, session, _ := twoTurnTreeAgent(t)
	// A compaction whose firstKeptEntryId is not on the branch makes
	// ProjectEntries fail for every navigation that crosses it.
	if _, err := session.AppendMessage(pi.NewUserMessage("after the compaction")); err != nil {
		t.Fatalf("AppendMessage: %v", err)
	}
	if err := session.Append(&pi.Entry{
		Type:             pi.EntryTypeCompaction,
		Summary:          "broken",
		FirstKeptEntryID: "ffffffff",
	}); err != nil {
		t.Fatalf("Append compaction: %v", err)
	}
	target, err := session.AppendMessage(pi.NewUserMessage("target"))
	if err != nil {
		t.Fatalf("AppendMessage: %v", err)
	}
	before := session.PositionID()
	if _, err := ag.NavigateTree(context.Background(), target.ID, false); err == nil {
		t.Fatal("expected the projection error")
	}
	if got := session.PositionID(); got != before {
		t.Errorf("position moved to %q, want %q", got, before)
	}
	for _, entry := range session.Entries() {
		if entry.Type == pi.EntryTypeCustom && entry.CustomType == pi.CustomTypeTreePosition {
			if leaf, _ := entry.Data["leaf"].(string); leaf == target.ID {
				t.Errorf("a failed navigation wrote a marker for %q", target.ID)
			}
		}
	}
}

// TestNavigateTreeClearsStaleUsage covers a branch that already has a
// compaction: navigating to it rebuilds the context, and usage reported before
// the compaction must be dropped while usage after it stays (Standards.md §7.3).
func TestNavigateTreeClearsStaleUsage(t *testing.T) {
	ag, session, _ := twoTurnTreeAgent(t)
	entries := messageEntries(t, session)
	assistant1, assistant2 := entries[2], entries[4]
	compaction := &pi.Entry{
		Type:             pi.EntryTypeCompaction,
		Summary:          "old work",
		FirstKeptEntryID: assistant1.ID,
		TokensBefore:     99,
	}
	if err := session.Append(compaction); err != nil {
		t.Fatalf("append compaction: %v", err)
	}
	if _, err := session.AppendMessage(pi.NewUserMessage("third question")); err != nil {
		t.Fatalf("append user: %v", err)
	}
	assistant3 := pi.NewAssistantMessage(pi.NewTextBlock("third answer"))
	assistant3.Usage = &pi.Usage{Input: 40, Output: 10, TotalTokens: 50}
	assistant3.StopReason = pi.StopReasonStop
	entry3, err := session.AppendMessage(assistant3)
	if err != nil {
		t.Fatalf("append assistant: %v", err)
	}
	// Rewind to the pre-compaction leaf, then navigate to the tip so the
	// compaction is part of the rebuilt path.
	if err := session.SetLeaf(assistant2.ID); err != nil {
		t.Fatalf("SetLeaf: %v", err)
	}
	if _, err := ag.NavigateTree(context.Background(), entry3.ID, false); err != nil {
		t.Fatalf("NavigateTree: %v", err)
	}
	messages := ag.History()
	byText := map[string]pi.Message{}
	for _, message := range messages {
		byText[message.TextContent()] = message
	}
	if tokens := usageTokens(byText["first answer"]); tokens != 0 {
		t.Errorf("pre-compaction usage = %d, want 0", tokens)
	}
	if tokens := usageTokens(byText["second answer"]); tokens != 0 {
		t.Errorf("kept-tail usage = %d, want 0", tokens)
	}
	if tokens := usageTokens(byText["third answer"]); tokens != 50 {
		t.Errorf("post-compaction usage = %d, want 50", tokens)
	}
}
