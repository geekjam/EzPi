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

// LookupClosest finds the decision for dir or its nearest recorded ancestor,
// matching pi's "the closest saved decision applies" rule.
func (t *Trust) LookupClosest(dir string) (trusted, ok bool) {
	current := filepath.Clean(dir)
	for {
		if value, found := t.Lookup(current); found {
			return value, true
		}
		parent := filepath.Dir(current)
		if parent == current {
			return false, false
		}
		current = parent
	}
}

// Set stores a decision for dir.
func (t *Trust) Set(dir string, trusted bool) {
	t.raw[filepath.Clean(dir)] = trusted
}

// Dirs returns the recorded directories sorted alphabetically.
func (t *Trust) Dirs() []string {
	return sortedKeys(t.raw)
}

// projectResourcePaths are the files and directories that make a folder ask
// for a trust decision (README.md §5.8, pi docs/security.md). A bare .ezpi
// directory does not count.
var projectResourcePaths = []string{
	".ezpi/settings.json",
	".ezpi/mcp.json",
	".ezpi/extensions",
	".ezpi/skills",
	".ezpi/prompts",
	".ezpi/themes",
	".ezpi/SYSTEM.md",
	".ezpi/APPEND_SYSTEM.md",
	"AGENTS.md",
	"AGENTS.override.md",
	"CLAUDE.md",
}

// HasProjectResources reports whether dir contains anything whose loading is
// gated by project trust. It only inspects dir itself; callers pass the
// repository root.
func HasProjectResources(dir string) bool {
	for _, relative := range projectResourcePaths {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(relative))); err == nil {
			return true
		}
	}
	return false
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
