package tui

import (
	"context"
	"regexp"

	"charm.land/lipgloss/v2"

	"github.com/geekjam/ezpi/internal/pi"
	"github.com/geekjam/ezpi/internal/tui/picker"
)

var ansiPattern = regexp.MustCompile("\x1b\\[[0-9;]*[A-Za-z]")

func stripANSI(s string) string { return ansiPattern.ReplaceAllString(s, "") }

func visibleWidth(s string) int { return lipgloss.Width(s) }

// stubHost is a Host with a clipboard recorder. Only CopyText is meaningful;
// the remaining methods satisfy the interface for event-handling tests.
type stubHost struct {
	copied  string
	copyErr error

	attach       Attached
	attachErr    error
	attachCalls  int
	attachInput  string
	clipboard    string
	clipboardErr error
}

func (h *stubHost) CopyText(text string) error {
	h.copied = text
	return h.copyErr
}

// Attach implements Host with canned results for the @path expansion tests.
func (h *stubHost) Attach(text string) (Attached, error) {
	h.attachCalls++
	h.attachInput = text
	return h.attach, h.attachErr
}

// ReadClipboardImage implements Host with a canned temporary path.
func (h *stubHost) ReadClipboardImage() (string, error) {
	return h.clipboard, h.clipboardErr
}

func (h *stubHost) Meta() Meta                          { return Meta{} }
func (h *stubHost) Runner() Runner                      { return nil }
func (h *stubHost) Models() []picker.ModelEntry         { return nil }
func (h *stubHost) SaveSetting(key, value string) error { return nil }
func (h *stubHost) Sessions() ([]picker.SessionItem, error) {
	return nil, nil
}
func (h *stubHost) DeleteSession(id string) error                 { return nil }
func (h *stubHost) RenameSession(id, name string) error           { return nil }
func (h *stubHost) Export(path string) (string, error)            { return path, nil }
func (h *stubHost) EditText(text string) (string, error)          { return text, nil }
func (h *stubHost) OpenPath(path string) error                    { return nil }
func (h *stubHost) Compact(ctx context.Context) error             { return nil }
func (h *stubHost) Trust(trusted bool) error                      { return nil }
func (h *stubHost) Resources() (Resources, error)                 { return Resources{}, nil }
func (h *stubHost) SkillInstructions(name string) (string, error) { return "", nil }
func (h *stubHost) MCPTools(ctx context.Context, name string) ([]string, error) {
	return nil, nil
}
func (h *stubHost) RunShell(ctx context.Context, command string) (string, int, error) {
	return "", 0, nil
}
func (h *stubHost) Reload(opts ReloadOptions) (Runner, []pi.Message, Meta, error) {
	return nil, nil, Meta{}, nil
}
