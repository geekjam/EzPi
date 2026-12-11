package tui

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// CompletionKind distinguishes slash commands from file references.
type CompletionKind int

// Completion kinds.
const (
	CompleteCommands CompletionKind = iota
	CompleteFiles
)

// maxFileCompletions caps @ completion (Standards.md §9.4).
const maxFileCompletions = 200

// CompletionItem is one row in the completion menu.
type CompletionItem struct {
	Label       string
	Description string
	Insert      string
}

// Completion is the state of the inline completion menu.
type Completion struct {
	Kind       CompletionKind
	Items      []CompletionItem
	Index      int
	Token      string
	TokenStart int // rune offset in the current line
}

// Visible reports whether there is anything to show.
func (c *Completion) Visible() bool { return c != nil && len(c.Items) > 0 }

// Move changes the selection by delta, wrapping around.
func (c *Completion) Move(delta int) {
	if c == nil || len(c.Items) == 0 {
		return
	}
	c.Index = (c.Index + delta + len(c.Items)) % len(c.Items)
}

// Current returns the selected item.
func (c *Completion) Current() (CompletionItem, bool) {
	if c == nil || len(c.Items) == 0 {
		return CompletionItem{}, false
	}
	return c.Items[c.Index], true
}

// Complete builds the completion menu for the current line and cursor. It
// returns nil when no menu applies.
func Complete(line string, cursor int, commands []CommandInfo, cwd string) *Completion {
	runes := []rune(line)
	if cursor < 0 || cursor > len(runes) {
		cursor = len(runes)
	}
	// The token starts at the last whitespace before the cursor.
	start := cursor
	for start > 0 && !isSpaceRune(runes[start-1]) {
		start--
	}
	token := string(runes[start:cursor])
	if token == "" {
		return nil
	}
	switch token[0] {
	case '/':
		if start != 0 {
			return nil
		}
		prefix := strings.ToLower(token[1:])
		if strings.Contains(prefix, " ") {
			return nil
		}
		items := slashItems(commands, prefix)
		if len(items) == 0 {
			return nil
		}
		return &Completion{Kind: CompleteCommands, Items: items, Token: token, TokenStart: start}
	case '@':
		prefix := token[1:]
		if strings.Contains(prefix, " ") {
			return nil
		}
		items := fileItems(cwd, prefix)
		if len(items) == 0 {
			return nil
		}
		return &Completion{Kind: CompleteFiles, Items: items, Token: token, TokenStart: start}
	}
	return nil
}

func slashItems(commands []CommandInfo, prefix string) []CompletionItem {
	items := make([]CompletionItem, 0, len(commands))
	for _, command := range commands {
		label := "/" + command.Name
		if command.ArgsHint != "" {
			label += " " + command.ArgsHint
		}
		haystack := strings.ToLower(command.Name)
		if prefix != "" && !strings.HasPrefix(haystack, prefix) && !subsequence(haystack, prefix) {
			continue
		}
		insert := command.Insert
		if insert == "" {
			insert = "/" + command.Name
		}
		items = append(items, CompletionItem{
			Label:       label,
			Description: command.Description,
			Insert:      insert,
		})
	}
	return items
}

func subsequence(haystack, needle string) bool {
	if needle == "" {
		return true
	}
	index := 0
	for _, r := range haystack {
		if index < len(needle) && byte(r) == needle[index] {
			index++
		}
	}
	return index == len(needle)
}

func fileItems(cwd, prefix string) []CompletionItem {
	files := ListFiles(cwd, prefix, maxFileCompletions)
	items := make([]CompletionItem, 0, len(files))
	for _, file := range files {
		items = append(items, CompletionItem{
			Label:       "@" + file,
			Description: file,
			Insert:      "@" + file,
		})
	}
	return items
}

// ListFiles returns workspace paths that start with prefix, honoring
// .gitignore. Paths use forward slashes and never start with "./".
func ListFiles(cwd, prefix string, limit int) []string {
	if limit <= 0 {
		limit = maxFileCompletions
	}
	prefix = strings.TrimPrefix(filepath.ToSlash(prefix), "./")
	matcher := newIgnoreMatcher(cwd)
	var results []string
	_ = filepath.WalkDir(cwd, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if p == cwd {
			return nil
		}
		rel, relErr := filepath.Rel(cwd, p)
		if relErr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		name := d.Name()
		if d.IsDir() {
			if name == ".git" {
				return filepath.SkipDir
			}
			if matcher.ignored(rel, true) {
				return filepath.SkipDir
			}
			// Nested .gitignore files apply to their own subtree.
			_ = matcher.load(p)
			return nil
		}
		if !matcher.allows(rel) {
			return nil
		}
		if prefix != "" && !strings.HasPrefix(rel, prefix) {
			return nil
		}
		results = append(results, rel)
		if len(results) >= limit {
			return filepath.SkipAll
		}
		return nil
	})
	sort.Strings(results)
	return results
}

