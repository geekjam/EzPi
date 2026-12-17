package context

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Memory page layout (README.md §6.4). Each curated range becomes one page
// under memory/, listed in memory/INDEX.md. Page bodies live outside the
// context window, so they may preserve command output and diffs verbatim.
const (
	// IndexName is the memory index file inside the memory directory.
	IndexName = "INDEX.md"
	// GistLimit caps the pointer gist in bytes so the pointer stays small.
	GistLimit = 200
	// TopicLimit caps a slugified topic in bytes.
	TopicLimit = 40
)

// Curation is one model-written memory page.
type Curation struct {
	// Topic is the model-chosen subject; the framework slugifies it.
	Topic string
	// Body is the page body: verbatim detail worth keeping out of context.
	Body string
	// Gist is a one-line summary used in the pointer and the index.
	Gist string
}

// PageMeta is the framework-written header of a memory page.
type PageMeta struct {
	Scope    string
	Archived string
	Now      time.Time
}

// Slugify turns a topic into a safe file stem: lower-case ASCII letters,
// digits and single dashes, at most TopicLimit bytes. "index" is reserved for
// the index file and is never returned as-is.
func Slugify(topic string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(topic)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastDash = false
		default:
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	slug := strings.Trim(b.String(), "-")
	if len(slug) > TopicLimit {
		slug = strings.Trim(slug[:TopicLimit], "-")
	}
	if slug == "" || slug == "index" {
		return "memory"
	}
	return slug
}

// resolveTopic returns a free page file name for topic inside dir. Colliding
// topics get a "-2", "-3" suffix so pages are never overwritten.
func resolveTopic(dir, topic string) (string, error) {
	slug := Slugify(topic)
	taken, err := listPageNames(dir)
	if err != nil {
		return "", err
	}
	exists := make(map[string]bool, len(taken))
	for _, name := range taken {
		exists[name] = true
	}
	if !exists[slug] {
		return slug + ".md", nil
	}
	for i := 2; ; i++ {
		candidate := fmt.Sprintf("%s-%d", slug, i)
		if !exists[candidate] {
			return candidate + ".md", nil
		}
	}
}

// listPageNames returns the sorted page stems (without .md) in dir, excluding
// the index.
func listPageNames(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") || entry.Name() == IndexName {
			continue
		}
		names = append(names, strings.TrimSuffix(entry.Name(), ".md"))
	}
	sort.Strings(names)
	return names, nil
}

// writePage writes one memory page and returns its full path.
func writePage(dir, name string, curation Curation, meta PageMeta) (string, error) {
	path := filepath.Join(dir, name)
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", strings.TrimSuffix(name, ".md"))
	fmt.Fprintf(&b, "- time: %s\n", meta.Now.UTC().Format("2006-01-02T15:04:05Z"))
	fmt.Fprintf(&b, "- source: %s\n", meta.Scope)
	if meta.Archived != "" {
		fmt.Fprintf(&b, "- archive: %s\n", meta.Archived)
	}
	fmt.Fprintf(&b, "\n## Gist\n\n%s\n\n## Body\n\n%s\n", strings.TrimSpace(curation.Gist), strings.TrimSpace(curation.Body))
	if err := WriteFileAtomic(path, []byte(b.String()), 0o644); err != nil {
		return "", err
	}
	return path, nil
}

// indexRow is one row of memory/INDEX.md.
type indexRow struct {
	Name  string
	Scope string
	Gist  string
}

// appendIndex adds one row to memory/INDEX.md, creating the header when the
// file is missing.
func appendIndex(dir string, row indexRow) error {
	path := filepath.Join(dir, IndexName)
	existing, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	var b strings.Builder
	if errors.Is(err, os.ErrNotExist) {
		b.WriteString("# Memory index\n\n| page | source | gist |\n|---|---|---|\n")
	} else {
		b.Write(existing)
		if len(existing) > 0 && existing[len(existing)-1] != '\n' {
			b.WriteByte('\n')
		}
	}
	fmt.Fprintf(&b, "| [%s](%s) | %s | %s |\n", row.Name, row.Name+".md", row.Scope, sanitizeCell(row.Gist))
	return WriteFileAtomic(path, []byte(b.String()), 0o644)
}

