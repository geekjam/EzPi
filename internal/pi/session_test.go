package pi

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

var entryIDPattern = regexp.MustCompile(`^[0-9a-f]{8}$`)

func testTimestamp() time.Time {
	return time.Date(2026, 12, 11, 0, 43, 12, 0, time.UTC)
}

func writeSessionFile(t *testing.T, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "session.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatalf("write session: %v", err)
	}
	return path
}

func readFileLines(t *testing.T, path string) []string {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatalf("open session: %v", err)
	}
	defer file.Close()
	var lines []string
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("scan session: %v", err)
	}
	return lines
}

func TestSessionAppendReadRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "--proj--", "2026-12-11T00-43-12.000Z_id.jsonl")
	header := NewSessionHeader("session-id", `E:\proj`, testTimestamp())
	session, err := CreateSession(path, header)
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	session.now = func() time.Time { return testTimestamp().Add(time.Second) }

	user := NewUserMessage("hello")
	user.Timestamp = 1_733_234_401_000
	if _, err := session.AppendMessage(user); err != nil {
		t.Fatalf("AppendMessage user: %v", err)
	}
	assistant := NewAssistantMessage(NewTextBlock("hi"))
	assistant.API = "anthropic-messages"
	assistant.Provider = "anthropic"
	assistant.Model = "claude-sonnet-5"
	assistant.StopReason = StopReasonStop
	assistant.Usage = &Usage{Input: 1, Output: 2, TotalTokens: 3}
	assistant.Timestamp = 1_733_234_402_000
	if _, err := session.AppendMessage(assistant); err != nil {
		t.Fatalf("AppendMessage assistant: %v", err)
	}
	if err := session.SetName("demo"); err != nil {
		t.Fatalf("SetName: %v", err)
	}
	if err := session.SetModel("anthropic", "claude-sonnet-5"); err != nil {
		t.Fatalf("SetModel: %v", err)
	}
	if err := session.SetThinkingLevel("high"); err != nil {
		t.Fatalf("SetThinkingLevel: %v", err)
	}
	if err := session.Append(&Entry{
		Type: EntryTypeCustomMessage, CustomType: "ezpi", Content: []ContentBlock{NewTextBlock("note")},
		Display: boolPtr(false),
	}); err != nil {
		t.Fatalf("Append custom_message: %v", err)
	}
	if err := session.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	reopened, err := ReadSession(path)
	if err != nil {
		t.Fatalf("ReadSession: %v", err)
	}
	if reopened.Header().ID != "session-id" || reopened.Header().Cwd != `E:\proj` {
		t.Errorf("header = %+v", reopened.Header())
	}
	entries := reopened.Entries()
	if len(entries) != 6 {
		t.Fatalf("entries = %d", len(entries))
	}
	wantTypes := []string{
		EntryTypeMessage, EntryTypeMessage, EntryTypeSessionInfo,
		EntryTypeModelChange, EntryTypeThinkingLevelChange, EntryTypeCustomMessage,
	}
	for i, want := range wantTypes {
		if entries[i].Type != want {
			t.Errorf("entry %d type = %q, want %q", i, entries[i].Type, want)
		}
		if !entryIDPattern.MatchString(entries[i].ID) {
			t.Errorf("entry %d id = %q", i, entries[i].ID)
		}
	}
	if entries[1].ParentID == nil || *entries[1].ParentID != entries[0].ID {
		t.Errorf("parent link = %v, want %s", entries[1].ParentID, entries[0].ID)
	}
	if entries[0].ParentID != nil {
		t.Errorf("root parent = %v, want null", entries[0].ParentID)
	}
	if got := entries[0].Message.TextContent(); got != "hello" {
		t.Errorf("user text = %q", got)
	}
	if got := entries[5].ContentText(); got != "note" {
		t.Errorf("custom message text = %q", got)
	}
	if entries[5].Display == nil || *entries[5].Display {
		t.Errorf("custom message display = %v", entries[5].Display)
	}
	pathEntries, err := reopened.PathToLeaf()
	if err != nil {
		t.Fatalf("PathToLeaf: %v", err)
	}
	if len(pathEntries) != 6 || pathEntries[len(pathEntries)-1].ID != entries[5].ID {
		t.Errorf("path length = %d", len(pathEntries))
	}
}

