package context

import (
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
