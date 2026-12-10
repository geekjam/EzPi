package pi

import (
	"path/filepath"
	"strings"
	"testing"
)

func newContextSession(t *testing.T) *Session {
	t.Helper()
	path := filepath.Join(t.TempDir(), "context.jsonl")
	session, err := CreateSession(path, NewSessionHeader("s", "/p", testTimestamp()))
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	return session
}

func appendText(t *testing.T, session *Session, role, text string) *Entry {
	t.Helper()
	message := Message{Role: role, Content: []ContentBlock{NewTextBlock(text)}}
	entry, err := session.AppendMessage(message)
	if err != nil {
		t.Fatalf("AppendMessage: %v", err)
	}
	return entry
}

func TestBuildContextPlain(t *testing.T) {
	session := newContextSession(t)
	defer session.Close()
	system, err := session.AppendMessage(NewSystemMessage(map[string]string{"preamble": "sys"}, nil))
	if err != nil {
		t.Fatalf("system: %v", err)
	}
	_ = system
	appendText(t, session, RoleUser, "one")
	appendText(t, session, RoleAssistant, "two")

	messages, err := BuildContext(session)
	if err != nil {
		t.Fatalf("BuildContext: %v", err)
	}
	if len(messages) != 2 {
		t.Fatalf("messages = %d", len(messages))
	}
	if messages[0].Role != RoleUser || messages[0].TextContent() != "one" {
		t.Errorf("message 0 = %+v", messages[0])
	}
	if messages[1].Role != RoleAssistant || messages[1].TextContent() != "two" {
		t.Errorf("message 1 = %+v", messages[1])
	}
}

func TestBuildContextCompaction(t *testing.T) {
	session := newContextSession(t)
	defer session.Close()
	appendText(t, session, RoleUser, "old question")
	appendText(t, session, RoleAssistant, "old answer")
	keptUser := appendText(t, session, RoleUser, "kept question")
	appendText(t, session, RoleAssistant, "kept answer")
	if err := session.Append(&Entry{
		Type: EntryTypeCompaction, Summary: "the old part",
		FirstKeptEntryID: keptUser.ID, TokensBefore: 5000,
	}); err != nil {
		t.Fatalf("compaction: %v", err)
	}
	appendText(t, session, RoleUser, "after")

	messages, err := BuildContext(session)
	if err != nil {
		t.Fatalf("BuildContext: %v", err)
	}
	var texts []string
	for _, message := range messages {
		texts = append(texts, message.TextContent())
	}
	want := []string{
		compactionSummaryPrefix + "the old part",
		"kept question",
		"kept answer",
		"after",
	}
	if len(texts) != len(want) {
		t.Fatalf("texts = %q", texts)
	}
	for i := range want {
		if texts[i] != want[i] {
			t.Errorf("text %d = %q, want %q", i, texts[i], want[i])
		}
	}
}

func TestBuildContextCompactionRetainNone(t *testing.T) {
	session := newContextSession(t)
	defer session.Close()
	appendText(t, session, RoleUser, "old")
	compaction := &Entry{Type: EntryTypeCompaction, Summary: "only summary"}
	if err := session.Append(compaction); err != nil {
		t.Fatalf("compaction: %v", err)
	}
	compaction.FirstKeptEntryID = compaction.ID
	appendText(t, session, RoleUser, "new")

	messages, err := BuildContext(session)
	if err != nil {
		t.Fatalf("BuildContext: %v", err)
	}
	if len(messages) != 2 {
		t.Fatalf("messages = %d", len(messages))
	}
	if !strings.Contains(messages[0].TextContent(), "only summary") || messages[1].TextContent() != "new" {
		t.Errorf("messages = %+v", messages)
	}
}

func TestBuildContextRejectsDanglingKeptEntry(t *testing.T) {
	session := newContextSession(t)
	defer session.Close()
	appendText(t, session, RoleUser, "old")
	if err := session.Append(&Entry{
		Type: EntryTypeCompaction, Summary: "s", FirstKeptEntryID: "deadbeef",
	}); err != nil {
		t.Fatalf("compaction: %v", err)
	}
	if _, err := BuildContext(session); err == nil {
		t.Fatal("expected an error for a dangling firstKeptEntryId")
	}
}

func TestBuildContextBranchSelection(t *testing.T) {
	session := newContextSession(t)
	defer session.Close()
	root := appendText(t, session, RoleUser, "root")
	left := appendText(t, session, RoleAssistant, "left")
	if err := session.SetLeaf(root.ID); err != nil {
		t.Fatalf("SetLeaf: %v", err)
	}
	right := appendText(t, session, RoleAssistant, "right")
	if err := session.SetLeaf(left.ID); err != nil {
		t.Fatalf("SetLeaf: %v", err)
	}
	_ = right

	messages, err := BuildContext(session)
	if err != nil {
		t.Fatalf("BuildContext: %v", err)
	}
	if len(messages) != 2 || messages[1].TextContent() != "left" {
		t.Errorf("messages = %+v", messages)
	}
}

func TestBuildContextCustomMessageBecomesUser(t *testing.T) {
	session := newContextSession(t)
	defer session.Close()
	appendText(t, session, RoleUser, "prompt")
	if err := session.Append(&Entry{
		Type: EntryTypeCustomMessage, CustomType: "ezpi",
		Content: []ContentBlock{NewTextBlock("[ezpi] context failed")},
		Display: boolPtr(false),
	}); err != nil {
		t.Fatalf("custom message: %v", err)
	}
	messages, err := BuildContext(session)
	if err != nil {
		t.Fatalf("BuildContext: %v", err)
	}
	if len(messages) != 2 || messages[1].Role != RoleUser || messages[1].TextContent() != "[ezpi] context failed" {
		t.Errorf("messages = %+v", messages)
	}
}
