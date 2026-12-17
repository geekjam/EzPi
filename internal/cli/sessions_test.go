package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/geekjam/ezpi/internal/pi"
)

func testSessionRoot(t *testing.T) (agentDir, sessionRoot string) {
	t.Helper()
	agentDir = t.TempDir()
	sessionRoot = filepath.Join(t.TempDir(), "sessions")
	return agentDir, sessionRoot
}

func makeSession(t *testing.T, root, cwd, id string, when time.Time, messages ...pi.Message) string {
	t.Helper()
	dir := filepath.Join(root, pi.SessionDirName(cwd))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	path := filepath.Join(dir, pi.SessionFileName(when, id))
	session, err := pi.CreateSession(path, pi.NewSessionHeader(id, cwd, when))
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	for _, message := range messages {
		if _, err := session.AppendMessage(message); err != nil {
			t.Fatalf("AppendMessage: %v", err)
		}
	}
	if err := session.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := os.Chtimes(path, when, when); err != nil {
		t.Fatalf("Chtimes: %v", err)
	}
	return path
}

func runSessions(t *testing.T, agentDir, root string, args ...string) (string, string, error) {
	t.Helper()
	all := append([]string{"sessions"}, args...)
	all = append(all, "--agent-dir", agentDir, "--session-dir", root)
	var out, errOut bytes.Buffer
	err := Run(context.Background(), all, Streams{In: strings.NewReader(""), Out: &out, Err: &errOut})
	return out.String(), errOut.String(), err
}

func TestSessionsListOutput(t *testing.T) {
	agentDir, root := testSessionRoot(t)
	first := time.Date(2026, 12, 11, 1, 22, 0, 0, time.Local)
	second := time.Date(2026, 12, 11, 2, 30, 0, 0, time.Local)
	makeSession(t, root, `E:\work\alpha`, "aaaaaaaa-1111-7222-8333-444455556666", first,
		pi.NewSystemMessage(map[string]string{"preamble": "sys"}, nil),
		pi.NewUserMessage("fix the failing test"),
		pi.NewAssistantMessage(pi.NewTextBlock("done")),
	)
	makeSession(t, root, `E:\work\beta`, "bbbbbbbb-1111-7222-8333-444455556666", second,
		pi.NewUserMessage("second project"),
	)

	out, _, err := runSessions(t, agentDir, root, "list")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	want := "E:\\work\\beta\n" +
		"  bbbbbbbb-1111-7222-8333-444455556666  2026-12-11 02:30    1 msgs  second project\n" +
		"E:\\work\\alpha\n" +
		"  aaaaaaaa-1111-7222-8333-444455556666  2026-12-11 01:22    3 msgs  fix the failing test\n"
	if out != want {
		t.Errorf("list output:\n%s\nwant:\n%s", out, want)
	}
}

func TestSessionsListJSON(t *testing.T) {
	agentDir, root := testSessionRoot(t)
	when := time.Date(2026, 12, 11, 1, 22, 0, 0, time.Local)
	makeSession(t, root, "/tmp/proj", "cccccccc-1111-7222-8333-444455556666", when,
		pi.NewUserMessage("hello"),
	)
	out, _, err := runSessions(t, agentDir, root, "list", "--json")
	if err != nil {
		t.Fatalf("list --json: %v", err)
	}
	var items []sessionListJSON
	if err := json.Unmarshal([]byte(out), &items); err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	if len(items) != 1 || items[0].ID != "cccccccc-1111-7222-8333-444455556666" || items[0].Messages != 1 {
		t.Errorf("items = %+v", items)
	}
}

