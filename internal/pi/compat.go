package pi

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Compat describes pi features that exist on disk but that ezpi does not
// execute. The TUI lists them under [Compat] and ezpi doctor warns about them
// (README.md §4.5).
type Compat struct {
	Extensions []string
	Packages   []string
}

// Empty reports whether there is nothing to warn about.
func (c Compat) Empty() bool { return len(c.Extensions) == 0 && len(c.Packages) == 0 }

// ProbeCompat inspects <agent-dir>/extensions and the packages from
// settings.json. Extension entries are reported by name; nested contents are
// not inspected because none of it is ever loaded.
func ProbeCompat(agentDir string, packages []string) Compat {
	compat := Compat{Packages: append([]string(nil), packages...)}
	entries, err := os.ReadDir(filepath.Join(agentDir, "extensions"))
	if err == nil {
		for _, entry := range entries {
			name := entry.Name()
			if strings.HasPrefix(name, ".") || (strings.HasSuffix(name, ".js") && !entry.IsDir()) {
				// .js files are loaded by the quickjs extension host, so they
				// are not a pi compatibility problem (README.md §7.2).
				continue
			}
			compat.Extensions = append(compat.Extensions, name)
		}
	}
	sort.Strings(compat.Extensions)
	sort.Strings(compat.Packages)
	return compat
}
