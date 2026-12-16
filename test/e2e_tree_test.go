package test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/geekjam/ezpi/internal/agent"
	ctxstore "github.com/geekjam/ezpi/internal/context"
	"github.com/geekjam/ezpi/internal/log"
	"github.com/geekjam/ezpi/internal/pi"
	"github.com/geekjam/ezpi/internal/provider"
	"github.com/geekjam/ezpi/internal/provider/fake"
	"github.com/geekjam/ezpi/internal/tool"
)

// treeE2EAgent runs a two-turn fake-provider session and returns the agent,
// session, and state directory. Extra steps feed later calls (curation).
func treeE2EAgent(t *testing.T, extra ...fake.Step) (*agent.Agent, *pi.Session, string) {
	t.Helper()
	dir := t.TempDir()
	session, err := pi.CreateSession(filepath.Join(dir, "session.jsonl"),
		pi.NewSessionHeader("e2e-tree", dir, time.UnixMilli(1_700_000_000_000)))
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	t.Cleanup(func() { session.Close() })
	journal, err := log.OpenJournal(filepath.Join(dir, "journal.jsonl"))
	if err != nil {
		t.Fatalf("OpenJournal: %v", err)
	}
	steps := []fake.Step{{Text: "first answer"}, {Text: "second answer"}}
	steps = append(steps, extra...)
	ag, err := agent.New(agent.Options{
		Provider: fake.New(steps...),
		Tools:    tool.NewRegistry(),
		Model:    provider.Model{ID: "fake-model", API: "fake", MaxTokens: 4096},
		Session: agent.SessionInfo{
			Schema: 1, ID: "e2e-tree", Path: filepath.Join(dir, "session.jsonl"), Version: 3,
		},
		SessionFile:       session,
		Journal:           journal,
		ContextPath:       filepath.Join(dir, "context.json"),
		ContextBackupPath: filepath.Join(dir, "context.bak.json"),
		ArchiveDir:        filepath.Join(dir, "outputs"),
		MemoryDir:         filepath.Join(dir, "memory"),
		Retry:             agent.RetryPolicy{Enabled: false},
	})
	if err != nil {
		t.Fatalf("agent.New: %v", err)
	}
	for _, prompt := range []string{"first question", "second question"} {
		if _, err := ag.Run(context.Background(), prompt); err != nil {
			t.Fatalf("Run %q: %v", prompt, err)
		}
	}
	return ag, session, dir
}

func treeMessageEntries(t *testing.T, session *pi.Session) []*pi.Entry {
	t.Helper()
	var entries []*pi.Entry
	for _, entry := range session.Entries() {
		if entry.Type == pi.EntryTypeMessage {
			entries = append(entries, entry)
		}
	}
	return entries
}

func TestE2ETreeNavigationRebuildsContext(t *testing.T) {
	ag, session, dir := treeE2EAgent(t)
	entries := treeMessageEntries(t, session)
	if len(entries) != 5 { // system, user1, assistant1, user2, assistant2
		t.Fatalf("message entries = %d", len(entries))
	}
	assistant1 := entries[2]
	if _, err := ag.NavigateTree(context.Background(), assistant1.ID, false); err != nil {
		t.Fatalf("NavigateTree: %v", err)
	}

	// The JSONL tail is the internal position marker, parented to the target.
	all := session.Entries()
	marker := all[len(all)-1]
	if marker.Type != pi.EntryTypeCustom || marker.CustomType != pi.CustomTypeTreePosition {
		t.Fatalf("tail entry = %+v", marker)
	}
	if marker.ParentID == nil || *marker.ParentID != assistant1.ID {
		t.Errorf("marker parent = %v, want %s", marker.ParentID, assistant1.ID)
	}
	if leaf, _ := marker.Data["leaf"].(string); leaf != assistant1.ID {
		t.Errorf("marker leaf = %v", marker.Data["leaf"])
	}
	// No curation means no memory page and no pointer.
	if _, err := os.Stat(filepath.Join(dir, "memory")); !os.IsNotExist(err) {
		t.Errorf("curate=false wrote a memory directory: %v", err)
	}

	// context.json holds exactly the target branch.
	data, err := os.ReadFile(filepath.Join(dir, "context.json"))
	if err != nil {
		t.Fatalf("read context: %v", err)
	}
	onDisk, err := ctxstore.Parse(data)
	if err != nil {
		t.Fatalf("parse context: %v", err)
	}
	if len(onDisk.Messages) != 2 {
		t.Fatalf("context.json = %d messages: %s", len(onDisk.Messages), data)
	}
	if onDisk.Messages[0].TextContent() != "first question" || onDisk.Messages[1].TextContent() != "first answer" {
		t.Errorf("context.json = %q, %q", onDisk.Messages[0].TextContent(), onDisk.Messages[1].TextContent())
	}

	// Reopening the session restores the navigated position.
	reopened, err := pi.ReadSession(session.FilePath())
	if err != nil {
		t.Fatalf("ReadSession: %v", err)
	}
	if got := reopened.PositionID(); got != assistant1.ID {
		t.Errorf("reopened position = %q, want %q", got, assistant1.ID)
	}
	if messages := ag.History(); len(messages) != 2 {
		t.Errorf("agent history = %d messages", len(messages))
	}
}

