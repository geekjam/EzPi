package context

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/cnjam/ezpi/internal/pi"
)

// Memory curation sentinel errors.
var (
	ErrNoCompactionNeeded = errors.New("context does not need curation")
	ErrNothingToCurate    = errors.New("nothing to curate")
	ErrNotShrinking       = errors.New("curation did not shrink the context")
)

// CompactionConfig mirrors settings.compaction plus the model window.
type CompactionConfig struct {
	Enabled          bool
	ReserveTokens    int
	KeepRecentTokens int
	ContextWindow    int
}

// Threshold returns the token count above which curation starts.
func (c CompactionConfig) Threshold() int {
	if c.ContextWindow <= 0 {
		return 0
	}
	threshold := c.ContextWindow - c.ReserveTokens
	if threshold < 0 {
		return 0
	}
	return threshold
}

// Needed reports whether tokens exceed the configured threshold.
func (c CompactionConfig) Needed(tokens int) bool {
	if c.ContextWindow <= 0 {
		return false
	}
	return tokens > c.Threshold()
}

// CurateFunc writes a memory page for the given messages. It must not use
// tools (Standards.md §7.3).
type CurateFunc func(ctx context.Context, messages []pi.Message) (Curation, pi.Usage, error)

// CompactionResult is the outcome of one successful curation.
type CompactionResult struct {
	Messages     []pi.Message
	Curation     Curation
	PagePath     string
	Pointer      string
	TokensBefore int
	TokensAfter  int
	Usage        pi.Usage
	ArchivePath  string
}

// Compactor turns older messages into a memory page, keeping the recent tail.
// The original context is archived before the curation request; a failed or
// non-shrinking result is returned as an error and must not replace the live
// context.
type Compactor struct {
	Config      CompactionConfig
	CountTokens func([]pi.Message) int
	Curate      CurateFunc
	ArchiveDir  string
	MemoryDir   string
	Now         func() time.Time
}

// Compact curates messages[:cut] into a memory page and replaces them with a
// pointer message.
func (c *Compactor) Compact(ctx context.Context, messages []pi.Message) (*CompactionResult, error) {
	count := c.CountTokens
	if count == nil {
		count = func([]pi.Message) int { return 0 }
	}
	before := count(messages)
	cut := c.cutPoint(messages, count)
	if cut <= 0 {
		return nil, ErrNothingToCurate
	}
	now := time.Now()
	if c.Now != nil {
		now = c.Now()
	}
	archived := &Context{Version: Version, Messages: cloneMessages(messages)}
	archivePath, err := ArchiveContext(c.ArchiveDir, now, archived)
	if err != nil {
		return nil, fmt.Errorf("archive context: %w", err)
	}
	curation, usage, err := c.Curate(ctx, messages[:cut])
	if err != nil {
		return nil, err
	}
	name, err := resolveTopic(c.MemoryDir, curation.Topic)
	if err != nil {
		return nil, fmt.Errorf("curate: %w", err)
	}
	pointer := buildPointer(curation.Topic, count(messages[:cut]), name, curation.Gist)
	head := pi.NewUserMessage(pointer)
	head.Timestamp = now.UnixMilli()
	newMessages := make([]pi.Message, 0, len(messages)-cut+1)
	newMessages = append(newMessages, head)
	for _, message := range messages[cut:] {
		newMessages = append(newMessages, message.Clone())
	}
	after := count(newMessages)
	if after >= before {
		return nil, fmt.Errorf("%w: %d -> %d tokens", ErrNotShrinking, before, after)
	}
	// Only persist the page once the replacement is known to shrink the
	// context, so a rejected curation leaves no orphan file behind.
	pagePath, err := c.writeMemory(name, curation, now, archivePath, len(messages[:cut]))
	if err != nil {
		return nil, err
	}
	return &CompactionResult{
		Messages:     newMessages,
		Curation:     curation,
		PagePath:     pagePath,
		Pointer:      pointer,
		TokensBefore: before,
		TokensAfter:  after,
		Usage:        usage,
		ArchivePath:  archivePath,
	}, nil
}

// writeMemory persists the curation as a memory page and adds its index row.
func (c *Compactor) writeMemory(name string, curation Curation, now time.Time, archivePath string, offloaded int) (string, error) {
	if c.MemoryDir == "" {
		return "", errors.New("curate: memory directory is not configured")
	}
	scope := fmt.Sprintf("%d messages", offloaded)
	meta := PageMeta{Scope: scope, Archived: filepath.Base(archivePath), Now: now}
	pagePath, err := writePage(c.MemoryDir, name, curation, meta)
	if err != nil {
		return "", fmt.Errorf("curate: %w", err)
	}
	// The page is the source of truth: a failed index append only costs a
	// lookup, and RebuildIndex can repair it.
	_ = appendIndex(c.MemoryDir, indexRow{Name: strings.TrimSuffix(name, ".md"), Scope: scope, Gist: curation.Gist})
	return pagePath, nil
}

// cutPoint walks backwards until keepRecentTokens is reached and returns the
// first index of the kept tail. Tool results are never separated from their
// tool call.
func (c *Compactor) cutPoint(messages []pi.Message, count func([]pi.Message) int) int {
	keep := c.Config.KeepRecentTokens
	if keep <= 0 {
		// Matches the 256k-window default in internal/config (README.md §4.3).
		keep = 40000
	}
	tokens := 0
	cut := len(messages)
	for i := len(messages) - 1; i >= 0; i-- {
		tokens += count(messages[i : i+1])
		cut = i
		if tokens >= keep {
			break
		}
	}
	if cut <= 0 {
		return 0
	}
	for cut < len(messages)-1 && messages[cut].Role == pi.RoleToolResult {
		cut++
	}
	return cut
}

func cloneMessages(messages []pi.Message) []pi.Message {
	cloned := make([]pi.Message, len(messages))
	for i, message := range messages {
		cloned[i] = message.Clone()
	}
	return cloned
}
