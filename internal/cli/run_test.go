package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseRunFlags(t *testing.T) {
	flags, positional, err := parseRunFlags([]string{"-p", "--json", "--model", "p/m", "task", "--thinking=high"})
	if err != nil {
		t.Fatalf("parseRunFlags: %v", err)
	}
	if !flags.Print || !flags.JSON || flags.Model != "p/m" || flags.Thinking != "high" {
		t.Errorf("flags = %+v", flags)
	}
	if len(positional) != 1 || positional[0] != "task" {
		t.Errorf("positional = %v", positional)
	}

	if _, _, err := parseRunFlags([]string{"--model"}); !errors.Is(err, ErrUsage) {
		t.Errorf("missing value error = %v", err)
	}
	if _, _, err := parseRunFlags([]string{"--nope"}); !errors.Is(err, ErrUsage) {
		t.Errorf("unknown flag error = %v", err)
	}

	_, positional, err = parseRunFlags([]string{"--", "-p", "text"})
	if err != nil || len(positional) != 2 || positional[0] != "-p" {
		t.Errorf("dashdash: %v %v", positional, err)
	}

	flags, _, err = parseRunFlags([]string{"--use-theme", "dark", "--resume", "abc12345"})
	if err != nil {
		t.Fatalf("parseRunFlags theme/resume: %v", err)
	}
	if flags.UseTheme != "dark" || flags.Resume != "abc12345" || !flags.ResumeSet {
		t.Errorf("flags = %+v", flags)
	}
}

func TestJSONWithoutPrintIsUsageError(t *testing.T) {
	err := Run(context.Background(), []string{"--json", "hello"}, Streams{In: strings.NewReader(""), Out: &bytes.Buffer{}, Err: &bytes.Buffer{}})
	if !errors.Is(err, ErrUsage) {
		t.Fatalf("err = %v", err)
	}
}

func TestRunWithoutPrintRequiresTerminal(t *testing.T) {
	err := Run(context.Background(), []string{"hello"}, Streams{In: strings.NewReader(""), Out: &bytes.Buffer{}, Err: &bytes.Buffer{}})
	if !errors.Is(err, ErrUsage) {
		t.Fatalf("err = %v", err)
	}
}

func TestRunWithoutTaskIsUsageError(t *testing.T) {
	err := Run(context.Background(), []string{"-p"}, Streams{In: strings.NewReader(""), Out: &bytes.Buffer{}, Err: &bytes.Buffer{}})
	if !errors.Is(err, ErrUsage) {
		t.Fatalf("err = %v", err)
	}
}

func TestRunPrintHelp(t *testing.T) {
	var out bytes.Buffer
	err := Run(context.Background(), []string{"-p", "--help"}, Streams{In: strings.NewReader(""), Out: &out, Err: &bytes.Buffer{}})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !strings.Contains(out.String(), "Usage: ezpi -p") {
		t.Errorf("help = %q", out.String())
	}
}

const testAnthropicSSE = `event: message_start
data: {"type":"message_start","message":{"usage":{"input_tokens":10,"output_tokens":0}}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hello from local"}}

event: content_block_stop
data: {"type":"content_block_stop","index":0}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":3}}

event: message_stop
data: {"type":"message_stop"}
`

func writeAgentDir(t *testing.T, baseURL string) string {
	t.Helper()
	return writeAgentDirWithOverrides(t, baseURL, "")
}

// writeAgentDirWithOverrides builds the local-provider agent dir, optionally
// with a modelOverrides entry for test-model (empty means none).
func writeAgentDirWithOverrides(t *testing.T, baseURL, overrides string) string {
	t.Helper()
	// reasoning: true matches what ezpi setup / ezpi models add write.
	return writeAgentDirModel(t, baseURL, `{"id": "test-model", "maxTokens": 1024, "reasoning": true}`, overrides)
}

// writeAgentDirModel builds the local-provider agent dir with a custom model
// entry, e.g. one that sets "reasoning": true.
func writeAgentDirModel(t *testing.T, baseURL, modelEntry, overrides string) string {
	t.Helper()
	agentDir := t.TempDir()
	overrideJSON := ""
	if overrides != "" {
		overrideJSON = `,
      "modelOverrides": ` + overrides
	}
	models := fmt.Sprintf(`{
  "providers": {
    "local": {
      "api": "anthropic-messages",
      "baseUrl": %q,
      "apiKey": "local-key",
      "models": [%s]%s
    }
  }
}`, baseURL, modelEntry, overrideJSON)
	if err := os.WriteFile(filepath.Join(agentDir, "models.json"), []byte(models), 0o644); err != nil {
		t.Fatal(err)
	}
	settings := `{"defaultProvider":"local","defaultModel":"test-model"}`
	if err := os.WriteFile(filepath.Join(agentDir, "settings.json"), []byte(settings), 0o644); err != nil {
		t.Fatal(err)
	}
	return agentDir
}

