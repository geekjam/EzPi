package context

import (
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/cnjam/ezpi/internal/pi"
)

// NotePrefix marks framework notes appended to context.json.
const NotePrefix = "[ezpi] "

// EditResult describes one disk check. Changed is true when the model rewrote
// context.json; Failed reports that the rewrite was rejected and the last
// valid version plus a note is now current.
type EditResult struct {
	Changed        bool
	Failed         bool
	BeforeTokens   int
	AfterTokens    int
	BeforeMessages int
	AfterMessages  int
	When           string
	Err            error
	// Note is the framework message that must be appended after the
	// surrounding tool result (the agent owns message ordering).
	Note string
}

// Manager owns the live context: the last validated version plus change
// detection on context.json.
type Manager struct {
	Path       string
	BackupPath string
	Current    *Context

	CountTokens   func([]pi.Message) int
	NormalizeOpts NormalizeOptions

	watcher *Watcher
	now     func() time.Time
	// generation increments whenever Current is replaced wholesale (an adopted
	// rewrite or a compaction), so callers can cache derived state safely.
	generation uint64
}

// OpenManager loads path and starts watching it. A missing file is created
// empty so the model has something to edit.
func OpenManager(path, backupPath string, countTokens func([]pi.Message) int, normalize NormalizeOptions) (*Manager, error) {
	ctx, err := Load(path)
	if err != nil {
		return nil, err
	}
	manager := &Manager{
		Path:          path,
		BackupPath:    backupPath,
		CountTokens:   countTokens,
		NormalizeOpts: normalize,
		watcher:       NewWatcher(path),
		now:           time.Now,
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		ctx.Normalize(manager.normalizeOptions())
		manager.Current = ctx
		if err := manager.save(); err != nil {
			return nil, err
		}
		return manager, nil
	}
	if err := ctx.Validate(); err != nil {
		return nil, err
	}
	ctx.Normalize(manager.normalizeOptions())
	manager.Current = ctx
	if err := manager.watcher.Refresh(); err != nil {
		return nil, err
	}
	return manager, nil
}

// Check detects and applies a model edit. Failed edits keep the previous valid
// version and append a note the model can read on the next request.
func (m *Manager) Check(when string) (EditResult, error) {
	changed, err := m.watcher.Changed()
	if err != nil {
		return EditResult{}, err
	}
	if !changed {
		return EditResult{When: when}, nil
	}
	result := EditResult{Changed: true, When: when}
	before := m.count(m.Current.Messages)
	result.BeforeMessages = len(m.Current.Messages)
	edited, err := Load(m.Path)
	if err == nil {
		err = edited.Validate()
	}
	if err == nil {
		edited.Normalize(m.normalizeOptions())
		err = edited.Validate()
	}
	if err != nil {
		result.Failed = true
		result.Err = err
		result.BeforeTokens = before
		result.Note = fmt.Sprintf("%scontext.json failed to parse: %v; using the last valid version.", NotePrefix, err)
		withNote := append(append([]pi.Message(nil), m.Current.Messages...), pi.NewUserMessage(result.Note))
		result.AfterTokens = m.count(withNote)
		result.AfterMessages = len(withNote)
		// Keep the last valid version in memory; the agent appends the note
		// and the pending tool result in protocol order, which saves the file.
		return result, nil
	}
	result.BeforeTokens = before
	result.AfterTokens = m.count(edited.Messages)
	result.AfterMessages = len(edited.Messages)
	if err := m.backup(); err != nil {
		return result, err
	}
	m.Current = edited
	m.generation++
	if err := m.watcher.Refresh(); err != nil {
		return result, err
	}
	return result, nil
}

// Append adds one message and persists the context.
func (m *Manager) Append(message pi.Message) error {
	NormalizeMessage(&message, m.normalizeOptions())
	m.Current.Messages = append(m.Current.Messages, message)
	return m.save()
}

// Replace swaps in a new context (used by compaction).
func (m *Manager) Replace(ctx *Context) error {
	ctx.Normalize(m.normalizeOptions())
	if err := ctx.Validate(); err != nil {
		return err
	}
	if err := m.backup(); err != nil {
		return err
	}
	m.Current = ctx
	m.generation++
	return m.save()
}

// Generation identifies the live version of Current. It changes only when the
// whole message list is replaced (a rewrite was adopted or a compaction ran),
// not when a message is appended, so callers may cache per-generation state.
func (m *Manager) Generation() uint64 { return m.generation }

// Save writes the current context and refreshes the watcher baseline.
func (m *Manager) Save() error { return m.save() }

func (m *Manager) save() error {
	if err := m.Current.Save(m.Path); err != nil {
		return err
	}
	return m.watcher.Refresh()
}

func (m *Manager) backup() error {
	if m.BackupPath == "" {
		// No backup configured (tests, embedded use): skip instead of failing
		// on an empty path.
		return nil
	}
	data, err := m.Current.Marshal()
	if err != nil {
		return err
	}
	return WriteFileAtomic(m.BackupPath, data, 0o644)
}

func (m *Manager) count(messages []pi.Message) int {
	if m.CountTokens == nil {
		return 0
	}
	return m.CountTokens(messages)
}

func (m *Manager) normalizeOptions() NormalizeOptions {
	opts := m.NormalizeOpts
	if opts.Now.IsZero() {
		opts.Now = m.now()
	}
	return opts
}
