package context

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/cnjam/ezpi/internal/pi"
)

// Compaction sentinel errors.
var (
	ErrNoCompactionNeeded = errors.New("context does not need compaction")
	ErrNothingToSummarize = errors.New("nothing to summarize")
	ErrNotShrinking       = errors.New("compaction did not shrink the context")
)

// CompactionConfig mirrors settings.compaction plus the model window.
type CompactionConfig struct {
	Enabled          bool
	ReserveTokens    int
	KeepRecentTokens int
	ContextWindow    int
}

// Threshold returns the token count above which compaction starts.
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

// SummaryFunc generates a summary of the given messages. It must not use
// tools (Standards.md §7.3).
type SummaryFunc func(ctx context.Context, messages []pi.Message) (string, pi.Usage, error)

// CompactionResult is the outcome of one successful compaction.
type CompactionResult struct {
	Messages     []pi.Message
	Summary      string
	TokensBefore int
	TokensAfter  int
	Usage        pi.Usage
	ArchivePath  string
}

// Compactor applies rolling summarization.
type Compactor struct {
	Config      CompactionConfig
	CountTokens func([]pi.Message) int
	Summarize   SummaryFunc
	ArchiveDir  string
	Now         func() time.Time
}

// Compact summarizes older messages, keeping the recent tail. The original
// context is archived before the summary request; a failed or non-shrinking
// result is returned as an error and must not replace the live context.
func (c *Compactor) Compact(ctx context.Context, messages []pi.Message) (*CompactionResult, error) {
	count := c.CountTokens
	if count == nil {
		count = func([]pi.Message) int { return 0 }
	}
	before := count(messages)
	cut := c.cutPoint(messages, count)
	if cut <= 0 {
		return nil, ErrNothingToSummarize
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
	summary, usage, err := c.Summarize(ctx, messages[:cut])
	if err != nil {
		return nil, err
	}
	newMessages := make([]pi.Message, 0, len(messages)-cut+1)
	summaryMessage := pi.NewUserMessage(summaryPrefix(summary))
	summaryMessage.Timestamp = now.UnixMilli()
	newMessages = append(newMessages, summaryMessage)
	for _, message := range messages[cut:] {
		newMessages = append(newMessages, message.Clone())
	}
	after := count(newMessages)
	if after >= before {
		return nil, fmt.Errorf("%w: %d -> %d tokens", ErrNotShrinking, before, after)
	}
	return &CompactionResult{
		Messages:     newMessages,
		Summary:      summary,
		TokensBefore: before,
		TokensAfter:  after,
		Usage:        usage,
		ArchivePath:  archivePath,
	}, nil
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

func summaryPrefix(summary string) string {
	return "[Summary of earlier conversation]\n\n" + summary
}

func cloneMessages(messages []pi.Message) []pi.Message {
	cloned := make([]pi.Message, len(messages))
	for i, message := range messages {
		cloned[i] = message.Clone()
	}
	return cloned
}
