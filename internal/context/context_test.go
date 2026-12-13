package context

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cnjam/ezpi/internal/pi"
)

func testCount(messages []pi.Message) int {
	total := 0
	for _, message := range messages {
		total += len([]rune(message.TextContent()))
	}
	return total
}

func openTestManager(t *testing.T, dir string) (*Manager, string, string) {
	t.Helper()
	path := filepath.Join(dir, "context.json")
	backup := filepath.Join(dir, "context.bak.json")
	manager, err := OpenManager(path, backup, testCount, NormalizeOptions{
		API: "anthropic-messages", Provider: "anthropic", Model: "claude-sonnet-5",
		ModelInput: []string{"text", "image"},
		Now:        time.UnixMilli(1_700_000_000_000),
	})
	if err != nil {
		t.Fatalf("OpenManager: %v", err)
	}
	return manager, path, backup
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

func TestOpenManagerCreatesMissingFile(t *testing.T) {
	dir := t.TempDir()
	manager, path, backup := openTestManager(t, dir)
	if len(manager.Current.Messages) != 0 {
		t.Errorf("messages = %d", len(manager.Current.Messages))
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

func TestManagerDetectsModelEdit(t *testing.T) {
	manager, path, _ := openTestManager(t, t.TempDir())
	if err := manager.Append(pi.NewUserMessage("original question")); err != nil {
		t.Fatalf("Append: %v", err)
	}
	// The model rewrites context.json through bash.
	edited := &Context{Version: Version, Messages: []pi.Message{pi.NewUserMessage("short")}}
	edited.Messages[0].Timestamp = 123
	data, _ := edited.Marshal()
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("write edit: %v", err)
	}
	result, err := manager.Check("before_request")
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !result.Changed || result.Failed {
		t.Fatalf("result = %+v", result)
	}
	if result.When != "before_request" || result.BeforeTokens <= result.AfterTokens {
		t.Errorf("result = %+v", result)
	}
	if result.BeforeCount != 1 || result.AfterCount != 1 {
		t.Errorf("counts = %d → %d, want 1 → 1", result.BeforeCount, result.AfterCount)
	}
	if len(manager.Current.Messages) != 1 || manager.Current.Messages[0].TextContent() != "short" {
		t.Errorf("current = %+v", manager.Current.Messages)
	}
}

func TestManagerFailedEditKeepsLastValidVersion(t *testing.T) {
	manager, path, backup := openTestManager(t, t.TempDir())
	if err := manager.Append(pi.NewUserMessage("valid")); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatalf("write broken: %v", err)
	}
	result, err := manager.Check("after_tool")
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !result.Changed || !result.Failed || result.Err == nil {
		t.Fatalf("result = %+v", result)
	}
	if len(manager.Current.Messages) != 1 || manager.Current.Messages[0].TextContent() != "valid" {
		t.Fatalf("last valid version changed: %+v", manager.Current.Messages)
	}
	if !strings.HasPrefix(result.Note, NotePrefix) || !strings.Contains(result.Note, "using the last valid version") {
		t.Errorf("note = %q", result.Note)
	}
	if result.AfterTokens <= result.BeforeTokens {
		t.Errorf("note tokens were not counted: %+v", result)
	}
	// The agent appends the note in protocol order; that saves the file.
	if err := manager.Append(pi.NewUserMessage(result.Note)); err != nil {
		t.Fatalf("Append note: %v", err)
	}
	reloaded, err := Load(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if len(reloaded.Messages) != 2 || reloaded.Messages[0].TextContent() != "valid" {
		t.Errorf("reloaded = %+v", reloaded.Messages)
	}
	// A failed edit does not overwrite the backup.
	if _, err := os.Stat(backup); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("backup should not exist after a failed edit: %v", err)
	}
}

func TestManagerSuccessfulEditWritesBackup(t *testing.T) {
	manager, path, backup := openTestManager(t, t.TempDir())
	if err := manager.Append(pi.NewUserMessage("previous")); err != nil {
		t.Fatalf("Append: %v", err)
	}
	edited := &Context{Version: Version, Messages: []pi.Message{pi.NewUserMessage("next")}}
	data, _ := edited.Marshal()
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("write edit: %v", err)
	}
	if _, err := manager.Check("before_request"); err != nil {
		t.Fatalf("Check: %v", err)
	}
	previous, err := Load(backup)
	if err != nil {
		t.Fatalf("load backup: %v", err)
	}
	if len(previous.Messages) != 1 || previous.Messages[0].TextContent() != "previous" {
		t.Errorf("backup = %+v", previous.Messages)
	}
}

func TestManagerIgnoresIdenticalRewrite(t *testing.T) {
	manager, path, _ := openTestManager(t, t.TempDir())
	if err := manager.Append(pi.NewUserMessage("stable")); err != nil {
		t.Fatalf("Append: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	// Same bytes, possibly a new timestamp on the filesystem.
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("rewrite: %v", err)
	}
	result, err := manager.Check("before_request")
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if result.Changed {
		t.Errorf("identical content reported as changed: %+v", result)
	}
}

func TestNormalizeFillsAssistantFields(t *testing.T) {
	ctx := New()
	ctx.Messages = []pi.Message{{Role: pi.RoleAssistant, Content: []pi.ContentBlock{pi.NewTextBlock("hi")}}}
	ctx.Normalize(NormalizeOptions{
		API: "openai-responses", Provider: "openai", Model: "gpt-5",
		ModelInput: []string{"text", "image"},
		Now:        time.UnixMilli(42),
	})
	message := ctx.Messages[0]
	if message.API != "openai-responses" || message.Provider != "openai" || message.Model != "gpt-5" {
		t.Errorf("metadata = %+v", message)
	}
	if message.Usage == nil || message.StopReason != pi.StopReasonStop || message.Timestamp != 42 {
		t.Errorf("normalized = %+v", message)
	}
}

func TestNormalizePrunesImages(t *testing.T) {
	ctx := New()
	message := pi.Message{Role: pi.RoleUser, Content: []pi.ContentBlock{
		pi.NewTextBlock("look:"), pi.NewImageBlock("data", "image/png"),
	}}
	ctx.Messages = []pi.Message{message}
	ctx.Normalize(NormalizeOptions{ModelInput: []string{"text"}, Now: time.UnixMilli(1)})
	if len(ctx.Messages[0].Content) != 1 || ctx.Messages[0].Content[0].Type != pi.BlockText {
		t.Errorf("content = %+v", ctx.Messages[0].Content)
	}

	onlyImage := New()
	onlyImage.Messages = []pi.Message{{Role: pi.RoleUser, Content: []pi.ContentBlock{pi.NewImageBlock("data", "image/png")}}}
	onlyImage.Normalize(NormalizeOptions{ModelInput: []string{"text"}, Now: time.UnixMilli(1)})
	if len(onlyImage.Messages[0].Content) != 1 || !strings.Contains(onlyImage.Messages[0].Content[0].Text, "omitted") {
		t.Errorf("placeholder = %+v", onlyImage.Messages[0].Content)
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
			"duplicate tool call",
			[]pi.Message{
				{Role: pi.RoleAssistant, Content: []pi.ContentBlock{
					pi.NewToolCallBlock("call_1", "bash", nil),
					pi.NewToolCallBlock("call_1", "bash", nil),
				}},
			},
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
