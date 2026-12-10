package context

import (
	"crypto/sha256"
	"errors"
	"os"
	"time"
)

// Watcher detects context.json changes with mtime + size + sha256
// (Standards.md §7.1). The timestamp shortcut is intentionally conservative on
// filesystems with coarse timestamps: files modified less than two seconds ago
// are always re-hashed.
type Watcher struct {
	path        string
	initialized bool
	size        int64
	modTime     time.Time
	hash        [sha256.Size]byte
	now         func() time.Time
}

// NewWatcher returns a watcher for path. Call Refresh before the first Changed
// check to establish a baseline.
func NewWatcher(path string) *Watcher {
	return &Watcher{path: path, now: time.Now}
}

// Refresh re-reads the file and stores its current stamp.
func (w *Watcher) Refresh() error {
	info, err := os.Stat(w.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			w.initialized = false
			return nil
		}
		return err
	}
	data, err := os.ReadFile(w.path)
	if err != nil {
		return err
	}
	w.size = info.Size()
	w.modTime = info.ModTime()
	w.hash = sha256.Sum256(data)
	w.initialized = true
	return nil
}

// Changed reports whether the file differs from the last snapshot. The stamps
// are updated on every check.
func (w *Watcher) Changed() (bool, error) {
	info, err := os.Stat(w.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	if w.initialized && info.Size() == w.size && info.ModTime().Equal(w.modTime) {
		// On Windows the filesystem timestamp granularity can hide two writes
		// within the same tick; only trust the shortcut for older files.
		if w.now().Sub(info.ModTime()) >= 2*time.Second {
			return false, nil
		}
	}
	data, err := os.ReadFile(w.path)
	if err != nil {
		return false, err
	}
	hash := sha256.Sum256(data)
	changed := !w.initialized || hash != w.hash
	w.size = info.Size()
	w.modTime = info.ModTime()
	w.hash = hash
	w.initialized = true
	return changed, nil
}

// Path returns the watched path.
func (w *Watcher) Path() string { return w.path }