func TestSessionCompactionUsageRoundTrip(t *testing.T) {
	input := `{"type":"compaction","id":"c1","parentId":null,"timestamp":"2026-12-11T00:00:00.000Z","summary":"s","firstKeptEntryId":"x","tokensBefore":10,"usage":{"input":100,"output":5,"totalTokens":105}}`
	var entry Entry
	if err := json.Unmarshal([]byte(input), &entry); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if entry.Usage == nil || entry.Usage.Input != 100 || entry.Usage.Output != 5 {
		t.Fatalf("usage = %+v", entry.Usage)
	}
	data, err := json.Marshal(entry)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if count := strings.Count(string(data), `"usage"`); count != 1 {
		t.Errorf("usage appears %d times in %s", count, data)
	}
	var reopened Entry
	if err := json.Unmarshal(data, &reopened); err != nil {
		t.Fatalf("re-unmarshal: %v", err)
	}
	if reopened.Usage == nil || reopened.Usage.TotalTokens != 105 {
		t.Errorf("reopened usage = %+v", reopened.Usage)
	}
	if _, ok := reopened.extra["usage"]; ok {
		t.Errorf("usage leaked into extras")
	}
}

func TestSessionUnknownFieldsPreserved(t *testing.T) {
	path := writeSessionFile(t,
		`{"type":"session","version":3,"id":"s1","timestamp":"2026-12-11T00:00:00.000Z","cwd":"/p","futureHeader":true}`,
		`{"type":"message","id":"a0b1c2d3","parentId":null,"timestamp":"2026-12-11T00:00:01.000Z","futureEntry":{"x":1},"message":{"role":"user","content":"hi","timestamp":1,"futureMessage":7}}`,
		`{"type":"usage","id":"b1c2d3e4","parentId":"a0b1c2d3","timestamp":"2026-12-11T00:00:02.000Z","kind":"cache_warm","provider":"anthropic","model":"m","usage":{"input":5,"output":0}}`,
	)
	session, err := ReadSession(path)
	if err != nil {
		t.Fatalf("ReadSession: %v", err)
	}
	var out strings.Builder
	if err := session.WriteJSONL(&out); err != nil {
		t.Fatalf("WriteJSONL: %v", err)
	}
	for _, needle := range []string{`"futureHeader":true`, `"futureEntry":{"x":1}`, `"futureMessage":7`, `"kind":"cache_warm"`} {
		if !strings.Contains(out.String(), needle) {
			t.Errorf("round-trip lost %s:\n%s", needle, out.String())
		}
	}
}

func TestSessionEntryIDsAreUniqueAndHex(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ids.jsonl")
	session, err := CreateSession(path, NewSessionHeader("s", "/p", testTimestamp()))
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	defer session.Close()
	seen := map[string]bool{}
	for i := 0; i < 50; i++ {
		entry, err := session.AppendMessage(NewUserMessage("m"))
		if err != nil {
			t.Fatalf("AppendMessage: %v", err)
		}
		if !entryIDPattern.MatchString(entry.ID) {
			t.Fatalf("id %q is not 8 hex characters", entry.ID)
		}
		if seen[entry.ID] {
			t.Fatalf("duplicate id %q", entry.ID)
		}
		seen[entry.ID] = true
	}
}

