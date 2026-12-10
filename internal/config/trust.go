package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Trust is the parsed trust.json: a map from absolute directory paths to the
// user's trust decision. Unknown values are preserved on write-back.
type Trust struct {
	path string
	raw  map[string]any
}

// LoadTrust reads trust.json. A missing file yields an empty trust set.
func LoadTrust(path string) (*Trust, error) {
	t := &Trust{path: path, raw: map[string]any{}}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return t, nil
		}
		return nil, err
	}
	var root map[string]any
	if err := UnmarshalJSONC(data, &root); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	t.raw = root
	return t, nil
}

// Path returns the trust.json path this value was loaded from.
func (t *Trust) Path() string { return t.path }

// Lookup reports the stored decision for dir, if any. Matching is exact on
// Unix and case-insensitive on Windows.
func (t *Trust) Lookup(dir string) (trusted, ok bool) {
	key := filepath.Clean(dir)
	if v, present := t.raw[key].(bool); present {
		return v, true
	}
	if runtime.GOOS == "windows" {
		for path, value := range t.raw {
			if strings.EqualFold(filepath.Clean(path), key) {
				if v, present := value.(bool); present {
					return v, true
				}
			}
		}
	}
	return false, false
}

// Set stores a decision for dir.
func (t *Trust) Set(dir string, trusted bool) {
	t.raw[filepath.Clean(dir)] = trusted
}

// Dirs returns the recorded directories sorted alphabetically.
func (t *Trust) Dirs() []string {
	return sortedKeys(t.raw)
}

// Save backs up and atomically writes trust.json.
func (t *Trust) Save() error {
	if t.path == "" {
		return errors.New("trust.json: no path")
	}
	if _, err := backupFile(t.path, 0o644); err != nil {
		return err
	}
	data, err := marshalIndent(t.raw)
	if err != nil {
		return fmt.Errorf("trust.json: %w", err)
	}
	if err := writeFileAtomic(t.path, data, 0o644); err != nil {
		return fmt.Errorf("trust.json: %w", err)
	}
	return nil
}
