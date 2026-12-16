package context

import (
	"errors"
	"os"
	"time"

	"github.com/geekjam/ezpi/internal/pi"
)

// Store owns the live context: the last validated version of context.json.
// The framework is the only writer (README.md §6.4); the model no longer edits
// this file, so there is no change detection or edit receipt.
type Store struct {
	Path       string
	BackupPath string
	Current    *Context

	NormalizeOpts NormalizeOptions

	now func() time.Time
}

// OpenStore loads path. A missing file is created empty so the run always has
// a context document on disk.
func OpenStore(path, backupPath string, normalize NormalizeOptions) (*Store, error) {
	ctx, err := Load(path)
	if err != nil {
		return nil, err
	}
	store := &Store{
		Path:          path,
		BackupPath:    backupPath,
		NormalizeOpts: normalize,
		now:           time.Now,
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		ctx.Normalize(store.normalizeOptions())
		store.Current = ctx
		if err := store.save(); err != nil {
			return nil, err
		}
		return store, nil
	}
	// Normalize before validating: it repairs the one invariant the framework
	// itself can violate (an assistant turn with no content blocks written by
	// an older build), so a session that already contains one still resumes.
	before := len(ctx.Messages)
	ctx.Normalize(store.normalizeOptions())
	if err := ctx.Validate(); err != nil {
		return nil, err
	}
	store.Current = ctx
	if len(ctx.Messages) != before {
		if err := store.save(); err != nil {
			return nil, err
		}
	}
	return store, nil
}

// Append adds one message and persists the context. An assistant message with
// no content blocks is dropped: a provider can end a turn without producing
// anything, and storing it would break the non-empty invariant Validate
// enforces on the next load (Standards.md §7.1). The session JSONL keeps the
// turn for display.
func (s *Store) Append(message pi.Message) error {
	NormalizeMessage(&message, s.normalizeOptions())
	if message.Role == pi.RoleAssistant && len(message.Content) == 0 {
		return nil
	}
	s.Current.Messages = append(s.Current.Messages, message)
	return s.save()
}

// Replace swaps in a new context (used by memory curation).
func (s *Store) Replace(ctx *Context) error {
	ctx.Normalize(s.normalizeOptions())
	if err := ctx.Validate(); err != nil {
		return err
	}
	if err := s.backup(); err != nil {
		return err
	}
	s.Current = ctx
	return s.save()
}

// Save writes the current context.
func (s *Store) Save() error { return s.save() }

func (s *Store) save() error {
	return s.Current.Save(s.Path)
}

func (s *Store) backup() error {
	data, err := s.Current.Marshal()
	if err != nil {
		return err
	}
	return WriteFileAtomic(s.BackupPath, data, 0o644)
}

func (s *Store) normalizeOptions() NormalizeOptions {
	opts := s.NormalizeOpts
	if opts.Now.IsZero() {
		opts.Now = s.now()
	}
	return opts
}
