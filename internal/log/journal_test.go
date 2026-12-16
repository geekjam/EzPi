package log

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/geekjam/ezpi/internal/pi"
)

func TestJournalAppendFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions", "id", "journal.jsonl")
	journal, err := OpenJournal(path)
	if err != nil {
		t.Fatalf("OpenJournal: %v", err)
	}
	usage := &pi.Usage{Input: 100, Output: 20, TotalTokens: 120}
	if err := journal.Append(JournalEntry{
		Turn: 1, Kind: "model_call", Provider: "anthropic", Model: "claude-sonnet-5",
		Usage: usage, CostUSD: 0.0042, DurationMS: 1234, Retries: 1, StopReason: "toolUse",
	}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if err := journal.Append(JournalEntry{Turn: 2, Kind: "compaction", DurationMS: 500}); err != nil {
		t.Fatalf("Append compaction: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read journal: %v", err)
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("lines = %d", len(lines))
	}
	var first map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &first); err != nil {
		t.Fatalf("line 1: %v", err)
	}
	for _, key := range []string{"time", "turn", "kind", "provider", "model", "usage", "cost_usd", "duration_ms", "retries", "stop_reason"} {
		if _, ok := first[key]; !ok {
			t.Errorf("line 1 is missing %q: %v", key, first)
		}
	}
	if first["kind"] != "model_call" || first["provider"] != "anthropic" {
		t.Errorf("line 1 = %v", first)
	}
	usageMap, _ := first["usage"].(map[string]any)
	if usageMap == nil || usageMap["totalTokens"] != float64(120) {
		t.Errorf("usage was not preserved: %v", first["usage"])
	}
}

func TestJournalRedactsSecrets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "journal.jsonl")
	journal, err := OpenJournal(path)
	if err != nil {
		t.Fatalf("OpenJournal: %v", err)
	}
	if err := journal.Append(JournalEntry{Kind: "model_call", Error: "auth failed: Bearer sk-abcdefghijklmnop"}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	text := string(data)
	if strings.Contains(text, "sk-abcdefghijklmnop") || strings.Contains(text, "Bearer abc") {
		t.Errorf("secret leaked: %s", text)
	}
	if !strings.Contains(text, Redacted) {
		t.Errorf("no redaction marker: %s", text)
	}
}

func TestJournalWriteFailureDoesNotPanic(t *testing.T) {
	dir := t.TempDir()
	journal := &Journal{path: dir, now: time.Now}
	if err := journal.Append(JournalEntry{Kind: "model_call"}); err == nil {
		t.Fatal("expected an error when the journal path is a directory")
	}
	var nilJournal *Journal
	if err := nilJournal.Append(JournalEntry{}); err != nil {
		t.Errorf("nil journal Append = %v", err)
	}
}