// ignoreMatcher applies nested .gitignore files while walking.
type ignoreMatcher struct {
	root     string
	patterns []ignorePattern
}

type ignorePattern struct {
	base     string // directory that owns the .gitignore, relative to root
	pattern  string
	negate   bool
	dirOnly  bool
	anchored bool
	regex    *regexp.Regexp
}

func newIgnoreMatcher(root string) *ignoreMatcher {
	m := &ignoreMatcher{root: root}
	_ = m.load(root)
	return m
}

func (m *ignoreMatcher) load(dir string) error {
	data, err := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(m.root, dir)
	if err != nil || rel == "." {
		rel = ""
	}
	base := filepath.ToSlash(rel)
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		pattern := ignorePattern{base: base}
		if strings.HasPrefix(line, "!") {
			pattern.negate = true
			line = line[1:]
		}
		if strings.HasSuffix(line, "/") {
			pattern.dirOnly = true
			line = strings.TrimSuffix(line, "/")
		}
		if strings.HasPrefix(line, "/") {
			pattern.anchored = true
			line = strings.TrimPrefix(line, "/")
		}
		pattern.pattern = line
		pattern.regex = globRegexp(line, pattern.anchored)
		m.patterns = append(m.patterns, pattern)
	}
	return nil
}

// ignored reports whether a path is excluded. Nested .gitignore files are
// loaded as the walker enters their directory.
func (m *ignoreMatcher) ignored(rel string, isDir bool) bool {
	rel = filepath.ToSlash(rel)
	ignored := false
	for _, pattern := range m.patterns {
		if pattern.dirOnly && !isDir {
			// A dir-only pattern still excludes files below that directory;
			// the directory itself was skipped, so this is safe to ignore.
			continue
		}
		if pattern.base != "" {
			if rel == pattern.base {
				continue
			}
			if !strings.HasPrefix(rel, pattern.base+"/") {
				continue
			}
		}
		candidate := rel
		if pattern.base != "" {
			candidate = strings.TrimPrefix(strings.TrimPrefix(rel, pattern.base), "/")
		}
		if pattern.regex.MatchString(candidate) {
			ignored = !pattern.negate
		}
	}
	return ignored
}

// allows is ignored() plus the file-below-ignored-directory rule.
func (m *ignoreMatcher) allows(rel string) bool {
	parts := strings.Split(rel, "/")
	for i := 1; i <= len(parts); i++ {
		prefix := strings.Join(parts[:i], "/")
		if m.ignored(prefix, i < len(parts)) {
			return false
		}
	}
	return true
}

func globRegexp(pattern string, anchored bool) *regexp.Regexp {
	var sb strings.Builder
	if anchored || strings.Contains(pattern, "/") {
		sb.WriteString("^")
	} else {
		sb.WriteString("(^|.*/)")
	}
	for i := 0; i < len(pattern); i++ {
		switch pattern[i] {
		case '*':
			if i+1 < len(pattern) && pattern[i+1] == '*' {
				sb.WriteString(".*")
				i++
				if i+1 < len(pattern) && pattern[i+1] == '/' {
					i++
				}
			} else {
				sb.WriteString("[^/]*")
			}
		case '?':
			sb.WriteString("[^/]")
		case '[':
			end := strings.IndexByte(pattern[i:], ']')
			if end < 0 {
				sb.WriteString("\\[")
				continue
			}
			sb.WriteString(pattern[i : i+end+1])
			i += end
		default:
			sb.WriteString(regexp.QuoteMeta(string(pattern[i])))
		}
	}
	sb.WriteString("$")
	re, err := regexp.Compile(sb.String())
	if err != nil {
		return regexp.MustCompile("a^")
	}
	return re
}

func isSpaceRune(r rune) bool {
	return r == ' ' || r == '\t' || r == '\n'
}

// ApplyCompletion replaces the token being completed with insert.
func ApplyCompletion(line string, cursor int, tokenStart int, insert string) (string, int) {
	runes := []rune(line)
	if tokenStart < 0 || tokenStart > len(runes) || cursor < tokenStart || cursor > len(runes) {
		return line, cursor
	}
	result := append([]rune(nil), runes[:tokenStart]...)
	result = append(result, []rune(insert)...)
	result = append(result, runes[cursor:]...)
	return string(result), tokenStart + len([]rune(insert))
}
