package log

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/cnjam/ezpi/internal/pi"
)

// Journal writes journal.jsonl: one JSON line per model call and per
// compaction (Standards.md §11).
type Journal struct {
	path string
	mu   sync.Mutex
	now  func() time.Time
}

// JournalEntry is one journal.jsonl line.
type JournalEntry struct {
	Time       string    `json:"time"`
	Turn       int       `json:"turn"`
	Kind       string    `json:"kind"`
	Provider   string    `json:"provider,omitempty"`
	Model      string    `json:"model,omitempty"`
	Usage      *pi.Usage `json:"usage,omitempty"`
	CostUSD    float64   `json:"cost_usd"`
	DurationMS int64     `json:"duration_ms"`
	Retries    int       `json:"retries"`
	StopReason string    `json:"stop_reason,omitempty"`
	Error      string    `json:"error,omitempty"`
	// Reason names why a compaction ran: threshold, overflow, fallback, manual.
	Reason string `json:"reason,omitempty"`
	// Attempts is how many summary requests a compaction ran (1, or 2 after one
	// rejected summary). Zero means "not a compaction entry".
	Attempts int `json:"attempts,omitempty"`
	// context_edit entries (kind="context_edit") describe one adopted or
	// rejected rewrite of context.json.
	When           string `json:"when,omitempty"`
	MessagesBefore int    `json:"messages_before,omitempty"`
	MessagesAfter  int    `json:"messages_after,omitempty"`
	TokensBefore   int    `json:"tokens_before,omitempty"`
	TokensAfter    int    `json:"tokens_after,omitempty"`
}

// OpenJournal prepares a journal file for appending.
func OpenJournal(path string) (*Journal, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	return &Journal{path: path, now: time.Now}, nil
}

// Path returns the journal file path.
func (j *Journal) Path() string {
	if j == nil {
		return ""
	}
	return j.path
}

// Append writes one redacted line. It returns an error instead of panicking so
// that a broken journal never aborts a run.
func (j *Journal) Append(entry JournalEntry) error {
	if j == nil {
		return nil
	}
	if entry.Time == "" {
		entry.Time = j.now().UTC().Format(time.RFC3339)
	}
	entry.Error = RedactText(entry.Error)
	data, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	data, err = RedactJSON(data)
	if err != nil {
		return err
	}
	data = append(data, '\n')

	j.mu.Lock()
	defer j.mu.Unlock()
	file, err := os.OpenFile(j.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer file.Close()
	_, err = file.Write(data)
	return err
}
