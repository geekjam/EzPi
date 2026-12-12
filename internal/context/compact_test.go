package context

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cnjam/ezpi/internal/pi"
)

func compactMessages() []pi.Message {
	return []pi.Message{
		pi.NewUserMessage(strings.Repeat("a", 400)),
		pi.NewAssistantMessage(pi.NewTextBlock(strings.Repeat("b", 400))),
		pi.NewUserMessage(strings.Repeat("c", 400)),
		pi.NewAssistantMessage(pi.NewTextBlock(strings.Repeat("d", 400))),
		pi.NewUserMessage("recent"),
	}
}

func TestCompactionConfigThreshold(t *testing.T) {
	config := CompactionConfig{ContextWindow: 1000, ReserveTokens: 100}
	if config.Threshold() != 900 {
		t.Errorf("threshold = %d", config.Threshold())
	}
	if config.Needed(900) {
		t.Errorf("900 tokens should not need compaction")
	}
	if !config.Needed(901) {
		t.Errorf("901 tokens should need compaction")
	}
	if (CompactionConfig{}).Needed(1_000_000) {
		t.Errorf("no window should never need compaction")
	}
}

func TestCompactKeepsRecentTailAndArchives(t *testing.T) {
	dir := t.TempDir()
	messages := compactMessages()
	compactor := &Compactor{
		Config:      CompactionConfig{KeepRecentTokens: 450, ContextWindow: 1000, ReserveTokens: 100},
		CountTokens: testCount,
		ArchiveDir:  filepath.Join(dir, "outputs"),
		Now:         func() time.Time { return time.Date(2026, 12, 11, 3, 0, 0, 0, time.UTC) },
		Summarize: func(_ context.Context, messages []pi.Message) (string, pi.Usage, error) {
			if len(messages) == 0 {
				t.Fatal("summary received no messages")
			}
			return "the older messages said a lot", pi.Usage{Input: 10, Output: 5}, nil
		},
	}
	result, err := compactor.Compact(context.Background(), messages)
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	if result.TokensAfter >= result.TokensBefore {
		t.Errorf("tokens = %d -> %d", result.TokensBefore, result.TokensAfter)
	}
	if len(result.Messages) < 2 {
		t.Fatalf("messages = %d", len(result.Messages))
	}
	if !strings.Contains(result.Messages[0].TextContent(), "older messages") {
		t.Errorf("summary = %q", result.Messages[0].TextContent())
	}
	last := result.Messages[len(result.Messages)-1]
	if last.TextContent() != "recent" {
		t.Errorf("kept tail = %q", last.TextContent())
	}
	data, err := os.ReadFile(result.ArchivePath)
	if err != nil {
		t.Fatalf("archive: %v", err)
	}
	archived, err := Parse(data)
	if err != nil {
		t.Fatalf("parse archive: %v", err)
	}
	if len(archived.Messages) != len(messages) {
		t.Errorf("archived messages = %d", len(archived.Messages))
	}
}

func TestCompactNeverCutsAtToolResult(t *testing.T) {
	messages := []pi.Message{
		pi.NewUserMessage(strings.Repeat("x", 400)),
		pi.NewAssistantMessage(pi.NewToolCallBlock("call_1", "bash", nil)),
		pi.NewToolResultMessage("call_1", "bash", strings.Repeat("y", 400), false),
		pi.NewAssistantMessage(pi.NewTextBlock(strings.Repeat("z", 400))),
	}
	compactor := &Compactor{
		Config:      CompactionConfig{KeepRecentTokens: 450},
		CountTokens: testCount,
		ArchiveDir:  t.TempDir(),
		Summarize: func(context.Context, []pi.Message) (string, pi.Usage, error) {
			return "summary", pi.Usage{}, nil
		},
	}
	result, err := compactor.Compact(context.Background(), messages)
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	if result.Messages[1].Role == pi.RoleToolResult {
		t.Errorf("kept tail starts with a tool result: %+v", result.Messages)
	}
}

func TestCutPointDefaultKeepTokens(t *testing.T) {
	messages := make([]pi.Message, 5)
	for i := range messages {
		messages[i] = pi.NewUserMessage("m")
	}
	compactor := &Compactor{CountTokens: func(ms []pi.Message) int { return len(ms) * 10_000 }}
	// The zero KeepRecentTokens fallback keeps the last 40000 tokens, so the
	// cut lands after the first of five 10k messages.
	if got := compactor.cutPoint(messages, compactor.CountTokens); got != 1 {
		t.Errorf("cut = %d, want 1", got)
	}
}

func TestCompactSummaryFailure(t *testing.T) {
	compactor := &Compactor{
		Config:      CompactionConfig{KeepRecentTokens: 400},
		CountTokens: testCount,
		ArchiveDir:  t.TempDir(),
		Summarize: func(context.Context, []pi.Message) (string, pi.Usage, error) {
			return "", pi.Usage{}, errors.New("provider down")
		},
	}
	if _, err := compactor.Compact(context.Background(), compactMessages()); err == nil {
		t.Fatal("expected the summary error")
	}
}

func TestCompactNonShrinkingResultRejected(t *testing.T) {
	compactor := &Compactor{
		Config:      CompactionConfig{KeepRecentTokens: 400},
		CountTokens: testCount,
		ArchiveDir:  t.TempDir(),
		Summarize: func(context.Context, []pi.Message) (string, pi.Usage, error) {
			return strings.Repeat("z", 5000), pi.Usage{}, nil
		},
	}
	_, err := compactor.Compact(context.Background(), compactMessages())
	if !errors.Is(err, ErrNotShrinking) {
		t.Fatalf("err = %v", err)
	}
}

