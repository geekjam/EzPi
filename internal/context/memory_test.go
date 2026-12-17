package context

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/geekjam/ezpi/internal/pi"
)

func TestSlugify(t *testing.T) {
	cases := map[string]string{
		"Session Start":         "session-start",
		"MCP timeout  fix!":     "mcp-timeout-fix",
		"  ---  ":               "memory",
		"":                      "memory",
		"index":                 "memory",
		"INDEX":                 "memory",
		"Ünïcode":               "n-code",
		strings.Repeat("a", 60): strings.Repeat("a", TopicLimit),
	}
	for topic, want := range cases {
		if got := Slugify(topic); got != want {
			t.Errorf("Slugify(%q) = %q, want %q", topic, got, want)
		}
	}
}

func TestResolveTopicAvoidsCollisions(t *testing.T) {
	dir := t.TempDir()
	first, err := resolveTopic(dir, "Session Start")
	if err != nil || first != "session-start.md" {
		t.Fatalf("first = %q, err = %v", first, err)
	}
	if _, err := writePage(dir, first, Curation{Topic: "x", Body: "b", Gist: "g"}, PageMeta{Scope: "1 messages", Now: time.Now()}); err != nil {
		t.Fatalf("writePage: %v", err)
	}
	second, err := resolveTopic(dir, "Session Start")
	if err != nil || second != "session-start-2.md" {
		t.Fatalf("second = %q, err = %v", second, err)
	}
}

