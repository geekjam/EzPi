package context

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/geekjam/ezpi/internal/pi"
)

func testCount(messages []pi.Message) int {
	total := 0
	for _, message := range messages {
		total += len([]rune(message.TextContent()))
	}
	return total
}

func openTestStore(t *testing.T, dir string) (*Store, string, string) {
	t.Helper()
	path := filepath.Join(dir, "context.json")
	backup := filepath.Join(dir, "context.bak.json")
	store, err := OpenStore(path, backup, NormalizeOptions{
		API: "anthropic-messages", Provider: "anthropic", Model: "claude-sonnet-5",
		Now: time.UnixMilli(1_700_000_000_000),
	})
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	return store, path, backup
}

func TestContextRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "context.json")
	ctx := New()
	user := pi.NewUserMessage("hello")
	user.Timestamp = 1
	assistant := pi.NewAssistantMessage(pi.NewTextBlock("hi"))
	assistant.API = "anthropic-messages"
	assistant.Provider = "anthropic"
	assistant.Model = "claude-sonnet-5"
	assistant.Usage = &pi.Usage{Input: 1, Output: 2, TotalTokens: 3}
	assistant.StopReason = pi.StopReasonStop
	assistant.Timestamp = 2
	ctx.Messages = []pi.Message{user, assistant}
	if err := ctx.Save(path); err != nil {
		t.Fatalf("Save: %v", err)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded.Version != Version || len(loaded.Messages) != 2 {
		t.Fatalf("loaded = %+v", loaded)
	}
	if loaded.Messages[1].Usage.TotalTokens != 3 || loaded.Messages[1].Model != "claude-sonnet-5" {
		t.Errorf("assistant = %+v", loaded.Messages[1])
	}
}

func TestOpenStoreCreatesMissingFile(t *testing.T) {
	dir := t.TempDir()
	store, path, backup := openTestStore(t, dir)
	if len(store.Current.Messages) != 0 {
		t.Errorf("messages = %d", len(store.Current.Messages))
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("context file missing: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil || doc["version"] != float64(1) {
		t.Errorf("context file = %s", data)
	}
	if _, err := os.Stat(backup); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("backup should not exist yet: %v", err)
	}
}

func TestStoreReplaceWritesBackup(t *testing.T) {
	store, path, backup := openTestStore(t, t.TempDir())
	if err := store.Append(pi.NewUserMessage("previous")); err != nil {
		t.Fatalf("Append: %v", err)
	}
	next := &Context{Version: Version, Messages: []pi.Message{pi.NewUserMessage("next")}}
	if err := store.Replace(next); err != nil {
		t.Fatalf("Replace: %v", err)
	}
	previous, err := Load(backup)
	if err != nil {
		t.Fatalf("load backup: %v", err)
	}
	if len(previous.Messages) != 1 || previous.Messages[0].TextContent() != "previous" {
		t.Errorf("backup = %+v", previous.Messages)
	}
	current, err := Load(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if len(current.Messages) != 1 || current.Messages[0].TextContent() != "next" {
		t.Errorf("current = %+v", current.Messages)
	}
}

func TestOpenStoreDropsEmptyAssistantTurn(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "context.json")
	// A provider can end a turn without producing a block; an older build
	// stored that turn as-is, which made every later resume fail.
	stored := New()
	stored.Messages = []pi.Message{
		pi.NewUserMessage("hi"),
		pi.NewAssistantMessage(),
	}
	if err := stored.Save(path); err != nil {
		t.Fatalf("Save: %v", err)
	}
	store, err := OpenStore(path, filepath.Join(dir, "context.bak.json"), NormalizeOptions{Now: time.UnixMilli(1)})
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	if len(store.Current.Messages) != 1 || store.Current.Messages[0].Role != pi.RoleUser {
		t.Fatalf("messages = %+v", store.Current.Messages)
	}
	// The repair is persisted, so the next open reads a valid document.
	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(loaded.Messages) != 1 {
		t.Errorf("repaired file = %+v", loaded.Messages)
	}
}

func TestStoreAppendDropsEmptyAssistantTurn(t *testing.T) {
	store, _, _ := openTestStore(t, t.TempDir())
	if err := store.Append(pi.NewUserMessage("hi")); err != nil {
		t.Fatalf("Append user: %v", err)
	}
	if err := store.Append(pi.NewAssistantMessage()); err != nil {
		t.Fatalf("Append empty assistant: %v", err)
	}
	if len(store.Current.Messages) != 1 {
		t.Fatalf("messages = %+v", store.Current.Messages)
	}
	if err := store.Append(pi.NewAssistantMessage(pi.NewTextBlock("hi"))); err != nil {
		t.Fatalf("Append assistant: %v", err)
	}
	if len(store.Current.Messages) != 2 {
		t.Errorf("messages = %+v", store.Current.Messages)
	}
}