func TestCompactArchiveFailureDoesNotSummarize(t *testing.T) {
	dir := t.TempDir()
	fileAsDir := filepath.Join(dir, "outputs")
	if err := os.WriteFile(fileAsDir, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	called := false
	compactor := &Compactor{
		Config:      CompactionConfig{KeepRecentTokens: 400},
		CountTokens: testCount,
		ArchiveDir:  fileAsDir,
		Summarize: func(context.Context, []pi.Message) (string, pi.Usage, error) {
			called = true
			return "summary", pi.Usage{}, nil
		},
	}
	if _, err := compactor.Compact(context.Background(), compactMessages()); err == nil {
		t.Fatal("expected the archive error")
	}
	if called {
		t.Error("summary ran even though archiving failed")
	}
}

func TestCompactNothingToSummarize(t *testing.T) {
	compactor := &Compactor{
		Config:      CompactionConfig{KeepRecentTokens: 1_000_000},
		CountTokens: testCount,
		Summarize: func(context.Context, []pi.Message) (string, pi.Usage, error) {
			return "summary", pi.Usage{}, nil
		},
	}
	if _, err := compactor.Compact(context.Background(), compactMessages()); !errors.Is(err, ErrNothingToSummarize) {
		t.Fatalf("err = %v", err)
	}
}

func retryCompactor(t *testing.T, replies []string) (*Compactor, *int) {
	t.Helper()
	calls := 0
	compactor := &Compactor{
		Config:          CompactionConfig{KeepRecentTokens: 400},
		CountTokens:     testCount,
		ArchiveDir:      t.TempDir(),
		SummarizeRetry:  1,
		MinSummaryChars: 20,
		Summarize: func(context.Context, []pi.Message) (string, pi.Usage, error) {
			reply := replies[len(replies)-1]
			if calls < len(replies) {
				reply = replies[calls]
			}
			calls++
			return reply, pi.Usage{Input: 10, Output: 5, TotalTokens: 15}, nil
		},
	}
	return compactor, &calls
}

func TestCompactRetriesOnceAfterEmptySummary(t *testing.T) {
	compactor, calls := retryCompactor(t, []string{"", "## Goal\n\nkeep going with the parser"})
	result, err := compactor.Compact(context.Background(), compactMessages())
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	if *calls != 2 || result.Attempts != 2 {
		t.Errorf("calls = %d, attempts = %d", *calls, result.Attempts)
	}
	// Both attempts are billed: the first one still reached the provider.
	if result.Usage.Input != 20 || result.Usage.Output != 10 {
		t.Errorf("usage = %+v, want both attempts summed", result.Usage)
	}
}

func TestCompactGivesUpAfterRepeatedEmptySummaries(t *testing.T) {
	compactor, calls := retryCompactor(t, []string{"", "   "})
	_, err := compactor.Compact(context.Background(), compactMessages())
	if err == nil {
		t.Fatal("expected an error")
	}
	var summaryErr *SummaryError
	if !errors.As(err, &summaryErr) || summaryErr.Attempts != 2 {
		t.Fatalf("err = %v", err)
	}
	if *calls != 2 {
		t.Errorf("calls = %d, want 2", *calls)
	}
	if !strings.Contains(err.Error(), "empty") {
		t.Errorf("err = %v, want the empty reason", err)
	}
}

func TestCompactRejectsShortAndHeadinglessSummaries(t *testing.T) {
	cases := map[string]string{
		"short":    "## Goal\n\nok",
		"headings": strings.Repeat("the parser needed a rewrite and we did it", 2),
	}
	for name, reply := range cases {
		t.Run(name, func(t *testing.T) {
			compactor, _ := retryCompactor(t, []string{reply, reply})
			_, err := compactor.Compact(context.Background(), compactMessages())
			var summaryErr *SummaryError
			if !errors.As(err, &summaryErr) {
				t.Fatalf("err = %v", err)
			}
			if name == "short" && !strings.Contains(err.Error(), "too short") {
				t.Errorf("err = %v", err)
			}
			if name == "headings" && !strings.Contains(err.Error(), "headings") {
				t.Errorf("err = %v", err)
			}
		})
	}
}

func TestCompactAcceptsSummaryOnFirstTry(t *testing.T) {
	compactor, calls := retryCompactor(t, []string{"## Goal\n\nship the compaction hardening"})
	result, err := compactor.Compact(context.Background(), compactMessages())
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	if *calls != 1 || result.Attempts != 1 {
		t.Errorf("calls = %d, attempts = %d", *calls, result.Attempts)
	}
}

func TestCompactKeepsOldBehaviorWithoutStructuralChecks(t *testing.T) {
	// MinSummaryChars == 0 (the zero value) only requires a non-empty summary,
	// so short replies from providers that do not follow the format still work.
	compactor := &Compactor{
		Config:      CompactionConfig{KeepRecentTokens: 400},
		CountTokens: testCount,
		ArchiveDir:  t.TempDir(),
		Summarize: func(context.Context, []pi.Message) (string, pi.Usage, error) {
			return "brief", pi.Usage{}, nil
		},
	}
	result, err := compactor.Compact(context.Background(), compactMessages())
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	if result.Attempts != 1 {
		t.Errorf("attempts = %d", result.Attempts)
	}
}