// RebuildIndex regenerates memory/INDEX.md from the pages on disk. It is the
// recovery path when an append was interrupted.
func RebuildIndex(dir string) error {
	names, err := listPageNames(dir)
	if err != nil {
		return err
	}
	rows := make([]indexRow, 0, len(names))
	for _, name := range names {
		scope, gist := readPageHeader(filepath.Join(dir, name+".md"))
		rows = append(rows, indexRow{Name: name, Scope: scope, Gist: gist})
	}
	var b strings.Builder
	b.WriteString("# Memory index\n\n| page | source | gist |\n|---|---|---|\n")
	for _, row := range rows {
		fmt.Fprintf(&b, "| [%s](%s) | %s | %s |\n", row.Name, row.Name+".md", row.Scope, sanitizeCell(row.Gist))
	}
	return WriteFileAtomic(filepath.Join(dir, IndexName), []byte(b.String()), 0o644)
}

// PageLink is one memory page already on disk, used to build the fallback
// "## Earlier pages" section of a new page (task 035).
type PageLink struct {
	// Name is the page stem without the .md extension.
	Name string
	// Gist is the one-line summary the index shows; empty when unknown.
	Gist string
}

// indexRowParts parses one "| [name](name.md) | scope | gist |" index row.
// It reports false for every other line, so headers and prose are skipped.
func indexRowParts(line string) (name, gist string, ok bool) {
	rest, found := strings.CutPrefix(strings.TrimSpace(line), "| [")
	if !found {
		return "", "", false
	}
	end := strings.Index(rest, "](")
	if end <= 0 {
		return "", "", false
	}
	name = rest[:end]
	rest = rest[end+len("]("):]
	end = strings.Index(rest, ")")
	if end < 0 {
		return "", "", false
	}
	rest = rest[end+1:]
	cells := strings.Split(rest, "|")
	if len(cells) < 4 {
		return "", "", false
	}
	// The scope cell never holds a pipe, so everything before the trailing
	// "|" belongs to the gist; "\|" is the escaped pipe sanitizeCell writes.
	gist = strings.Join(cells[2:len(cells)-1], "|")
	gist = strings.ReplaceAll(gist, `\|`, "|")
	return name, strings.TrimSpace(gist), true
}

// listPageLinks returns the pages on disk in name order, each with the gist
// the index records for it. A page without an index row (or with an empty
// one) falls back to its own header. A missing directory yields no links.
func listPageLinks(dir string) []PageLink {
	names, err := listPageNames(dir)
	if err != nil {
		return nil
	}
	gists := map[string]string{}
	if data, err := os.ReadFile(filepath.Join(dir, IndexName)); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if name, gist, ok := indexRowParts(line); ok {
				gists[name] = gist
			}
		}
	}
	links := make([]PageLink, 0, len(names))
	for _, name := range names {
		gist := gists[name]
		if gist == "" {
			if _, headerGist := readPageHeader(filepath.Join(dir, name+".md")); headerGist != "" {
				gist = headerGist
			}
		}
		links = append(links, PageLink{Name: name, Gist: gist})
	}
	return links
}

// ensureEarlierPages appends a "## Earlier pages" section linking every page
// already in dir that body does not mention. The curation prompt asks the
// model for the same section, but the pointer chain must not depend on it
// remembering, so the framework guarantees it (task 035).
func ensureEarlierPages(dir, name, body string) string {
	current := strings.TrimSuffix(name, ".md")
	missing := []PageLink{}
	for _, link := range listPageLinks(dir) {
		if link.Name == current {
			continue
		}
		if strings.Contains(body, link.Name+".md") || strings.Contains(body, "["+link.Name+"]") {
			continue
		}
		missing = append(missing, link)
	}
	if len(missing) == 0 {
		return body
	}
	var b strings.Builder
	b.WriteString(strings.TrimRight(body, " \t\r\n"))
	b.WriteString("\n\n## Earlier pages\n\n")
	for _, link := range missing {
		if link.Gist == "" {
			fmt.Fprintf(&b, "- [%s.md](%s.md)\n", link.Name, link.Name)
			continue
		}
		fmt.Fprintf(&b, "- [%s.md](%s.md) — %s\n", link.Name, link.Name, link.Gist)
	}
	return b.String()
}