func TestStoreReplaceRejectsInvalidContext(t *testing.T) {
	store, _, backup := openTestStore(t, t.TempDir())
	if err := store.Append(pi.NewUserMessage("keep")); err != nil {
		t.Fatalf("Append: %v", err)
	}
	broken := &Context{Version: Version, Messages: []pi.Message{
		{Role: pi.RoleToolResult, ToolCallID: "missing"},
	}}
	if err := store.Replace(broken); err == nil {
		t.Fatal("Replace accepted an invalid context")
	}
	if len(store.Current.Messages) != 1 || store.Current.Messages[0].TextContent() != "keep" {
		t.Errorf("live context changed: %+v", store.Current.Messages)
	}
	if _, err := os.Stat(backup); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("backup should not exist after a rejected replace: %v", err)
	}
}

func TestStoreIgnoresExternalRewrite(t *testing.T) {
	store, path, _ := openTestStore(t, t.TempDir())
	if err := store.Append(pi.NewUserMessage("stable")); err != nil {
		t.Fatalf("Append: %v", err)
	}
	// The framework is the only writer: an outside rewrite is overwritten by
	// the next save instead of being picked up.
	if err := os.WriteFile(path, []byte(`{"version":1,"messages":[]}`), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := store.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}
	reloaded, err := Load(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if len(reloaded.Messages) != 1 || reloaded.Messages[0].TextContent() != "stable" {
		t.Errorf("reloaded = %+v", reloaded.Messages)
	}
}

func TestNormalizeFillsAssistantFields(t *testing.T) {
	ctx := New()
	ctx.Messages = []pi.Message{{Role: pi.RoleAssistant, Content: []pi.ContentBlock{pi.NewTextBlock("hi")}}}
	ctx.Normalize(NormalizeOptions{
		API: "openai-responses", Provider: "openai", Model: "gpt-5",
		Now: time.UnixMilli(42),
	})
	message := ctx.Messages[0]
	if message.API != "openai-responses" || message.Provider != "openai" || message.Model != "gpt-5" {
		t.Errorf("metadata = %+v", message)
	}
	if message.Usage == nil || message.StopReason != pi.StopReasonStop || message.Timestamp != 42 {
		t.Errorf("normalized = %+v", message)
	}
}

// TestNormalizeKeepsImages pins the storage rule (task 041): context.json
// keeps image blocks for every model. A model without image input gets
// placeholders at the request boundary instead (pi.SanitizeImages), so a
// switch back to a vision model restores the images.
func TestNormalizeKeepsImages(t *testing.T) {
	ctx := New()
	message := pi.Message{Role: pi.RoleUser, Content: []pi.ContentBlock{
		pi.NewTextBlock("look:"), pi.NewImageBlock("aGk=", "image/png"),
	}}
	ctx.Messages = []pi.Message{message}
	ctx.Normalize(NormalizeOptions{Now: time.UnixMilli(1)})
	content := ctx.Messages[0].Content
	if len(content) != 2 || content[1].Type != pi.BlockImage || content[1].Data != "aGk=" {
		t.Errorf("content = %+v", content)
	}
	for _, block := range content {
		if block.Type == pi.BlockText && strings.Contains(block.Text, "omitted") {
			t.Errorf("storage placeholder appeared: %+v", content)
		}
	}

	onlyImage := New()
	onlyImage.Messages = []pi.Message{{Role: pi.RoleUser, Content: []pi.ContentBlock{pi.NewImageBlock("aGk=", "image/png")}}}
	onlyImage.Normalize(NormalizeOptions{Now: time.UnixMilli(1)})
	if len(onlyImage.Messages[0].Content) != 1 || onlyImage.Messages[0].Content[0].Type != pi.BlockImage {
		t.Errorf("image-only message = %+v", onlyImage.Messages[0].Content)
	}
}

// TestImageMessageRoundTrip checks that an image-only message survives the
// context.json round trip: the block keeps its base64 payload and MIME type.
func TestImageMessageRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "context.json")
	ctx := New()
	ctx.Messages = []pi.Message{{Role: pi.RoleUser, Content: []pi.ContentBlock{
		pi.NewImageBlock("aGk=", "image/png"),
	}, Timestamp: 1}}
	if err := ctx.Save(path); err != nil {
		t.Fatalf("Save: %v", err)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	block := loaded.Messages[0].Content[0]
	if block.Type != pi.BlockImage || block.Data != "aGk=" || block.MimeType != "image/png" {
		t.Errorf("block = %+v", block)
	}
}