func TestSessionReadV1UpgradesLinearEntries(t *testing.T) {
	path := writeSessionFile(t,
		`{"type":"session","version":1,"id":"old","timestamp":"2026-12-11T00:00:00.000Z","cwd":"/p"}`,
		`{"type":"message","timestamp":"2026-12-11T00:00:01.000Z","message":{"role":"user","content":"one","timestamp":1}}`,
		`{"type":"message","timestamp":"2026-12-11T00:00:02.000Z","message":{"role":"assistant","content":[{"type":"text","text":"two"}],"stopReason":"stop","timestamp":2}}`,
	)
	session, err := ReadSession(path)
	if err != nil {
		t.Fatalf("ReadSession: %v", err)
	}
	entries := session.Entries()
	if len(entries) != 2 {
		t.Fatalf("entries = %d", len(entries))
	}
	for _, entry := range entries {
		if !entryIDPattern.MatchString(entry.ID) {
			t.Errorf("upgraded id = %q", entry.ID)
		}
	}
	if entries[0].ParentID != nil {
		t.Errorf("first parent = %v", entries[0].ParentID)
	}
	if entries[1].ParentID == nil || *entries[1].ParentID != entries[0].ID {
		t.Errorf("second parent = %v, want %s", entries[1].ParentID, entries[0].ID)
	}
}

func TestSessionOpenRewritesV2AsV3(t *testing.T) {
	path := writeSessionFile(t,
		`{"type":"session","version":2,"id":"old","timestamp":"2026-12-11T00:00:00.000Z","cwd":"/p"}`,
		`{"type":"message","id":"a0b1c2d3","parentId":null,"timestamp":"2026-12-11T00:00:01.000Z","message":{"role":"hookMessage","customType":"ext","content":"note","display":false,"timestamp":1}}`,
	)
	session, err := OpenSession(path)
	if err != nil {
		t.Fatalf("OpenSession: %v", err)
	}
	if _, err := session.AppendMessage(NewUserMessage("new")); err != nil {
		t.Fatalf("AppendMessage: %v", err)
	}
	if err := session.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	lines := readFileLines(t, path)
	var header SessionHeader
	if err := json.Unmarshal([]byte(lines[0]), &header); err != nil {
		t.Fatalf("header: %v", err)
	}
	if header.Version != 3 {
		t.Errorf("rewritten version = %d", header.Version)
	}
	if !strings.Contains(lines[1], `"role":"custom"`) {
		t.Errorf("hookMessage role was not upgraded: %s", lines[1])
	}
	if len(lines) != 3 {
		t.Errorf("lines = %d", len(lines))
	}
}

func TestSessionForkCopiesBranch(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "source.jsonl")
	source, err := CreateSession(path, NewSessionHeader("source", "/p", testTimestamp()))
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	first, _ := source.AppendMessage(NewUserMessage("one"))
	second, _ := source.AppendMessage(NewAssistantMessage(NewTextBlock("two")))
	third, _ := source.AppendMessage(NewUserMessage("three"))
	// Branch from the second entry: "three" stays on the abandoned branch.
	if err := source.Append(&Entry{Type: EntryTypeSessionInfo, ParentID: &second.ID, Name: "branched"}); err != nil {
		t.Fatalf("Append branch: %v", err)
	}
	if source.LeafID() == third.ID {
		t.Fatalf("leaf did not move to the branch")
	}
	forkPath := filepath.Join(dir, "fork.jsonl")
	fork, err := source.Fork(forkPath, second.ID, SessionHeader{ID: "fork-id", Cwd: "/p2"})
	if err != nil {
		t.Fatalf("Fork: %v", err)
	}
	if err := fork.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	source.Close()

	read, err := ReadSession(forkPath)
	if err != nil {
		t.Fatalf("ReadSession fork: %v", err)
	}
	if read.Header().ParentSession != path {
		t.Errorf("parentSession = %q", read.Header().ParentSession)
	}
	entries := read.Entries()
	if len(entries) != 2 {
		t.Fatalf("fork entries = %d", len(entries))
	}
	if entries[0].ID != first.ID || entries[1].ID != second.ID {
		t.Errorf("fork ids changed: %s %s", entries[0].ID, entries[1].ID)
	}
	if read.Header().Cwd != "/p2" {
		t.Errorf("fork cwd = %q", read.Header().Cwd)
	}
}

