package context

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/geekjam/ezpi/internal/pi"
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
	if strings.Contains(string(page), "## Earlier pages") {
		t.Errorf("first page has an Earlier pages section: %s", page)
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

// seedOldPage writes an earlier memory page and its index row, so the next
// curation has an older page to link (task 035).
func seedOldPage(t *testing.T, memoryDir string) {
	t.Helper()
	meta := PageMeta{Scope: "2 messages", Now: time.Date(2026, 12, 11, 2, 0, 0, 0, time.UTC)}
	if _, err := writePage(memoryDir, "old.md", Curation{Topic: "old", Body: "old detail", Gist: "old gist"}, meta); err != nil {
		t.Fatalf("seed old page: %v", err)
	}
	if err := appendIndex(memoryDir, indexRow{Name: "old", Scope: "2 messages", Gist: "old gist"}); err != nil {
		t.Fatalf("seed old index row: %v", err)
	}
}

// TestCompactAddsEarlierPagesWhenModelOmitsThem pins the framework fallback:
// a model that forgets to link the older pages still produces a page whose
// pointer chain reaches them (task 035).
func TestCompactAddsEarlierPagesWhenModelOmitsThem(t *testing.T) {
	dir := t.TempDir()
	memoryDir := filepath.Join(dir, "memory")
	seedOldPage(t, memoryDir)
	compactor := &Compactor{
		Config:      CompactionConfig{KeepRecentTokens: 450, ContextWindow: 1000, ReserveTokens: 100},
		CountTokens: testCount,
		ArchiveDir:  filepath.Join(dir, "outputs"),
		MemoryDir:   memoryDir,
		Now:         func() time.Time { return time.Date(2026, 12, 11, 3, 0, 0, 0, time.UTC) },
		Curate:      testCuration,
	}
	result, err := compactor.Compact(context.Background(), compactMessages())
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	page, err := os.ReadFile(result.PagePath)
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	if !strings.Contains(string(page), "## Earlier pages") {
		t.Errorf("page has no Earlier pages section:\n%s", page)
	}
	if !strings.Contains(string(page), "- [old.md](old.md) — old gist") {
		t.Errorf("page does not link the old page:\n%s", page)
	}
	index, err := os.ReadFile(filepath.Join(memoryDir, IndexName))
	if err != nil {
		t.Fatalf("index: %v", err)
	}
	if rows := strings.Count(string(index), "| ["); rows != 2 {
		t.Errorf("index rows = %d, want 2:\n%s", rows, index)
	}
}

// TestCompactKeepsBodyWhenAlreadyReferencesEarlierPages pins that the
// fallback only fills the gap: a body that already links the older page is
// written verbatim (task 035).
func TestCompactKeepsBodyWhenAlreadyReferencesEarlierPages(t *testing.T) {
	dir := t.TempDir()
	memoryDir := filepath.Join(dir, "memory")
	seedOldPage(t, memoryDir)
	compactor := &Compactor{
		Config:      CompactionConfig{KeepRecentTokens: 450, ContextWindow: 1000, ReserveTokens: 100},
		CountTokens: testCount,
		ArchiveDir:  filepath.Join(dir, "outputs"),
		MemoryDir:   memoryDir,
		Now:         func() time.Time { return time.Date(2026, 12, 11, 3, 0, 0, 0, time.UTC) },
		Curate: func(context.Context, []pi.Message) (Curation, pi.Usage, error) {
			return Curation{
				Topic: "Session Start",
				Body:  "## Body\n\ncontinues [old.md](old.md)\n\n## Earlier pages\n\n- [old.md](old.md) — old gist",
				Gist:  "the older messages said a lot",
			}, pi.Usage{Input: 10, Output: 5}, nil
		},
	}
	result, err := compactor.Compact(context.Background(), compactMessages())
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	page, err := os.ReadFile(result.PagePath)
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	if got := strings.Count(string(page), "## Earlier pages"); got != 1 {
		t.Errorf("Earlier pages sections = %d, want 1:\n%s", got, page)
	}
	if strings.Contains(string(page), "old.md) — old gist\n\n## Earlier pages") {
		t.Errorf("fallback section was appended:\n%s", page)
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
	// The zero KeepRecentTokens fallback keeps the last 32768 tokens, so the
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

func TestOffloadWritesPageAndIndex(t *testing.T) {
	dir := t.TempDir()
	memoryDir := filepath.Join(dir, "memory")
	messages := compactMessages()
	compactor := &Compactor{
		CountTokens: testCount,
		ArchiveDir:  filepath.Join(dir, "outputs"),
		MemoryDir:   memoryDir,
		Now:         func() time.Time { return time.Date(2026, 12, 11, 4, 0, 0, 0, time.UTC) },
		Curate:      testCuration,
	}
	result, err := compactor.Offload(context.Background(), messages)
	if err != nil {
		t.Fatalf("Offload: %v", err)
	}
	if result.Messages != nil {
		t.Errorf("Offload must not return replacement messages: %+v", result.Messages)
	}
	if filepath.Base(result.PagePath) != "session-start.md" {
		t.Errorf("page = %q", result.PagePath)
	}
	if !strings.Contains(result.Pointer, "session-start.md") {
		t.Errorf("pointer = %q", result.Pointer)
	}
	if !strings.Contains(result.Pointer, "the older messages said a lot") {
		t.Errorf("pointer dropped the gist: %q", result.Pointer)
	}
	page, err := os.ReadFile(result.PagePath)
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	if !strings.Contains(string(page), "verbatim detail") {
		t.Errorf("page body = %s", page)
	}
	index, err := os.ReadFile(filepath.Join(memoryDir, IndexName))
	if err != nil {
		t.Fatalf("index: %v", err)
	}
	if !strings.Contains(string(index), "[session-start](session-start.md)") {
		t.Errorf("index = %s", index)
	}
	archived, err := Parse(mustReadFile(t, result.ArchivePath))
	if err != nil {
		t.Fatalf("parse archive: %v", err)
	}
	if len(archived.Messages) != len(messages) {
		t.Errorf("archived messages = %d", len(archived.Messages))
	}
	if result.Usage.Output != 5 {
		t.Errorf("usage = %+v", result.Usage)
	}
}

func TestOffloadFailureWritesNothing(t *testing.T) {
	dir := t.TempDir()
	memoryDir := filepath.Join(dir, "memory")
	compactor := &Compactor{
		CountTokens: testCount,
		ArchiveDir:  filepath.Join(dir, "outputs"),
		MemoryDir:   memoryDir,
		Curate: func(context.Context, []pi.Message) (Curation, pi.Usage, error) {
			return Curation{}, pi.Usage{}, errors.New("model exploded")
		},
	}
	if _, err := compactor.Offload(context.Background(), compactMessages()); err == nil {
		t.Fatal("expected the curation error")
	}
	if _, err := os.Stat(filepath.Join(memoryDir, IndexName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("INDEX.md should not exist: %v", err)
	}
	entries, err := os.ReadDir(memoryDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read memory dir: %v", err)
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".md") {
			t.Errorf("orphan memory page: %s", entry.Name())
		}
	}
}

func TestOffloadMissingMemoryDirFails(t *testing.T) {
	called := false
	compactor := &Compactor{
		CountTokens: testCount,
		ArchiveDir:  t.TempDir(),
		Curate: func(context.Context, []pi.Message) (Curation, pi.Usage, error) {
			called = true
			return Curation{}, pi.Usage{}, nil
		},
	}
	if _, err := compactor.Offload(context.Background(), compactMessages()); err == nil {
		t.Fatal("expected a missing memory directory error")
	}
	if called {
		t.Error("curation must not run without a memory directory")
	}
}

func mustReadFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return data
}

// TestCompactTrailingToolResultStaysValid pins the fix for a cut that lands on
// the last message when it is a tool result: the replacement must not start
// with an unpaired result, and the page is only written for a valid context.
func TestCompactTrailingToolResultStaysValid(t *testing.T) {
	dir := t.TempDir()
	memoryDir := filepath.Join(dir, "memory")
	messages := []pi.Message{
		pi.NewUserMessage(strings.Repeat("x", 400)),
		pi.NewAssistantMessage(pi.NewToolCallBlock("call_1", "bash", nil)),
		pi.NewToolResultMessage("call_1", "bash", strings.Repeat("y", 400), false),
	}
	compactor := &Compactor{
		Config:      CompactionConfig{KeepRecentTokens: 10},
		CountTokens: testCount,
		ArchiveDir:  filepath.Join(dir, "outputs"),
		MemoryDir:   memoryDir,
		Curate:      testCuration,
	}
	result, err := compactor.Compact(context.Background(), messages)
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	if len(result.Messages) != 3 || result.Messages[0].Role != pi.RoleUser {
		t.Fatalf("replacement = %+v, want the pointer plus the in-flight round", result.Messages)
	}
	if result.Messages[1].Role != pi.RoleAssistant || result.Messages[2].Role != pi.RoleToolResult {
		t.Errorf("tool round was split: %+v", result.Messages[1:])
	}
	if calls := result.Messages[1].ToolCalls(); len(calls) != 1 || calls[0].ID != "call_1" {
		t.Errorf("tool call = %+v", calls)
	}
	replacement := &Context{Version: Version, Messages: result.Messages}
	if err := replacement.Validate(); err != nil {
		t.Errorf("replacement does not validate: %v", err)
	}
	if _, err := os.Stat(result.PagePath); err != nil {
		t.Errorf("page: %v", err)
	}
}

// TestCompactInvalidReplacementWritesNothing pins the invariant that a
// replacement which fails context validation never leaves a page or index row.
func TestCompactInvalidReplacementWritesNothing(t *testing.T) {
	dir := t.TempDir()
	memoryDir := filepath.Join(dir, "memory")
	messages := []pi.Message{
		pi.NewUserMessage(strings.Repeat("x", 400)),
		{Role: pi.RoleCustom, Content: []pi.ContentBlock{pi.NewTextBlock(strings.Repeat("y", 400))}},
		pi.NewUserMessage("recent"),
	}
	compactor := &Compactor{
		Config:      CompactionConfig{KeepRecentTokens: 8},
		CountTokens: testCount,
		ArchiveDir:  filepath.Join(dir, "outputs"),
		MemoryDir:   memoryDir,
		Curate:      testCuration,
	}
	_, err := compactor.Compact(context.Background(), messages)
	if err == nil || !strings.Contains(err.Error(), "replacement context is invalid") {
		t.Fatalf("err = %v, want the replacement validation error", err)
	}
	if _, err := os.Stat(filepath.Join(memoryDir, IndexName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("INDEX.md should not exist: %v", err)
	}
	entries, err := os.ReadDir(memoryDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read memory dir: %v", err)
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".md") {
			t.Errorf("invalid replacement left an orphan page: %s", entry.Name())
		}
	}
}

// TestRetryGrowthTokens pins the pause distance: a twentieth of the window,
// never below 4096, and 4096 when there is no window (task 025).
func TestRetryGrowthTokens(t *testing.T) {
	cases := []struct{ window, want int }{
		{380_000, 19_000},
		{1_000, 4_096},
		{0, 4_096},
		{81_920, 4_096}, // exactly a twentieth, equal to the floor
	}
	for _, c := range cases {
		if got := (CompactionConfig{ContextWindow: c.window}).RetryGrowthTokens(); got != c.want {
			t.Errorf("RetryGrowthTokens(%d) = %d, want %d", c.window, got, c.want)
		}
	}
}

// TestCompactCurateErrorPassesThrough pins that a curate failure reaches the
// caller unchanged, with its usage intact: the caller bills what was spent.
func TestCompactCurateErrorPassesThrough(t *testing.T) {
	spent := pi.Usage{Input: 900, Output: 120, TotalTokens: 1020}
	sentinel := errors.New("provider down")
	compactor := &Compactor{
		Config:      CompactionConfig{KeepRecentTokens: 400},
		CountTokens: testCount,
		ArchiveDir:  t.TempDir(),
		MemoryDir:   t.TempDir(),
		Curate: func(context.Context, []pi.Message) (Curation, pi.Usage, error) {
			return Curation{}, spent, &CurationError{Usage: spent, Err: sentinel}
		},
	}
	_, err := compactor.Compact(context.Background(), compactMessages())
	if !errors.Is(err, sentinel) {
		t.Fatalf("err = %v, want the sentinel", err)
	}
	var curationErr *CurationError
	if !errors.As(err, &curationErr) {
		t.Fatalf("err = %v, want a CurationError", err)
	}
	if curationErr.Usage.ContextTokens() != spent.ContextTokens() {
		t.Errorf("usage = %+v, want %+v", curationErr.Usage, spent)
	}
}

// TestCompactWrapsPostCallFailureWithUsage pins that a rejection after the
// curation call (ErrNotShrinking) still carries the usage: the call was made
// and billed even though the page was discarded (task 025).
func TestCompactWrapsPostCallFailureWithUsage(t *testing.T) {
	spent := pi.Usage{Input: 500, Output: 40, TotalTokens: 540}
	short := []pi.Message{
		pi.NewUserMessage("ok"),
		pi.NewAssistantMessage(pi.NewTextBlock("ok")),
		pi.NewUserMessage("recent"),
	}
	compactor := &Compactor{
		Config:      CompactionConfig{KeepRecentTokens: 6},
		CountTokens: testCount,
		ArchiveDir:  t.TempDir(),
		MemoryDir:   t.TempDir(),
		Curate: func(context.Context, []pi.Message) (Curation, pi.Usage, error) {
			return Curation{Topic: "tiny", Gist: strings.Repeat("z", GistLimit), Body: "x"}, spent, nil
		},
	}
	_, err := compactor.Compact(context.Background(), short)
	if !errors.Is(err, ErrNotShrinking) {
		t.Fatalf("err = %v, want ErrNotShrinking", err)
	}
	var curationErr *CurationError
	if !errors.As(err, &curationErr) {
		t.Fatalf("err = %v, want a CurationError wrapper", err)
	}
	if curationErr.Usage.ContextTokens() != spent.ContextTokens() {
		t.Errorf("usage = %+v, want %+v", curationErr.Usage, spent)
	}
	if curationErr.StopReason != "" {
		t.Errorf("stop reason = %q, want empty for a post-call failure", curationErr.StopReason)
	}
}