func TestAppendIndexCreatesHeaderAndEscapesPipes(t *testing.T) {
	dir := t.TempDir()
	row := indexRow{Name: "a", Scope: "3 messages", Gist: "one | two\nthree"}
	if err := appendIndex(dir, row); err != nil {
		t.Fatalf("appendIndex: %v", err)
	}
	if err := appendIndex(dir, indexRow{Name: "b", Scope: "4 messages", Gist: "second"}); err != nil {
		t.Fatalf("appendIndex: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, IndexName))
	if err != nil {
		t.Fatalf("read index: %v", err)
	}
	text := string(data)
	if strings.Count(text, "# Memory index") != 1 {
		t.Errorf("header written twice:\n%s", text)
	}
	if !strings.Contains(text, `one \| two three`) {
		t.Errorf("gist not escaped:\n%s", text)
	}
	if !strings.Contains(text, "[b](b.md)") {
		t.Errorf("second row missing:\n%s", text)
	}
}

func TestRebuildIndexFromPages(t *testing.T) {
	dir := t.TempDir()
	meta := PageMeta{Scope: "7 messages", Now: time.Date(2026, 12, 11, 3, 0, 0, 0, time.UTC)}
	if _, err := writePage(dir, "first.md", Curation{Topic: "first", Body: "body one", Gist: "first gist"}, meta); err != nil {
		t.Fatalf("writePage: %v", err)
	}
	if _, err := writePage(dir, "second.md", Curation{Topic: "second", Body: "body two", Gist: "second gist"}, meta); err != nil {
		t.Fatalf("writePage: %v", err)
	}
	if err := RebuildIndex(dir); err != nil {
		t.Fatalf("RebuildIndex: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, IndexName))
	if err != nil {
		t.Fatalf("read index: %v", err)
	}
	text := string(data)
	for _, want := range []string{"[first](first.md)", "first gist", "[second](second.md)", "second gist", "7 messages"} {
		if !strings.Contains(text, want) {
			t.Errorf("index missing %q:\n%s", want, text)
		}
	}
}

func TestWritePageHeader(t *testing.T) {
	dir := t.TempDir()
	meta := PageMeta{Scope: "5 messages", Archived: "memory-archive-1.json", Now: time.Date(2026, 12, 11, 3, 0, 0, 0, time.UTC)}
	path, err := writePage(dir, "probe.md", Curation{Topic: "probe", Body: "detail", Gist: "a gist"}, meta)
	if err != nil {
		t.Fatalf("writePage: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read page: %v", err)
	}
	text := string(data)
	for _, want := range []string{"# probe", "- time: 2026-12-11T03:00:00Z", "- source: 5 messages",
		"- archive: memory-archive-1.json", "## Gist", "a gist", "## Body", "detail"} {
		if !strings.Contains(text, want) {
			t.Errorf("page missing %q:\n%s", want, text)
		}
	}
}

func TestBuildPointerIsCompact(t *testing.T) {
	pointer := buildPointer("turns 3-17", 42100, "mcp-timeout-fix.md", "root cause was the read deadline")
	want := "[memory] turns 3-17 (42.1k tokens) offloaded to mcp-timeout-fix.md — root cause was the read deadline. Read the page when these details matter."
	if pointer != want {
		t.Errorf("pointer =\n%q\nwant\n%q", pointer, want)
	}
	// A gist that already ends with a period must not produce "..".
	if got := buildPointer("s", 10, "p.md", "already ended."); strings.Contains(got, "..") {
		t.Errorf("pointer = %q", got)
	}
	long := buildPointer("scope", 1200, "p.md", strings.Repeat("g", GistLimit+50))
	if !strings.Contains(long, "…") || len([]rune(long)) > GistLimit+120 {
		t.Errorf("long gist not capped: %q", long)
	}
}

// TestPointerStaysSmallerThanReplacedRange guards the whole point of the
// feature: the pointer must be much smaller than what it replaces.
func TestPointerStaysSmallerThanReplacedRange(t *testing.T) {
	messages := compactMessages()
	offloaded := testCount(messages[:3])
	pointer := buildPointer("3 messages", offloaded, "session-start.md", testCurationResult().Gist)
	if got := testCount([]pi.Message{pi.NewUserMessage(pointer)}); got*4 > offloaded {
		t.Errorf("pointer %d tokens vs %d replaced", got, offloaded)
	}
}

func testCurationResult() Curation {
	curation, _, _ := testCuration(nil, []pi.Message{pi.NewUserMessage("x")})
	return curation
}

func TestEnsureIndex(t *testing.T) {
	meta := PageMeta{Scope: "3 messages", Now: time.Date(2026, 12, 11, 3, 0, 0, 0, time.UTC)}
	write := func(t *testing.T, dir, name, gist string) {
		t.Helper()
		if _, err := writePage(dir, name+".md", Curation{Topic: name, Body: "body", Gist: gist}, meta); err != nil {
			t.Fatalf("writePage %s: %v", name, err)
		}
	}
	indexText := func(t *testing.T, dir string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(dir, IndexName))
		if err != nil {
			return ""
		}
		return string(data)
	}

	t.Run("missing directory is not created", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "memory")
		if err := EnsureIndex(dir); err != nil {
			t.Fatalf("EnsureIndex: %v", err)
		}
		if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("memory dir was created: %v", err)
		}
	})

	t.Run("missing index is rebuilt from pages", func(t *testing.T) {
		dir := t.TempDir()
		write(t, dir, "alpha", "first gist")
		if err := EnsureIndex(dir); err != nil {
			t.Fatalf("EnsureIndex: %v", err)
		}
		if got := indexText(t, dir); !strings.Contains(got, "[alpha](alpha.md)") ||
			!strings.Contains(got, "first gist") {
			t.Errorf("index = %q", got)
		}
	})

	t.Run("missing row is added", func(t *testing.T) {
		dir := t.TempDir()
		write(t, dir, "alpha", "a")
		write(t, dir, "beta", "b")
		if err := EnsureIndex(dir); err != nil {
			t.Fatalf("EnsureIndex: %v", err)
		}
		// Drop the beta row, keeping the rest of the file.
		text := indexText(t, dir)
		var kept []string
		for _, line := range strings.Split(text, "\n") {
			if strings.Contains(line, "[beta]") {
				continue
			}
			kept = append(kept, line)
		}
		if err := os.WriteFile(filepath.Join(dir, IndexName), []byte(strings.Join(kept, "\n")), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := EnsureIndex(dir); err != nil {
			t.Fatalf("EnsureIndex: %v", err)
		}
		got := indexText(t, dir)
		if !strings.Contains(got, "[alpha](alpha.md)") || !strings.Contains(got, "[beta](beta.md)") {
			t.Errorf("index = %q", got)
		}
	})

	t.Run("ghost row is dropped", func(t *testing.T) {
		dir := t.TempDir()
		write(t, dir, "alpha", "a")
		if err := appendIndex(dir, indexRow{Name: "ghost", Scope: "1 messages", Gist: "gone"}); err != nil {
			t.Fatal(err)
		}
		if err := EnsureIndex(dir); err != nil {
			t.Fatalf("EnsureIndex: %v", err)
		}
		if got := indexText(t, dir); strings.Contains(got, "ghost") {
			t.Errorf("index kept the ghost row: %q", got)
		}
	})

	t.Run("corrupt index is rebuilt", func(t *testing.T) {
		dir := t.TempDir()
		write(t, dir, "alpha", "a")
		if err := os.WriteFile(filepath.Join(dir, IndexName), []byte("not a table"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := EnsureIndex(dir); err != nil {
			t.Fatalf("EnsureIndex: %v", err)
		}
		if got := indexText(t, dir); !strings.Contains(got, "[alpha](alpha.md)") {
			t.Errorf("index = %q", got)
		}
	})

	t.Run("matching index is left alone", func(t *testing.T) {
		dir := t.TempDir()
		write(t, dir, "alpha", "a")
		write(t, dir, "beta", "b")
		// A hand-written index in a non-alphabetical order: same set of names,
		// so it must survive byte-for-byte.
		custom := "# Memory index\n\n| page | source | gist |\n|---|---|---|\n" +
			"| [beta](beta.md) | 3 messages | hand gist |\n" +
			"| [alpha](alpha.md) | 3 messages | a |\n"
		if err := os.WriteFile(filepath.Join(dir, IndexName), []byte(custom), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := EnsureIndex(dir); err != nil {
			t.Fatalf("EnsureIndex: %v", err)
		}
		if got := indexText(t, dir); got != custom {
			t.Errorf("index was rewritten:\n%q\nwant\n%q", got, custom)
		}
	})

	t.Run("empty directory without index stays without index", func(t *testing.T) {
		dir := t.TempDir()
		if err := EnsureIndex(dir); err != nil {
			t.Fatalf("EnsureIndex: %v", err)
		}
		if _, err := os.Stat(filepath.Join(dir, IndexName)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("an empty directory got an index: %v", err)
		}
	})
}

func TestCopyPagesAndRebuildIndex(t *testing.T) {
	src := t.TempDir()
	meta := PageMeta{Scope: "3 messages", Now: time.Date(2026, 12, 11, 3, 0, 0, 0, time.UTC)}
	for _, name := range []string{"alpha", "beta"} {
		if _, err := writePage(src, name+".md", Curation{Topic: name, Body: "body " + name, Gist: name + " gist"}, meta); err != nil {
			t.Fatal(err)
		}
	}
	if err := appendIndex(src, indexRow{Name: "alpha", Scope: "3 messages", Gist: "alpha gist"}); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "memory")
	copied, err := CopyPages(src, dst)
	if err != nil {
		t.Fatalf("CopyPages: %v", err)
	}
	if copied != 2 {
		t.Errorf("copied = %d, want 2", copied)
	}
	for _, name := range []string{"alpha", "beta"} {
		data, err := os.ReadFile(filepath.Join(dst, name+".md"))
		if err != nil {
			t.Fatalf("copied page %s: %v", name, err)
		}
		if !strings.Contains(string(data), "body "+name) {
			t.Errorf("page %s = %s", name, data)
		}
	}
	index, err := os.ReadFile(filepath.Join(dst, IndexName))
	if err != nil {
		t.Fatalf("index: %v", err)
	}
	for _, want := range []string{"[alpha](alpha.md)", "alpha gist", "[beta](beta.md)", "beta gist"} {
		if !strings.Contains(string(index), want) {
			t.Errorf("index missing %q:\n%s", want, index)
		}
	}
	// The source is untouched and still holds exactly its own files.
	entries, err := os.ReadDir(src)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 {
		t.Errorf("source entries = %d, want 3", len(entries))
	}

	// An empty source creates nothing.
	emptyDst := filepath.Join(t.TempDir(), "memory")
	if copied, err := CopyPages(t.TempDir(), emptyDst); err != nil || copied != 0 {
		t.Errorf("empty CopyPages = %d, %v", copied, err)
	}
	if _, err := os.Stat(emptyDst); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("empty source created the destination: %v", err)
	}
}

func TestEnsureEarlierPages(t *testing.T) {
	dir := t.TempDir()
	meta := PageMeta{Scope: "2 messages", Now: time.Date(2026, 12, 11, 3, 0, 0, 0, time.UTC)}
	if _, err := writePage(dir, "old.md", Curation{Topic: "old", Body: "old body", Gist: "the old gist"}, meta); err != nil {
		t.Fatal(err)
	}
	// An index row with a different gist wins over the page header.
	if err := appendIndex(dir, indexRow{Name: "old", Scope: "2 messages", Gist: "index gist"}); err != nil {
		t.Fatal(err)
	}
	got := ensureEarlierPages(dir, "new.md", "fresh body\n\n")
	want := "fresh body\n\n## Earlier pages\n\n- [old.md](old.md) — index gist\n"
	if got != want {
		t.Errorf("ensureEarlierPages =\n%q\nwant\n%q", got, want)
	}

	// No index row: the page header supplies the gist.
	dir2 := t.TempDir()
	if _, err := writePage(dir2, "old.md", Curation{Topic: "old", Body: "old body", Gist: "header gist"}, meta); err != nil {
		t.Fatal(err)
	}
	got2 := ensureEarlierPages(dir2, "new.md", "fresh body")
	if !strings.Contains(got2, "- [old.md](old.md) — header gist\n") {
		t.Errorf("fallback gist missing:\n%q", got2)
	}

	// A page with no gist at all yields a bare link.
	dir3 := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir3, "bare.md"), []byte("# bare\n\n## Body\n\nbody\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got3 := ensureEarlierPages(dir3, "new.md", "fresh body")
	if !strings.Contains(got3, "- [bare.md](bare.md)\n") {
		t.Errorf("bare link missing:\n%q", got3)
	}

	// A body that already names the page (as a link or inline) is left alone.
	body := "see [old.md](old.md) for details"
	if got := ensureEarlierPages(dir, "new.md", body); got != body {
		t.Errorf("body was changed despite the reference:\n%q", got)
	}
	if got := ensureEarlierPages(dir, "new.md", "see old.md for details"); got != "see old.md for details" {
		t.Errorf("body was changed despite the mention:\n%q", got)
	}

	// No earlier pages: the body is returned unchanged.
	if got := ensureEarlierPages(t.TempDir(), "new.md", "fresh body"); got != "fresh body" {
		t.Errorf("empty directory changed the body: %q", got)
	}
}