func TestSessionTreeBranches(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tree.jsonl")
	session, err := CreateSession(path, NewSessionHeader("s", "/p", testTimestamp()))
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	defer session.Close()
	root, _ := session.AppendMessage(NewUserMessage("root"))
	left, _ := session.AppendMessage(NewAssistantMessage(NewTextBlock("left")))
	if err := session.SetLeaf(root.ID); err != nil {
		t.Fatalf("SetLeaf: %v", err)
	}
	right, _ := session.AppendMessage(NewAssistantMessage(NewTextBlock("right")))
	if children := session.Children(root.ID); len(children) != 2 || children[0].ID != left.ID || children[1].ID != right.ID {
		t.Errorf("children = %v", children)
	}
	active, err := session.PathToLeaf()
	if err != nil {
		t.Fatalf("PathToLeaf: %v", err)
	}
	if len(active) != 2 || active[1].ID != right.ID {
		t.Errorf("active path = %v", active)
	}
}

func TestSessionDuplicateEntryID(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dup.jsonl")
	session, err := CreateSession(path, NewSessionHeader("s", "/p", testTimestamp()))
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	defer session.Close()
	if _, err := session.AppendMessage(NewUserMessage("one")); err != nil {
		t.Fatalf("AppendMessage: %v", err)
	}
	err = session.Append(&Entry{Type: EntryTypeSessionInfo, ID: session.Entries()[0].ID, Name: "dup"})
	if err == nil {
		t.Fatal("expected a duplicate id error")
	}
}

func TestSessionRejectsNewerVersion(t *testing.T) {
	path := writeSessionFile(t, `{"type":"session","version":4,"id":"future","timestamp":"2026-12-11T00:00:00.000Z","cwd":"/p"}`)
	if _, err := ReadSession(path); err == nil {
		t.Fatal("expected an error for a newer session version")
	}
}

func boolPtr(value bool) *bool { return &value }

func TestLabelEntryJSONRoundTrip(t *testing.T) {
	label := "checkpoint"
	entry := Entry{
		Type: EntryTypeLabel, ID: "aaaa0001", Timestamp: "2026-12-11T00:00:00.000Z",
		TargetID: "aaaa0000", Label: &label,
	}
	data, err := json.Marshal(entry)
	if err != nil {
		t.Fatalf("marshal label: %v", err)
	}
	var restored Entry
	if err := json.Unmarshal(data, &restored); err != nil {
		t.Fatalf("unmarshal label: %v", err)
	}
	if restored.Type != EntryTypeLabel || restored.TargetID != "aaaa0000" {
		t.Errorf("restored = %+v", restored)
	}
	if restored.Label == nil || *restored.Label != "checkpoint" {
		t.Errorf("label = %v", restored.Label)
	}

	// Clearing a label omits the field (pi's appendLabelChange with undefined).
	cleared := Entry{Type: EntryTypeLabel, ID: "aaaa0002", TargetID: "aaaa0000"}
	data, err = json.Marshal(cleared)
	if err != nil {
		t.Fatalf("marshal cleared label: %v", err)
	}
	if strings.Contains(string(data), `"label":`) {
		t.Errorf("cleared label must omit the field: %s", data)
	}
	restored = Entry{Type: EntryTypeLabel}
	if err := json.Unmarshal(data, &restored); err != nil {
		t.Fatalf("unmarshal cleared label: %v", err)
	}
	if restored.Label != nil {
		t.Errorf("cleared label = %v, want nil", *restored.Label)
	}
}