func TestValidateRejectsBadContexts(t *testing.T) {
	cases := []struct {
		name     string
		messages []pi.Message
	}{
		{"bad role", []pi.Message{{Role: "system", Content: []pi.ContentBlock{pi.NewTextBlock("x")}}}},
		{"empty assistant", []pi.Message{{Role: pi.RoleAssistant, Content: nil}}},
		{
			"tool result without a call and without an id",
			[]pi.Message{{Role: pi.RoleToolResult, Content: []pi.ContentBlock{pi.NewTextBlock("x")}}},
		},
		{
			"unmatched tool result",
			[]pi.Message{{Role: pi.RoleToolResult, ToolCallID: "call_9", Content: []pi.ContentBlock{pi.NewTextBlock("x")}}},
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			ctx := &Context{Version: Version, Messages: test.messages}
			if err := ctx.Validate(); err == nil {
				t.Fatal("expected a validation error")
			}
		})
	}
}

// TestValidateAcceptsDuplicateAndEmptyToolCallIDs pins that the load-time
// check is structural only: a proxy may hand out the same tool call id twice
// (content-hash derived ids) or no id at all, and the request boundary repairs
// it (task 031).
func TestValidateAcceptsDuplicateAndEmptyToolCallIDs(t *testing.T) {
	cases := []struct {
		name     string
		messages []pi.Message
	}{
		{
			"duplicate tool call ids",
			[]pi.Message{
				{Role: pi.RoleAssistant, Content: []pi.ContentBlock{
					pi.NewToolCallBlock("call_1", "bash", nil),
					pi.NewToolCallBlock("call_1", "bash", nil),
				}},
				{Role: pi.RoleToolResult, ToolCallID: "call_1", Content: []pi.ContentBlock{pi.NewTextBlock("ok")}},
				{Role: pi.RoleToolResult, ToolCallID: "call_1", Content: []pi.ContentBlock{pi.NewTextBlock("ok")}},
			},
		},
		{
			"tool call without id",
			[]pi.Message{
				{Role: pi.RoleAssistant, Content: []pi.ContentBlock{pi.NewToolCallBlock("", "bash", nil)}},
				{Role: pi.RoleToolResult, Content: []pi.ContentBlock{pi.NewTextBlock("ok")}},
			},
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			ctx := &Context{Version: Version, Messages: test.messages}
			if err := ctx.Validate(); err != nil {
				t.Fatalf("Validate: %v", err)
			}
		})
	}
}

// TestOpenStoreKeepsDuplicateToolCallIDs resumes the shape that broke the
// session in the test111 workspace: the same tool call id twice. Opening it
// must succeed and must not rewrite the file.
func TestOpenStoreKeepsDuplicateToolCallIDs(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "context.json")
	stored := New()
	call := func() pi.Message {
		message := pi.NewAssistantMessage(pi.NewToolCallBlock("call_0_aad84d7bf4c53dbb", "bash",
			map[string]any{"command": "true"}))
		message.StopReason = pi.StopReasonToolUse
		return message
	}
	result := pi.NewToolResultMessage("call_0_aad84d7bf4c53dbb", "bash", "ok", false)
	stored.Messages = []pi.Message{
		pi.NewUserMessage("first"), call(), result,
		pi.NewUserMessage("again"), call(), result,
	}
	if err := stored.Save(path); err != nil {
		t.Fatalf("Save: %v", err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	store, err := OpenStore(path, filepath.Join(dir, "context.bak.json"), NormalizeOptions{Now: time.UnixMilli(1)})
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	if len(store.Current.Messages) != 6 {
		t.Fatalf("messages = %d, want 6", len(store.Current.Messages))
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(before) != string(after) {
		t.Errorf("OpenStore rewrote a context with duplicate ids")
	}
}

func TestValidateAcceptsValidContext(t *testing.T) {
	ctx := &Context{Version: Version, Messages: []pi.Message{
		NewAssistantWithToolCall(),
		{Role: pi.RoleToolResult, ToolCallID: "call_1", Content: []pi.ContentBlock{pi.NewTextBlock("ok")}},
	}}
	if err := ctx.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
}

func NewAssistantWithToolCall() pi.Message {
	message := pi.NewAssistantMessage(pi.NewToolCallBlock("call_1", "bash", map[string]any{"command": "ls"}))
	message.StopReason = pi.StopReasonToolUse
	return message
}
