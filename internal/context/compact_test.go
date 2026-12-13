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

func testCuration(_ context.Context, messages []pi.Message) (Curation, pi.Usage, error) {
	if len(messages) == 0 {
		return Curation{}, pi.Usage{}, errors.New("curation received no messages")
	}
	return Curation{
		Topic: "Session Start",
		Body:  "## Body\n\nverbatim detail",
		Gist:  "the older messages said a lot",
	}, pi.Usage{Input: 10, Output: 5}, nil
}

func TestCompactionConfigThreshold(t *testing.T) {
	config := CompactionConfig{ContextWindow: 1000, ReserveTokens: 100}
	if config.Threshold() != 900 {
		t.Errorf("threshold = %d", config.Threshold())
	}
	if config.Needed(900) {
		t.Errorf("900 tokens should not need curation")
	}
	if !config.Needed(901) {
		t.Errorf("901 tokens should need curation")
	}
	if (CompactionConfig{}).Needed(1_000_000) {
		t.Errorf("no window should never need curation")
	}
}

func TestCompactWritesPagePointerAndIndex(t *testing.T) {
	dir := t.TempDir()
	memoryDir := filepath.Join(dir, "memory")
	messages := compactMessages()
	compactor := &Compactor{
		Config:      CompactionConfig{KeepRecentTokens: 450, ContextWindow: 1000, ReserveTokens: 100},
		CountTokens: testCount,
		ArchiveDir:  filepath.Join(dir, "outputs"),
		MemoryDir:   memoryDir,
		Now:         func() time.Time { return time.Date(2026, 12, 11, 3, 0, 0, 0, time.UTC) },
		Curate:      testCuration,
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
	if !strings.Contains(result.Messages[0].TextContent(), "session-start.md") {
		t.Errorf("pointer = %q", result.Messages[0].TextContent())
	}
	if !strings.Contains(result.Messages[0].TextContent(), "the older messages said a lot") {
		t.Errorf("pointer dropped the gist: %q", result.Messages[0].TextContent())
	}
	last := result.Messages[len(result.Messages)-1]
	if last.TextContent() != "recent" {
		t.Errorf("kept tail = %q", last.TextContent())
	}
	if filepath.Base(result.PagePath) != "session-start.md" {
		t.Errorf("page = %q", result.PagePath)
	}
	page, err := os.ReadFile(result.PagePath)
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	if !strings.Contains(string(page), "verbatim detail") {
		t.Errorf("page body = %s", page)
	}
	indexPath := filepath.Join(memoryDir, IndexName)
	index, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatalf("index: %v", err)
	}
	if !strings.Contains(string(index), "[session-start](session-start.md)") {
		t.Errorf("index = %s", index)
	}
	data, err := os.ReadFile(result.ArchivePath)
	if err != nil {
		t.Fatalf("archive: %v", err)
	}
	if !strings.Contains(filepath.Base(result.ArchivePath), "memory-archive-") {
		t.Errorf("archive name = %q", result.ArchivePath)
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
		MemoryDir:   t.TempDir(),
		Curate:      testCuration,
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

func TestCompactCurateFailure(t *testing.T) {
	memoryDir := t.TempDir()
	compactor := &Compactor{
		Config:      CompactionConfig{KeepRecentTokens: 400},
		CountTokens: testCount,
		ArchiveDir:  t.TempDir(),
		MemoryDir:   memoryDir,
		Curate: func(context.Context, []pi.Message) (Curation, pi.Usage, error) {
			return Curation{}, pi.Usage{}, errors.New("provider down")
		},
	}
	if _, err := compactor.Compact(context.Background(), compactMessages()); err == nil {
		t.Fatal("expected the curation error")
	}
	if entries, err := os.ReadDir(memoryDir); err == nil && len(entries) != 0 {
		t.Errorf("curate failure left files behind: %v", entries)
	}
}

func TestCompactNonShrinkingResultRejected(t *testing.T) {
	memoryDir := t.TempDir()
	short := []pi.Message{
		pi.NewUserMessage("ok"),
		pi.NewAssistantMessage(pi.NewTextBlock("ok")),
		pi.NewUserMessage("recent"),
	}
	compactor := &Compactor{
		Config:      CompactionConfig{KeepRecentTokens: 6},
		CountTokens: testCount,
		ArchiveDir:  t.TempDir(),
		MemoryDir:   memoryDir,
		Curate: func(context.Context, []pi.Message) (Curation, pi.Usage, error) {
			return Curation{Topic: "tiny", Gist: strings.Repeat("z", GistLimit), Body: "x"}, pi.Usage{}, nil
		},
	}
	_, err := compactor.Compact(context.Background(), short)
	if !errors.Is(err, ErrNotShrinking) {
		t.Fatalf("err = %v", err)
	}
	// A rejected curation must not leave an orphan page or index row.
	if entries, err := os.ReadDir(memoryDir); err == nil && len(entries) != 0 {
		t.Errorf("rejected curation wrote files: %v", entries)
	}
}

func TestCompactArchiveFailureDoesNotCurate(t *testing.T) {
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
		MemoryDir:   t.TempDir(),
		Curate: func(context.Context, []pi.Message) (Curation, pi.Usage, error) {
			called = true
			return Curation{Topic: "t", Body: "b", Gist: "g"}, pi.Usage{}, nil
		},
	}
	if _, err := compactor.Compact(context.Background(), compactMessages()); err == nil {
		t.Fatal("expected the archive error")
	}
	if called {
		t.Error("curation ran even though archiving failed")
	}
}

func TestCompactMissingMemoryDirFails(t *testing.T) {
	compactor := &Compactor{
		Config:      CompactionConfig{KeepRecentTokens: 400},
		CountTokens: testCount,
		ArchiveDir:  t.TempDir(),
		Curate:      testCuration,
	}
	if _, err := compactor.Compact(context.Background(), compactMessages()); err == nil {
		t.Fatal("expected a memory directory error")
	}
}

func TestCompactNothingToCurate(t *testing.T) {
	compactor := &Compactor{
		Config:      CompactionConfig{KeepRecentTokens: 1_000_000},
		CountTokens: testCount,
		MemoryDir:   t.TempDir(),
		Curate:      testCuration,
	}
	if _, err := compactor.Compact(context.Background(), compactMessages()); !errors.Is(err, ErrNothingToCurate) {
		t.Fatalf("err = %v", err)
	}
}
