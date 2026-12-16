// Package context implements the model-editable context file
// (README.md §6.4, Standards.md §7): context.json is the only source of request
// history, and the model may rewrite it with the bash tool at any time.
package context

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/geekjam/ezpi/internal/pi"
)

// Version is the context.json schema version.
const Version = 1

// Context is the provider-neutral message list persisted as context.json.
type Context struct {
	Version  int
	Messages []pi.Message
}

// New returns an empty context.
func New() *Context { return &Context{Version: Version} }

// Load reads a context file. A missing file yields an empty context.
func Load(path string) (*Context, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return New(), nil
		}
		return nil, err
	}
	return Parse(data)
}

// Parse decodes a context document.
func Parse(data []byte) (*Context, error) {
	var raw struct {
		Version  int               `json:"version"`
		Messages []json.RawMessage `json:"messages"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	if raw.Version != Version {
		return nil, fmt.Errorf("unsupported context version %d", raw.Version)
	}
	ctx := &Context{Version: raw.Version}
	for i, item := range raw.Messages {
		var message pi.Message
		if err := json.Unmarshal(item, &message); err != nil {
			return nil, fmt.Errorf("message %d: %w", i, err)
		}
		ctx.Messages = append(ctx.Messages, message)
	}
	return ctx, nil
}

// Marshal renders the context as indented JSON with a trailing newline.
func (c *Context) Marshal() ([]byte, error) {
	if c.Version == 0 {
		c.Version = Version
	}
	if c.Messages == nil {
		c.Messages = []pi.Message{}
	}
	data, err := json.MarshalIndent(struct {
		Version  int          `json:"version"`
		Messages []pi.Message `json:"messages"`
	}{Version: c.Version, Messages: c.Messages}, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// Save writes the context atomically (temp file + rename in the same dir).
func (c *Context) Save(path string) error {
	data, err := c.Marshal()
	if err != nil {
		return err
	}
	return WriteFileAtomic(path, data, 0o644)
}

// Clone returns a deep copy of the context.
func (c *Context) Clone() *Context {
	clone := &Context{Version: c.Version, Messages: make([]pi.Message, len(c.Messages))}
	for i, message := range c.Messages {
		clone.Messages[i] = message.Clone()
	}
	return clone
}

// NormalizeOptions fills the assistant metadata and prunes images the model
// cannot accept (Standards.md §7.1).
type NormalizeOptions struct {
	API        string
	Provider   string
	Model      string
	ModelInput []string
	Now        time.Time
}

// Normalize completes assistant messages, drops assistant turns that carry no
// content block, and prunes images the model cannot accept (Standards.md §7.1).
// An empty assistant turn is display-only: the session JSONL keeps it, but the
// request context must satisfy the non-empty invariant.
func (c *Context) Normalize(opts NormalizeOptions) {
	if c.Version == 0 {
		c.Version = Version
	}
	if opts.Now.IsZero() {
		opts.Now = time.Now()
	}
	kept := make([]pi.Message, 0, len(c.Messages))
	for _, message := range c.Messages {
		NormalizeMessage(&message, opts)
		if message.Role == pi.RoleAssistant && len(message.Content) == 0 {
			continue
		}
		kept = append(kept, message)
	}
	c.Messages = kept
}

// NormalizeMessage applies Normalize to one message.
func NormalizeMessage(message *pi.Message, opts NormalizeOptions) {
	if opts.Now.IsZero() {
		opts.Now = time.Now()
	}
	if message.Timestamp == 0 {
		message.Timestamp = opts.Now.UnixMilli()
	}
	if message.Role == pi.RoleAssistant {
		if message.API == "" {
			message.API = opts.API
		}
		if message.Provider == "" {
			message.Provider = opts.Provider
		}
		if message.Model == "" {
			message.Model = opts.Model
		}
		if message.Usage == nil {
			message.Usage = &pi.Usage{}
		}
		if message.StopReason == "" {
			message.StopReason = pi.StopReasonStop
		}
	}
	PruneImages(message, opts.ModelInput)
}

// PruneImages removes image blocks when the model does not accept image input.
func PruneImages(message *pi.Message, input []string) {
	if acceptsImages(input) || len(message.Content) == 0 {
		return
	}
	kept := make([]pi.ContentBlock, 0, len(message.Content))
	removed := false
	for _, block := range message.Content {
		if block.Type == pi.BlockImage {
			removed = true
			continue
		}
		kept = append(kept, block)
	}
	if removed && len(kept) == 0 {
		kept = append(kept, pi.NewTextBlock("[image omitted: the model does not accept image input]"))
	}
	message.Content = kept
}

func acceptsImages(input []string) bool {
	if len(input) == 0 {
		return true
	}
	for _, modality := range input {
		if modality == "image" {
			return true
		}
	}
	return false
}

// WriteFileAtomic writes data to a temp file in the target directory and
// renames it into place.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	temp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	cleanup := func() {
		temp.Close()
		os.Remove(tempPath)
	}
	if err := temp.Chmod(perm); err != nil {
		cleanup()
		return err
	}
	if _, err := temp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := temp.Close(); err != nil {
		os.Remove(tempPath)
		return err
	}
	if err := os.Rename(tempPath, path); err != nil {
		os.Remove(tempPath)
		return err
	}
	return nil
}
