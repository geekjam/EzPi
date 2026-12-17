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