func TestRunHeadlessWithLocalProvider(t *testing.T) {
	var requestBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if r.Header.Get("x-api-key") != "local-key" {
			t.Errorf("api key = %q", r.Header.Get("x-api-key"))
		}
		raw := new(bytes.Buffer)
		_, _ = raw.ReadFrom(r.Body)
		_ = json.Unmarshal(raw.Bytes(), &requestBody)
		w.Header().Set("content-type", "text/event-stream")
		_, _ = w.Write([]byte(testAnthropicSSE))
	}))
	defer server.Close()

	agentDir := writeAgentDir(t, server.URL)
	var out, errOut bytes.Buffer
	err := Run(context.Background(), []string{"-p", "say hello", "--agent-dir", agentDir}, Streams{
		In: strings.NewReader(""), Out: &out, Err: &errOut,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if out.String() != "Hello from local\n" {
		t.Errorf("stdout = %q", out.String())
	}
	if errOut.Len() != 0 {
		t.Errorf("stderr = %q", errOut.String())
	}
	if requestBody["model"] != "test-model" || requestBody["stream"] != true {
		t.Errorf("request = %#v", requestBody)
	}
	// The environment block reaches the provider request: executablePath and
	// DetectLanguage are wired in buildAgent (task 038).
	system, _ := requestBody["system"].(string)
	if !strings.Contains(system, "- executable: ") {
		t.Errorf("system prompt is missing the executable line:\n%s", system)
	}
	if !strings.Contains(system, "- skills dir: ") {
		t.Errorf("system prompt is missing the skills dir line:\n%s", system)
	}
	if !strings.Contains(system, "- cwd: ") {
		t.Errorf("system prompt is missing the cwd line:\n%s", system)
	}
	// The session event path uses pi's directory naming under the agent dir.
	if !strings.Contains(out.String(), "Hello") {
		t.Errorf("unexpected output")
	}
}

func TestRunHeadlessAppliesModelOverrides(t *testing.T) {
	var requestBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" {
			t.Errorf("path = %q", r.URL.Path)
		}
		raw := new(bytes.Buffer)
		_, _ = raw.ReadFrom(r.Body)
		_ = json.Unmarshal(raw.Bytes(), &requestBody)
		w.Header().Set("content-type", "text/event-stream")
		_, _ = w.Write([]byte(testAnthropicSSE))
	}))
	defer server.Close()

	// maxTokens is above the thinking budget so the assertion is not masked by
	// the adapter raising max_tokens for the thinking block.
	agentDir := writeAgentDirWithOverrides(t, server.URL, `{"test-model": {"maxTokens": 20000}}`)
	var out, errOut bytes.Buffer
	if err := Run(context.Background(), []string{"-p", "say hello", "--agent-dir", agentDir}, Streams{
		In: strings.NewReader(""), Out: &out, Err: &errOut,
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := requestBody["max_tokens"]; got != float64(20000) {
		t.Errorf("max_tokens = %#v, want 20000 (modelOverrides not applied)", got)
	}
}

func TestRunHeadlessJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "text/event-stream")
		_, _ = w.Write([]byte(testAnthropicSSE))
	}))
	defer server.Close()

	agentDir := writeAgentDir(t, server.URL)
	var out, errOut bytes.Buffer
	err := Run(context.Background(), []string{"-p", "--json", "say hello", "--agent-dir", agentDir}, Streams{
		In: strings.NewReader(""), Out: &out, Err: &errOut,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) < 3 {
		t.Fatalf("events = %d:\n%s", len(lines), out.String())
	}
	var first, last map[string]any
	_ = json.Unmarshal([]byte(lines[0]), &first)
	_ = json.Unmarshal([]byte(lines[len(lines)-1]), &last)
	if first["type"] != "session" || first["schema"] != float64(1) {
		t.Errorf("session event = %#v", first)
	}
	if last["type"] != "result" || last["status"] != "ok" || last["summary"] != "Hello from local" {
		t.Errorf("result event = %#v", last)
	}
	sessionPath, _ := first["path"].(string)
	if !strings.Contains(sessionPath, "sessions") || !strings.HasSuffix(sessionPath, ".jsonl") {
		t.Errorf("session path = %q", sessionPath)
	}
	if _, err := os.Stat(filepath.Dir(sessionPath)); err != nil {
		t.Errorf("session directory missing: %v", err)
	}
	// The editable context and journal live in <session-id>/ next to the JSONL.
	sessionID, _ := first["id"].(string)
	stateDir := filepath.Join(filepath.Dir(sessionPath), sessionID)
	for _, name := range []string{"context.json", "journal.jsonl"} {
		if _, err := os.Stat(filepath.Join(stateDir, name)); err != nil {
			t.Errorf("state file missing: %v", err)
		}
	}
}