func TestSessionsRmMovesToTrash(t *testing.T) {
	agentDir, root := testSessionRoot(t)
	id := "dddddddd-1111-7222-8333-444455556666"
	path := makeSession(t, root, "/tmp/proj", id, time.Now(),
		pi.NewUserMessage("remove me"))
	// The state directory is named after the session header's ID, next to the
	// timestamped JSONL file; it must travel into .trash with the session
	// (task 035).
	stateDir := filepath.Join(filepath.Dir(path), id)
	if err := os.MkdirAll(filepath.Join(stateDir, "memory"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, "context.json"), []byte(`{"version":1,"messages":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, "memory", "INDEX.md"), []byte("# Memory index\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, _, err := runSessions(t, agentDir, root, "rm", "dddddddd")
	if err != nil {
		t.Fatalf("rm: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("original session still exists: %v", err)
	}
	trash := filepath.Join(root, ".trash", "--tmp-proj--", filepath.Base(path))
	if _, err := os.Stat(trash); err != nil {
		t.Errorf("trash file missing: %v (output %q)", err, out)
	}
	if _, err := os.Stat(stateDir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("state directory was left behind: %v", err)
	}
	trashState := filepath.Join(root, ".trash", "--tmp-proj--", id)
	for _, name := range []string{"context.json", filepath.Join("memory", "INDEX.md")} {
		if _, err := os.Stat(filepath.Join(trashState, name)); err != nil {
			t.Errorf("trashed state file missing: %v", err)
		}
	}
	if !strings.Contains(out, "moved ") || !strings.Contains(out, filepath.Base(path)) {
		t.Errorf("output = %q, want the moved JSONL path", out)
	}

	// A session without a state directory still trashes cleanly.
	bare := makeSession(t, root, "/tmp/proj", "dddddddd-2222-7222-8333-444455556666", time.Now(),
		pi.NewUserMessage("no state"))
	if _, _, err := runSessions(t, agentDir, root, "rm", filepath.Base(bare)); err != nil {
		t.Fatalf("rm without state: %v", err)
	}
	if _, err := os.Stat(bare); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("bare session still exists: %v", err)
	}
}

func TestSessionsExportRedactsSecrets(t *testing.T) {
	agentDir, root := testSessionRoot(t)
	makeSession(t, root, "/tmp/proj", "eeeeeeee-1111-7222-8333-444455556666", time.Now(),
		pi.NewUserMessage("my key is sk-abcdefghijklmnop and Authorization: Bearer abcdefghijkl"),
		pi.NewAssistantMessage(pi.NewTextBlock("noted")),
	)
	for _, format := range []string{"markdown", "html"} {
		out, _, err := runSessions(t, agentDir, root, "export", "eeeeeeee", "--format", format)
		if err != nil {
			t.Fatalf("export %s: %v", format, err)
		}
		if strings.Contains(out, "sk-abcdefghijklmnop") || strings.Contains(out, "Bearer abcdefghijkl") {
			t.Errorf("%s export leaked a secret:\n%s", format, out)
		}
		if !strings.Contains(out, "***") {
			t.Errorf("%s export did not mark redaction:\n%s", format, out)
		}
	}
}

func TestSessionsExportToFile(t *testing.T) {
	agentDir, root := testSessionRoot(t)
	makeSession(t, root, "/tmp/proj", "ffffffff-1111-7222-8333-444455556666", time.Now(),
		pi.NewUserMessage("hello <world>"),
	)
	outFile := filepath.Join(t.TempDir(), "session.html")
	if _, _, err := runSessions(t, agentDir, root, "export", "ffffffff", "--format=html", "--out", outFile); err != nil {
		t.Fatalf("export: %v", err)
	}
	data, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatalf("read export: %v", err)
	}
	if !strings.Contains(string(data), "hello &lt;world&gt;") {
		t.Errorf("HTML was not escaped:\n%s", data)
	}
}

func TestSessionsImportPreservesIDAndCwd(t *testing.T) {
	agentDir, root := testSessionRoot(t)
	sourceDir := t.TempDir()
	sourcePath := filepath.Join(sourceDir, "source.jsonl")
	source, err := pi.CreateSession(sourcePath, pi.NewSessionHeader("99999999-1111-7222-8333-444455556666", "/tmp/imported", time.Now()))
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if _, err := source.AppendMessage(pi.NewUserMessage("imported")); err != nil {
		t.Fatalf("AppendMessage: %v", err)
	}
	source.Close()

	if _, _, err := runSessions(t, agentDir, root, "import", sourcePath); err != nil {
		t.Fatalf("import: %v", err)
	}
	targetDir := filepath.Join(root, pi.SessionDirName("/tmp/imported"))
	files, err := os.ReadDir(targetDir)
	if err != nil || len(files) != 1 {
		t.Fatalf("target dir = %v, %v", files, err)
	}
	imported, err := pi.ReadSession(filepath.Join(targetDir, files[0].Name()))
	if err != nil {
		t.Fatalf("read imported: %v", err)
	}
	if imported.Header().ID != "99999999-1111-7222-8333-444455556666" || imported.Header().Cwd != "/tmp/imported" {
		t.Errorf("header = %+v", imported.Header())
	}
	// Importing again without --force fails.
	if _, _, err := runSessions(t, agentDir, root, "import", sourcePath); !errors.Is(err, ErrUsage) {
		t.Errorf("second import err = %v", err)
	}
	if _, _, err := runSessions(t, agentDir, root, "import", sourcePath, "--force"); err != nil {
		t.Errorf("force import: %v", err)
	}
}

func TestParseSessionFlags(t *testing.T) {
	flags, positional, err := parseRunFlags([]string{"-c", "-p", "task"})
	if err != nil || !flags.Continue || len(positional) != 1 || positional[0] != "task" {
		t.Fatalf("continue: %+v %v %v", flags, positional, err)
	}
	flags, positional, err = parseRunFlags([]string{"--resume", "aaaaaaaa-1111-7222-8333-444455556666", "-p", "task"})
	if err != nil || flags.Resume != "aaaaaaaa-1111-7222-8333-444455556666" || len(positional) != 1 {
		t.Fatalf("resume id: %+v %v %v", flags, positional, err)
	}
	flags, positional, err = parseRunFlags([]string{"--resume", "-p", "task"})
	if err != nil || !flags.ResumeSet || flags.Resume != "" || len(positional) != 1 {
		t.Fatalf("resume latest: %+v %v %v", flags, positional, err)
	}
	flags, _, err = parseRunFlags([]string{"--fork"})
	if err != nil || !flags.Fork {
		t.Fatalf("fork: %+v %v", flags, err)
	}
	if _, _, err := parseRunFlags([]string{"-c", "--resume"}); !errors.Is(err, ErrUsage) {
		t.Errorf("mutual exclusion err = %v", err)
	}
}

func TestResolveSessionTargets(t *testing.T) {
	root := filepath.Join(t.TempDir(), "sessions")
	oldTime := time.Date(2026, 12, 11, 1, 0, 0, 0, time.Local)
	newTime := time.Date(2026, 12, 11, 2, 0, 0, 0, time.Local)
	oldPath := makeSession(t, root, "/tmp/proj", "11111111-2222-7333-8444-555566667777", oldTime, pi.NewUserMessage("old"))
	newPath := makeSession(t, root, "/tmp/proj", "88888888-2222-7333-8444-555566667777", newTime, pi.NewUserMessage("new"))

	latest, err := latestSessionForCwd(root, "/tmp/proj")
	if err != nil || latest != newPath {
		t.Errorf("latest = %q, %v; want %q", latest, err, newPath)
	}
	found, err := findSessionRef(root, "11111111")
	if err != nil || found != oldPath {
		t.Errorf("find by prefix = %q, %v", found, err)
	}
	if _, err := findSessionRef(root, "missing"); !errors.Is(err, ErrUsage) {
		t.Errorf("missing ref err = %v", err)
	}
	// Ambiguous prefix matches both ids.
	if _, err := findSessionRef(root, "2222"); !errors.Is(err, ErrUsage) {
		t.Errorf("ambiguous ref err = %v", err)
	}
	if _, err := latestSessionForCwd(root, "/tmp/other"); !errors.Is(err, ErrUsage) {
		t.Errorf("missing cwd err = %v", err)
	}
}
