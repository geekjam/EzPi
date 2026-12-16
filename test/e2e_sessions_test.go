package test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geekjam/ezpi/internal/cli"
	"github.com/geekjam/ezpi/internal/pi"
)

const anthropicReplySSE = `event: message_start
data: {"type":"message_start","message":{"usage":{"input_tokens":10,"output_tokens":0}}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"ok"}}

event: content_block_stop
data: {"type":"content_block_stop","index":0}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":3}}

event: message_stop
data: {"type":"message_stop"}
`

// startLocalProvider serves a static Anthropic SSE reply.
func startLocalProvider(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "text/event-stream")
		_, _ = w.Write([]byte(anthropicReplySSE))
	}))
	t.Cleanup(server.Close)
	return server
}

// writeLocalAgentDir writes models.json and settings.json for the local server.
func writeLocalAgentDir(t *testing.T, baseURL string) string {
	t.Helper()
	agentDir := t.TempDir()
	models := `{
  "providers": {
    "local": {
      "api": "anthropic-messages",
      "baseUrl": "` + baseURL + `",
      "apiKey": "local-key",
      "models": [{"id": "test-model", "maxTokens": 1024}]
    }
  }
}`
	if err := os.WriteFile(filepath.Join(agentDir, "models.json"), []byte(models), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agentDir, "settings.json"), []byte(`{"defaultProvider":"local","defaultModel":"test-model"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	return agentDir
}

type runOutput struct {
	Stdout  string
	Session map[string]any
	Result  map[string]any
}

func runEZPI(t *testing.T, agentDir, sessionDir string, args ...string) runOutput {
	t.Helper()
	all := append(append([]string{}, args...), "--agent-dir", agentDir, "--session-dir", sessionDir)
	var out, errOut bytes.Buffer
	if err := cli.Run(context.Background(), all, cli.Streams{
		In: strings.NewReader(""), Out: &out, Err: &errOut,
	}); err != nil {
		t.Fatalf("ezpi %v: %v\nstderr: %s", args, err, errOut.String())
	}
	output := runOutput{Stdout: out.String()}
	if strings.Contains(strings.Join(args, " "), "--json") {
		for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
			var event map[string]any
			if err := json.Unmarshal([]byte(line), &event); err != nil {
				t.Fatalf("event line %q: %v", line, err)
			}
			switch event["type"] {
			case "session":
				output.Session = event
			case "result":
				output.Result = event
			}
		}
		if output.Session == nil || output.Result == nil {
			t.Fatalf("missing session/result event:\n%s", out.String())
		}
	}
	return output
}

func readSessionEntries(t *testing.T, path string) []*pi.Entry {
	t.Helper()
	session, err := pi.ReadSession(path)
	if err != nil {
		t.Fatalf("ReadSession(%s): %v", path, err)
	}
	return session.Entries()
}

func TestE2ESessionsContinueResumeFork(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	server := startLocalProvider(t)
	agentDir := writeLocalAgentDir(t, server.URL)
	sessionDir := filepath.Join(t.TempDir(), "sessions")

	// Two consecutive headless runs create one session with a system, user,
	// and assistant message. The first run's session file is the target of
	// everything that follows.
	first := runEZPI(t, agentDir, sessionDir, "-p", "--json", "first task")
	firstPath, _ := first.Session["path"].(string)
	if firstPath == "" {
		t.Fatalf("session event = %#v", first.Session)
	}
	if first.Session["resumed"] != false {
		t.Errorf("first run resumed = %v", first.Session["resumed"])
	}
	// system + user + assistant (usage is reported to the interface, not
	// written into the session or the context).
	if entries := readSessionEntries(t, firstPath); len(entries) != 3 {
		t.Fatalf("first run entries = %d, want 3", len(entries))
	}

	// -c continues the most recent session for this directory.
	continued := runEZPI(t, agentDir, sessionDir, "-c", "-p", "--json", "second task")
	if continued.Session["path"] != firstPath || continued.Session["resumed"] != true {
		t.Errorf("continue session = %#v", continued.Session)
	}
	entries := readSessionEntries(t, firstPath)
	if len(entries) != 5 {
		t.Fatalf("continued entries = %d, want 5", len(entries))
	}
	if entries[3].Message.Role != pi.RoleUser || entries[4].Message.Role != pi.RoleAssistant {
		t.Errorf("continued entry roles = %s/%s", entries[4].Message.Role, entries[5].Message.Role)
	}

	// --resume ID resumes the same file.
	session, err := pi.ReadSession(firstPath)
	if err != nil {
		t.Fatalf("ReadSession: %v", err)
	}
	id := session.Header().ID
	resumed := runEZPI(t, agentDir, sessionDir, "--resume", id, "-p", "--json", "third task")
	if resumed.Session["path"] != firstPath || resumed.Session["resumed"] != true {
		t.Errorf("resume session = %#v", resumed.Session)
	}
	if entries := readSessionEntries(t, firstPath); len(entries) != 7 {
		t.Fatalf("resumed entries = %d, want 7", len(entries))
	}

	// --fork copies the branch into a new session with parentSession set.
	forked := runEZPI(t, agentDir, sessionDir, "--fork", "-p", "--json", "forked task")
	forkPath, _ := forked.Session["path"].(string)
	if forkPath == "" || forkPath == firstPath {
		t.Fatalf("fork session = %#v", forked.Session)
	}
	fork, err := pi.ReadSession(forkPath)
	if err != nil {
		t.Fatalf("ReadSession fork: %v", err)
	}
	if fork.Header().ParentSession != firstPath {
		t.Errorf("parentSession = %q, want %q", fork.Header().ParentSession, firstPath)
	}
	if entries := fork.Entries(); len(entries) != 9 {
		t.Errorf("fork entries = %d, want 9 (7 copied + user + assistant)", len(entries))
	}
	if entries := readSessionEntries(t, firstPath); len(entries) != 7 {
		t.Errorf("original session changed: %d entries", len(entries))
	}

	// The file tree groups sessions by cwd: exactly one directory for this
	// working directory, holding two session files plus one state directory
	// per session.
	sessionRootDir := filepath.Join(sessionDir, pi.SessionDirName(cwd))
	files, err := os.ReadDir(sessionRootDir)
	if err != nil {
		t.Fatalf("session dir: %v", err)
	}
	var names, stateDirs []string
	for _, file := range files {
		if file.IsDir() {
			stateDirs = append(stateDirs, file.Name())
			continue
		}
		if strings.HasSuffix(file.Name(), ".jsonl") {
			names = append(names, file.Name())
		}
	}
	if len(names) != 2 {
		t.Errorf("session files = %v, want 2", names)
	}
	for _, name := range stateDirs {
		for _, want := range []string{"context.json", "journal.jsonl"} {
			if _, err := os.Stat(filepath.Join(sessionRootDir, name, want)); err != nil {
				t.Errorf("state file missing in %s: %v", name, err)
			}
		}
	}
	if len(stateDirs) != 2 {
		t.Errorf("state dirs = %v, want 2", stateDirs)
	}
}