func TestSessionLabelsLastWriteWins(t *testing.T) {
	path := filepath.Join(t.TempDir(), "labels.jsonl")
	session, err := CreateSession(path, NewSessionHeader("s", "/p", testTimestamp()))
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	defer session.Close()
	first, _ := session.AppendMessage(NewUserMessage("one"))
	second, _ := session.AppendMessage(NewAssistantMessage(NewTextBlock("two")))
	if err := session.SetLabel(first.ID, "start"); err != nil {
		t.Fatalf("SetLabel first: %v", err)
	}
	if err := session.SetLabel(second.ID, "end"); err != nil {
		t.Fatalf("SetLabel second: %v", err)
	}
	if err := session.SetLabel(first.ID, "renamed"); err != nil {
		t.Fatalf("SetLabel rename: %v", err)
	}
	labels := session.Labels()
	if labels[first.ID] != "renamed" || labels[second.ID] != "end" {
		t.Errorf("labels = %v", labels)
	}
	if err := session.SetLabel(first.ID, ""); err != nil {
		t.Fatalf("SetLabel clear: %v", err)
	}
	if _, ok := session.Labels()[first.ID]; ok {
		t.Errorf("cleared label survived: %v", session.Labels())
	}
}

func TestMarkPositionRestoresLeaf(t *testing.T) {
	path := filepath.Join(t.TempDir(), "position.jsonl")
	session, err := CreateSession(path, NewSessionHeader("s", "/p", testTimestamp()))
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	root, _ := session.AppendMessage(NewUserMessage("one"))
	if _, err := session.AppendMessage(NewAssistantMessage(NewTextBlock("two"))); err != nil {
		t.Fatalf("append assistant: %v", err)
	}
	abandoned, _ := session.AppendMessage(NewUserMessage("three"))
	if err := session.MarkPosition(root.ID); err != nil {
		t.Fatalf("MarkPosition: %v", err)
	}
	if session.LeafID() == root.ID || session.LeafID() == abandoned.ID {
		t.Errorf("leaf = %q, want the marker entry", session.LeafID())
	}
	leaf := session.Leaf()
	if leaf == nil || leaf.Type != EntryTypeCustom || leaf.CustomType != CustomTypeTreePosition {
		t.Fatalf("leaf = %+v", leaf)
	}
	if leaf.ParentID == nil || *leaf.ParentID != root.ID {
		t.Errorf("marker parent = %v, want %s", leaf.ParentID, root.ID)
	}
	if got := session.PositionID(); got != root.ID {
		t.Errorf("position = %q, want %q", got, root.ID)
	}
	active, err := session.PathToLeaf()
	if err != nil {
		t.Fatalf("PathToLeaf: %v", err)
	}
	if len(active) != 2 || active[0].ID != root.ID || active[1].ID != leaf.ID {
		t.Errorf("active path = %v", active)
	}
	messages, err := BuildContext(session)
	if err != nil {
		t.Fatalf("BuildContext: %v", err)
	}
	if len(messages) != 1 || messages[0].TextContent() != "one" {
		t.Errorf("context = %+v", messages)
	}
	if err := session.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	reopened, err := ReadSession(path)
	if err != nil {
		t.Fatalf("ReadSession: %v", err)
	}
	if reopened.Leaf() == nil || reopened.Leaf().Type != EntryTypeCustom {
		t.Fatalf("reopened leaf = %+v", reopened.Leaf())
	}
	if got := reopened.PositionID(); got != root.ID {
		t.Errorf("reopened position = %q, want %q", got, root.ID)
	}
}

func TestMarkPositionEmptyAnchorsRoot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "root.jsonl")
	session, err := CreateSession(path, NewSessionHeader("s", "/p", testTimestamp()))
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	defer session.Close()
	root, _ := session.AppendMessage(NewUserMessage("one"))
	if _, err := session.AppendMessage(NewAssistantMessage(NewTextBlock("two"))); err != nil {
		t.Fatalf("append assistant: %v", err)
	}
	if err := session.MarkPosition(""); err != nil {
		t.Fatalf("MarkPosition: %v", err)
	}
	if got := session.PositionID(); got != "" {
		t.Errorf("position = %q, want empty", got)
	}
	messages, err := BuildContext(session)
	if err != nil {
		t.Fatalf("BuildContext: %v", err)
	}
	if len(messages) != 0 {
		t.Errorf("context = %+v, want empty", messages)
	}
	roots := session.Roots()
	if len(roots) != 2 || roots[0].ID != root.ID {
		t.Fatalf("roots = %v", roots)
	}
	// The next append starts a new root branch.
	fresh, err := session.AppendMessage(NewUserMessage("new root"))
	if err != nil {
		t.Fatalf("append after reset: %v", err)
	}
	// Append links an empty parentId to the current leaf, which after a reset
	// marker is the marker itself; the new branch therefore roots at "one".
	if fresh.ParentID == nil {
		t.Errorf("new branch hangs off the reset marker, got a root")
	}
}