func TestRunUnknownModel(t *testing.T) {
	agentDir := writeAgentDir(t, "http://127.0.0.1:1")
	var out, errOut bytes.Buffer
	err := Run(context.Background(), []string{"-p", "hi", "--model", "nope", "--agent-dir", agentDir}, Streams{
		In: strings.NewReader(""), Out: &out, Err: &errOut,
	})
	if !errors.Is(err, ErrConfig) {
		t.Fatalf("err = %v, want ErrConfig", err)
	}
}

func TestRunHeadlessDefaultsToHighThinking(t *testing.T) {
	var requestBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw := new(bytes.Buffer)
		_, _ = raw.ReadFrom(r.Body)
		_ = json.Unmarshal(raw.Bytes(), &requestBody)
		w.Header().Set("content-type", "text/event-stream")
		_, _ = w.Write([]byte(testAnthropicSSE))
	}))
	defer server.Close()

	// No defaultThinkingLevel in settings.json: the default must be high, and
	// a reasoning model must get a thinking block with the high budget. The
	// model needs room for the 16384 budget plus the 1024 answer headroom
	// (task 036), so maxTokens is raised from the 1024 used by the other tests.
	agentDir := writeAgentDirModel(t, server.URL, `{"id": "test-model", "maxTokens": 32768, "reasoning": true}`, "")
	var out, errOut bytes.Buffer
	if err := Run(context.Background(), []string{"-p", "say hello", "--agent-dir", agentDir}, Streams{
		In: strings.NewReader(""), Out: &out, Err: &errOut,
	}); err != nil {
		t.Fatalf("Run: %v\nstderr: %s", err, errOut.String())
	}
	thinking, _ := requestBody["thinking"].(map[string]any)
	if thinking == nil || thinking["type"] != "enabled" {
		t.Fatalf("thinking = %#v", requestBody["thinking"])
	}
	if got := thinking["budget_tokens"]; got != float64(16384) {
		t.Errorf("budget_tokens = %#v, want 16384 (high)", got)
	}
}