func TestE2ETreeNavigationCuratesBranch(t *testing.T) {
	reply := "<!-- topic: First Exchange -->\n<!-- gist: the first exchange -->\n## Body\n\nverbatim first exchange detail\n<!-- end -->"
	ag, session, dir := treeE2EAgent(t, fake.Step{
		Text:  reply,
		Usage: &pi.Usage{Input: 500, Output: 50, TotalTokens: 550},
	})
	entries := treeMessageEntries(t, session)
	assistant1 := entries[2]
	result, err := ag.NavigateTree(context.Background(), assistant1.ID, true)
	if err != nil {
		t.Fatalf("NavigateTree: %v", err)
	}
	if !result.Curated || filepath.Base(result.Page) != "first-exchange.md" {
		t.Fatalf("result = %+v", result)
	}
	page, err := os.ReadFile(filepath.Join(dir, "memory", "first-exchange.md"))
	if err != nil {
		t.Fatalf("memory page: %v", err)
	}
	if !strings.Contains(string(page), "verbatim first exchange detail") {
		t.Errorf("page = %s", page)
	}
	index, err := os.ReadFile(filepath.Join(dir, "memory", ctxstore.IndexName))
	if err != nil {
		t.Fatalf("memory index: %v", err)
	}
	if !strings.Contains(string(index), "[first-exchange](first-exchange.md)") {
		t.Errorf("index = %s", index)
	}
	archives, err := filepath.Glob(filepath.Join(dir, "outputs", "memory-archive-*.json"))
	if err != nil || len(archives) != 1 {
		t.Errorf("archives = %v, %v", archives, err)
	}

	// The pointer custom_message is on the active path and the marker hangs off it.
	var pointer *pi.Entry
	for _, entry := range session.Entries() {
		if entry.Type == pi.EntryTypeCustomMessage && entry.CustomType == pi.CustomTypeBranchPointer {
			pointer = entry
		}
	}
	if pointer == nil {
		t.Fatal("no branch pointer entry")
	}
	if pointer.Display == nil || *pointer.Display {
		t.Errorf("pointer display = %v, want false", pointer.Display)
	}
	all := session.Entries()
	marker := all[len(all)-1]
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

	// context.json keeps the target branch plus the pointer, not the branch left behind.
	data, err := os.ReadFile(filepath.Join(dir, "context.json"))
	if err != nil {
		t.Fatalf("read context: %v", err)
	}
	text := string(data)
	if !strings.Contains(text, "[memory]") || !strings.Contains(text, "first-exchange.md") {
		t.Errorf("context.json has no pointer: %s", text)
	}
	if strings.Contains(text, "second question") {
		t.Errorf("abandoned branch is still in context.json: %s", text)
	}
	if messages := ag.History(); len(messages) != 3 {
		t.Errorf("history = %d messages, want the branch plus the pointer", len(messages))
	}
	// The curation usage joined the session totals.
	if got := ag.Usage().Output; got != 50 {
		t.Errorf("output usage = %d, want the 50 curation tokens (curation only in this fresh agent)", got)
	}

	journal, err := os.ReadFile(filepath.Join(dir, "journal.jsonl"))
	if err != nil {
		t.Fatalf("journal: %v", err)
	}
	if !strings.Contains(string(journal), `"kind":"tree"`) {
		t.Errorf("journal has no tree line:\n%s", journal)
	}
}

func TestE2ETreeNavigationUnknownTarget(t *testing.T) {
	ag, _, _ := treeE2EAgent(t)
	if _, err := ag.NavigateTree(context.Background(), "ffffffff", false); err == nil {
		t.Fatal("expected an error for an unknown target")
	}
}