func TestCommonAncestorAndBranchEntries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "branches.jsonl")
	session, err := CreateSession(path, NewSessionHeader("s", "/p", testTimestamp()))
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	defer session.Close()
	root, _ := session.AppendMessage(NewUserMessage("root"))
	left, _ := session.AppendMessage(NewAssistantMessage(NewTextBlock("left")))
	if err := session.SetLeaf(root.ID); err != nil {
		t.Fatalf("SetLeaf: %v", err)
	}
	right, _ := session.AppendMessage(NewAssistantMessage(NewTextBlock("right")))

	if got := session.CommonAncestor(left.ID, right.ID); got != root.ID {
		t.Errorf("common ancestor = %q, want %q", got, root.ID)
	}
	if got := session.CommonAncestor(left.ID, ""); got != "" {
		t.Errorf("common ancestor with an empty branch = %q", got)
	}
	leftBranch, err := session.BranchEntries(left.ID, right.ID)
	if err != nil {
		t.Fatalf("BranchEntries: %v", err)
	}
	if len(leftBranch) != 1 || leftBranch[0].ID != left.ID {
		t.Errorf("left branch = %v", leftBranch)
	}
	rightBranch, err := session.BranchEntries(right.ID, left.ID)
	if err != nil {
		t.Fatalf("BranchEntries: %v", err)
	}
	if len(rightBranch) != 1 || rightBranch[0].ID != right.ID {
		t.Errorf("right branch = %v", rightBranch)
	}
	// A single chain has no entries above its ancestor.
	if entries, err := session.BranchEntries(root.ID, left.ID); err != nil || len(entries) != 0 {
		t.Errorf("BranchEntries at the ancestor = %v, %v", entries, err)
	}
	if entries, err := session.BranchEntries(right.ID, ""); err != nil || len(entries) != 2 {
		t.Errorf("BranchEntries to the root = %v, %v", entries, err)
	}
	if _, err := session.BranchEntries("missing", left.ID); err == nil {
		t.Error("expected an error for an unknown source entry")
	}
	if _, err := session.BranchEntries(left.ID, "missing"); err == nil {
		t.Error("expected an error for an unknown target entry")
	}
}

func TestRootsIncludesOrphans(t *testing.T) {
	path := writeSessionFile(t,
		`{"type":"session","version":3,"id":"s","timestamp":"2026-12-11T00:00:00.000Z","cwd":"/p"}`,
		`{"type":"message","id":"aaaa0001","parentId":"ffff9999","timestamp":"2026-12-11T00:00:01.000Z","message":{"role":"user","content":"orphan","timestamp":1}}`,
		`{"type":"message","id":"aaaa0002","parentId":null,"timestamp":"2026-12-11T00:00:02.000Z","message":{"role":"user","content":"root","timestamp":2}}`,
	)
	session, err := ReadSession(path)
	if err != nil {
		t.Fatalf("ReadSession: %v", err)
	}
	roots := session.Roots()
	if len(roots) != 2 {
		t.Fatalf("roots = %d", len(roots))
	}
	if roots[0].ID != "aaaa0001" || roots[1].ID != "aaaa0002" {
		t.Errorf("roots = %q, %q", roots[0].ID, roots[1].ID)
	}
}