func TestRunWarnsWhenModelLacksReasoning(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "text/event-stream")
		_, _ = w.Write([]byte(testAnthropicSSE))
	}))
	defer server.Close()

	// A model entry without "reasoning": true silently drops the thinking
	// level, so ezpi says so on stderr.
	agentDir := writeAgentDirModel(t, server.URL, `{"id": "test-model", "maxTokens": 1024}`, "")
	var out, errOut bytes.Buffer
	if err := Run(context.Background(), []string{"-p", "say hello", "--agent-dir", agentDir}, Streams{
		In: strings.NewReader(""), Out: &out, Err: &errOut,
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !strings.Contains(errOut.String(), `"reasoning": true`) {
		t.Errorf("stderr = %q", errOut.String())
	}
	// --thinking off is an explicit choice and stays quiet.
	errOut.Reset()
	if err := Run(context.Background(), []string{"-p", "--thinking", "off", "say hello", "--agent-dir", agentDir}, Streams{
		In: strings.NewReader(""), Out: &out, Err: &errOut,
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if errOut.Len() != 0 {
		t.Errorf("stderr with --thinking off = %q", errOut.String())
	}
}

// runHeadlessJSON runs one headless --json invocation and returns the
// session and result events.
func runHeadlessJSON(t *testing.T, args ...string) (session, result map[string]any) {
	t.Helper()
	var out, errOut bytes.Buffer
	if err := Run(context.Background(), args, Streams{In: strings.NewReader(""), Out: &out, Err: &errOut}); err != nil {
		t.Fatalf("Run %v: %v\nstderr: %s", args, err, errOut.String())
	}
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var event map[string]any
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("event line %q: %v", line, err)
		}
		switch event["type"] {
		case "session":
			session = event
		case "result":
			result = event
		}
	}
	if session == nil || result == nil {
		t.Fatalf("missing session/result event:\n%s", out.String())
	}
	return session, result
}

// seedIndex writes a memory page and an index that disagrees with the pages
// on disk (a ghost row and no row for the page), the state an interrupted
// append leaves behind.
func seedStaleMemory(t *testing.T, memoryDir string) {
	t.Helper()
	if err := os.MkdirAll(memoryDir, 0o755); err != nil {
		t.Fatal(err)
	}
	page := "# old\n\n- time: 2026-12-11T03:00:00Z\n- source: 4 messages\n\n## Gist\n\nold gist\n\n## Body\n\nold detail\n"
	if err := os.WriteFile(filepath.Join(memoryDir, "old.md"), []byte(page), 0o644); err != nil {
		t.Fatal(err)
	}
	stale := "# Memory index\n\n| page | source | gist |\n|---|---|---|\n" +
		"| [ghost](ghost.md) | 9 messages | gone |\n"
	if err := os.WriteFile(filepath.Join(memoryDir, "INDEX.md"), []byte(stale), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestRunHeadlessHealsStaleMemoryIndexAndForkCopiesPages pins task 035 at the
// CLI level: startup rebuilds a memory/INDEX.md that disagrees with the pages
// on disk, and --fork copies the source session's pages into the new session
// with a fresh index.
func TestRunHeadlessHealsStaleMemoryIndexAndForkCopiesPages(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "text/event-stream")
		_, _ = w.Write([]byte(testAnthropicSSE))
	}))
	defer server.Close()
	agentDir := writeAgentDir(t, server.URL)
	sessionDir := t.TempDir()

	session, _ := runHeadlessJSON(t, "-p", "--json", "first", "--agent-dir", agentDir, "--session-dir", sessionDir)
	id, _ := session["id"].(string)
	path, _ := session["path"].(string)
	if id == "" || path == "" {
		t.Fatalf("session event = %#v", session)
	}
	stateDir := filepath.Join(filepath.Dir(path), id)
	memoryDir := filepath.Join(stateDir, "memory")
	seedStaleMemory(t, memoryDir)

	// Resuming the session rebuilds the index before the run starts.
	runHeadlessJSON(t, "--resume", id, "-p", "--json", "second", "--agent-dir", agentDir, "--session-dir", sessionDir)
	index, err := os.ReadFile(filepath.Join(memoryDir, "INDEX.md"))
	if err != nil {
		t.Fatalf("index: %v", err)
	}
	if strings.Contains(string(index), "ghost") {
		t.Errorf("stale ghost row survived startup:\n%s", index)
	}
	if !strings.Contains(string(index), "[old](old.md)") || !strings.Contains(string(index), "old gist") {
		t.Errorf("index was not rebuilt from the page:\n%s", index)
	}

	// --fork copies the pages into the new session's own memory dir.
	forked, _ := runHeadlessJSON(t, "--fork", "-p", "--json", "forked", "--agent-dir", agentDir, "--session-dir", sessionDir)
	forkID, _ := forked["id"].(string)
	forkPath, _ := forked["path"].(string)
	if forkID == "" || forkID == id {
		t.Fatalf("fork session event = %#v", forked)
	}
	forkMemory := filepath.Join(filepath.Dir(forkPath), forkID, "memory")
	page, err := os.ReadFile(filepath.Join(forkMemory, "old.md"))
	if err != nil {
		t.Fatalf("forked page: %v", err)
	}
	if !strings.Contains(string(page), "old detail") {
		t.Errorf("forked page = %s", page)
	}
	forkIndex, err := os.ReadFile(filepath.Join(forkMemory, "INDEX.md"))
	if err != nil {
		t.Fatalf("forked index: %v", err)
	}
	if !strings.Contains(string(forkIndex), "[old](old.md)") || !strings.Contains(string(forkIndex), "old gist") {
		t.Errorf("forked index = %s", forkIndex)
	}
	// The source keeps its own page and index.
	sourcePage, err := os.ReadFile(filepath.Join(memoryDir, "old.md"))
	if err != nil || !strings.Contains(string(sourcePage), "old detail") {
		t.Errorf("source page changed: %v\n%s", err, sourcePage)
	}
}