// indexNames returns the page names listed in memory/INDEX.md; a missing file
// yields no names.
func indexNames(dir string) (map[string]bool, error) {
	data, err := os.ReadFile(filepath.Join(dir, IndexName))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	names := map[string]bool{}
	for _, line := range strings.Split(string(data), "\n") {
		if name, _, ok := indexRowParts(line); ok {
			names[name] = true
		}
	}
	return names, nil
}

// EnsureIndex rebuilds memory/INDEX.md when it does not list exactly the pages
// on disk; an index that already matches is left byte-for-byte alone, so the
// curation order and the recorded gists survive. A missing memory directory is
// not created: startup must not manufacture a memory palace for a session that
// never curated (task 035).
func EnsureIndex(dir string) error {
	info, err := os.Stat(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if !info.IsDir() {
		return nil
	}
	pages, err := listPageNames(dir)
	if err != nil {
		return err
	}
	onDisk := make(map[string]bool, len(pages))
	for _, name := range pages {
		onDisk[name] = true
	}
	listed, err := indexNames(dir)
	if err != nil {
		return err
	}
	if len(listed) == len(onDisk) {
		same := true
		for name := range onDisk {
			if !listed[name] {
				same = false
				break
			}
		}
		if same {
			return nil
		}
	}
	return RebuildIndex(dir)
}

// CopyPages copies every memory page of srcDir into dstDir and rebuilds the
// index there. --fork uses it so the new session owns the pages its pointers
// refer to and the two sessions stay independent afterwards. The index,
// outputs and context.json are not copied, and an empty source creates
// nothing (task 035).
func CopyPages(srcDir, dstDir string) (int, error) {
	names, err := listPageNames(srcDir)
	if err != nil {
		return 0, err
	}
	if len(names) == 0 {
		return 0, nil
	}
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return 0, err
	}
	copied := 0
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(srcDir, name+".md"))
		if err != nil {
			return copied, err
		}
		if err := WriteFileAtomic(filepath.Join(dstDir, name+".md"), data, 0o644); err != nil {
			return copied, err
		}
		copied++
	}
	if err := RebuildIndex(dstDir); err != nil {
		return copied, err
	}
	return copied, nil
}

// readPageHeader extracts the source and gist lines from a page.
func readPageHeader(path string) (scope, gist string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		if scope == "" && strings.HasPrefix(line, "- source: ") {
			scope = strings.TrimSpace(strings.TrimPrefix(line, "- source: "))
		}
	}
	if start := strings.Index(string(data), "## Gist\n\n"); start >= 0 {
		rest := string(data)[start+len("## Gist\n\n"):]
		if end := strings.Index(rest, "\n\n## Body"); end >= 0 {
			gist = strings.TrimSpace(rest[:end])
		}
	}
	return scope, gist
}

// buildPointer renders the user message that replaces an offloaded range.
func buildPointer(scope string, tokens int, page, gist string) string {
	gist = sanitizeCell(gist)
	if len(gist) > GistLimit {
		gist = strings.TrimSpace(gist[:GistLimit]) + "…"
	}
	msg := fmt.Sprintf("[memory] %s (%s tokens) offloaded to %s", scope, formatTokenCount(tokens), page)
	if gist != "" {
		gist = strings.TrimRight(gist, ".")
		msg += " — " + gist
	}
	return msg + ". Read the page when these details matter."
}

// sanitizeCell keeps an index/pointer line on one line and escapes pipes.
func sanitizeCell(text string) string {
	text = strings.ReplaceAll(text, "|", "\\|")
	text = strings.ReplaceAll(text, "\n", " ")
	return strings.TrimSpace(text)
}

// formatTokenCount abbreviates a token count the way the dashboard does.
func formatTokenCount(n int) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	case n >= 1000:
		return fmt.Sprintf("%.1fk", float64(n)/1000)
	default:
		return strconv.Itoa(n)
	}
}