func TestRunWithImageToken(t *testing.T) {
	var requestBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw := new(bytes.Buffer)
		_, _ = raw.ReadFrom(r.Body)
		_ = json.Unmarshal(raw.Bytes(), &requestBody)
		w.Header().Set("content-type", "text/event-stream")
		_, _ = w.Write([]byte(testAnthropicSSE))
	}))
	defer server.Close()

	agentDir := writeAgentDirModel(t, server.URL, `{"id": "test-model", "maxTokens": 1024, "reasoning": true, "input": ["text", "image"]}`, "")
	dir := t.TempDir()
	imagePath := filepath.Join(dir, "shot.png")
	writeTestPNG(t, imagePath)

	var out, errOut bytes.Buffer
	err := Run(context.Background(), []string{"-p", "look at @" + imagePath + " now", "--agent-dir", agentDir}, Streams{
		In: strings.NewReader(""), Out: &out, Err: &errOut,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	messages, _ := requestBody["messages"].([]any)
	if len(messages) == 0 {
		t.Fatalf("request has no messages: %#v", requestBody)
	}
	user, _ := messages[0].(map[string]any)
	blocks, _ := user["content"].([]any)
	if len(blocks) != 2 {
		t.Fatalf("user blocks = %#v, want text + image", blocks)
	}
	text, _ := blocks[0].(map[string]any)
	if !strings.Contains(text["text"].(string), "<file name=\""+imagePath+"\"></file>") {
		t.Errorf("text block = %#v", text)
	}
	if strings.Contains(text["text"].(string), "@"+imagePath) {
		t.Errorf("token left in prompt: %#v", text)
	}
	imageBlock, _ := blocks[1].(map[string]any)
	if imageBlock["type"] != "image" {
		t.Errorf("image block = %#v", imageBlock)
	}
	source, _ := imageBlock["source"].(map[string]any)
	if source["media_type"] != "image/png" || source["data"] == "" {
		t.Errorf("image source = %#v", source)
	}
	if strings.Contains(out.String()+errOut.String(), source["data"].(string)) {
		t.Errorf("image data leaked into the -p output")
	}
}

func TestRunWithMissingAttachPathFails(t *testing.T) {
	agentDir := writeAgentDir(t, "http://127.0.0.1:1")
	var out, errOut bytes.Buffer
	err := Run(context.Background(), []string{"-p", "look @definitely-missing.png", "--agent-dir", agentDir}, Streams{
		In: strings.NewReader(""), Out: &out, Err: &errOut,
	})
	if err == nil {
		t.Fatal("expected an error for a missing @path")
	}
	if !strings.Contains(err.Error(), "file not found: ") {
		t.Errorf("err = %q", err.Error())
	}
	if ExitCode(err) != 1 {
		t.Errorf("exit code = %d, want 1", ExitCode(err))
	}
	if out.Len() != 0 {
		t.Errorf("prompt was sent: %q", out.String())
	}
}

func TestRunNonVisionModelGetsPlaceholderForImage(t *testing.T) {
	var requestBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw := new(bytes.Buffer)
		_, _ = raw.ReadFrom(r.Body)
		_ = json.Unmarshal(raw.Bytes(), &requestBody)
		w.Header().Set("content-type", "text/event-stream")
		_, _ = w.Write([]byte(testAnthropicSSE))
	}))
	defer server.Close()

	// writeAgentDir omits "input", which models.json reads as text only.
	agentDir := writeAgentDir(t, server.URL)
	dir := t.TempDir()
	imagePath := filepath.Join(dir, "shot.png")
	writeTestPNG(t, imagePath)
	var out, errOut bytes.Buffer
	if err := Run(context.Background(), []string{"-p", "look @" + imagePath, "--agent-dir", agentDir}, Streams{
		In: strings.NewReader(""), Out: &out, Err: &errOut,
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	messages, _ := requestBody["messages"].([]any)
	user, _ := messages[0].(map[string]any)
	blocks, _ := user["content"].([]any)
	if len(blocks) != 2 {
		t.Fatalf("blocks = %#v, want the prompt text and the placeholder", blocks)
	}
	placeholder, _ := blocks[1].(map[string]any)
	if placeholder["type"] != "text" || placeholder["text"] != "(image omitted: model does not support images)" {
		t.Errorf("placeholder = %#v", placeholder)
	}
	for _, raw := range blocks {
		if block, _ := raw.(map[string]any); block["type"] == "image" {
			t.Errorf("non-vision model got an image block: %#v", block)
		}
	}
}
