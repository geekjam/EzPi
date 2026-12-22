package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geekjam/ezpi/internal/provider"
)

// writeTestPNG writes a small opaque PNG for attachment tests.
func writeTestPNG(t *testing.T, path string) {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x * 20), G: 0x80, B: 0x40, A: 0xff})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestParseRunFlagsImageAndNoFlags(t *testing.T) {
	flags, positional, err := parseRunFlags([]string{"-p", "-i", "a.png", "-i=b.png", "--image", "c.png", "question"})
	if err != nil {
		t.Fatalf("parseRunFlags: %v", err)
	}
	if !flags.Print || len(flags.Images) != 3 ||
		flags.Images[0] != "a.png" || flags.Images[1] != "b.png" || flags.Images[2] != "c.png" {
		t.Errorf("flags = %+v", flags)
	}
	if len(positional) != 1 || positional[0] != "question" {
		t.Errorf("positional = %v", positional)
	}
	if _, _, err := parseRunFlags([]string{"-i"}); !errors.Is(err, ErrUsage) {
		t.Errorf("missing image value error = %v", err)
	}

	flags, _, err = parseRunFlags([]string{"-p", "--no-session", "--no-mcp", "hi"})
	if err != nil || !flags.NoSession || !flags.NoMCP {
		t.Errorf("flags = %+v, err = %v", flags, err)
	}
	if _, _, err := parseRunFlags([]string{"-p", "--no-session", "-c", "hi"}); !errors.Is(err, ErrUsage) {
		t.Errorf("--no-session with -c error = %v", err)
	}
}

func TestRunHelpMentionsImageFlags(t *testing.T) {
	var out bytes.Buffer
	err := Run(context.Background(), []string{"-p", "--help"}, Streams{In: strings.NewReader(""), Out: &out, Err: &bytes.Buffer{}})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	for _, want := range []string{"-i, --image PATH", "--no-session", "--no-mcp"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("help missing %q:\n%s", want, out.String())
		}
	}
}

func TestRunWithImageFlag(t *testing.T) {
	t.Setenv("EZPI_NESTED", "")
	var requestBody map[string]any
	var rawBody []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawBody, _ = io.ReadAll(r.Body)
		_ = json.Unmarshal(rawBody, &requestBody)
		w.Header().Set("content-type", "text/event-stream")
		_, _ = w.Write([]byte(testAnthropicSSE))
	}))
	defer server.Close()

	agentDir := writeAgentDirModel(t, server.URL, `{"id": "test-model", "maxTokens": 1024, "reasoning": true, "input": ["text", "image"]}`, "")
	dir := t.TempDir()
	first := filepath.Join(dir, "one.png")
	second := filepath.Join(dir, "two.png")
	writeTestPNG(t, first)
	writeTestPNG(t, second)

	var out, errOut bytes.Buffer
	err := Run(context.Background(), []string{"-p", "what is this", "-i", first, "-i", second, "--agent-dir", agentDir}, Streams{
		In: strings.NewReader(""), Out: &out, Err: &errOut,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if out.String() != "Hello from local\n" {
		t.Errorf("stdout = %q", out.String())
	}
	messages, _ := requestBody["messages"].([]any)
	if len(messages) == 0 {
		t.Fatalf("request has no messages: %#v", requestBody)
	}
	user, _ := messages[0].(map[string]any)
	blocks, _ := user["content"].([]any)
	if len(blocks) != 3 {
		t.Fatalf("user blocks = %#v, want text + 2 images", blocks)
	}
	text, _ := blocks[0].(map[string]any)
	wantText := "<file name=\"" + first + "\"></file>\n<file name=\"" + second + "\"></file>\nwhat is this"
	if text["text"] != wantText {
		t.Errorf("text block = %q, want %q", text["text"], wantText)
	}
	for i := 1; i <= 2; i++ {
		imageBlock, _ := blocks[i].(map[string]any)
		if imageBlock["type"] != "image" {
			t.Errorf("block %d = %#v, want an image", i, imageBlock)
		}
		source, _ := imageBlock["source"].(map[string]any)
		if source["media_type"] != "image/png" || source["data"] == "" {
			t.Errorf("image source %d = %#v", i, source)
		}
		if strings.Contains(out.String()+errOut.String(), fmt.Sprint(source["data"])) {
			t.Errorf("image data leaked into the -p output")
		}
	}
	if !strings.Contains(string(rawBody), "ezpi --no-session --no-mcp -i ") ||
		!strings.Contains(string(rawBody), "Use multiple -i flags for multiple images") {
		t.Errorf("request has no image hint: %s", rawBody)
	}
}

func TestRunWithImageFlagAndNoText(t *testing.T) {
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
	imagePath := filepath.Join(t.TempDir(), "shot.png")
	writeTestPNG(t, imagePath)

	var out, errOut bytes.Buffer
	err := Run(context.Background(), []string{"-p", "-i", imagePath, "--agent-dir", agentDir}, Streams{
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
	if text["text"] != "<file name=\""+imagePath+"\"></file>" {
		t.Errorf("text block = %q", text["text"])
	}
}

func TestRunImageFlagErrors(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.Header().Set("content-type", "text/event-stream")
		_, _ = w.Write([]byte(testAnthropicSSE))
	}))
	defer server.Close()
	agentDir := writeAgentDir(t, server.URL)
	dir := t.TempDir()
	textPath := filepath.Join(dir, "note.txt")
	if err := os.WriteFile(textPath, []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(dir, "missing.png")

	cases := []struct {
		name string
		path string
		want string
	}{
		{"missing", missing, "file not found: " + missing},
		{"text", textPath, "not an image file: " + textPath},
		{"directory", dir, "not an image file: " + dir},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			err := Run(context.Background(), []string{"-p", "look", "-i", tc.path, "--agent-dir", agentDir}, Streams{
				In: strings.NewReader(""), Out: &out, Err: &errOut,
			})
			if err == nil {
				t.Fatal("expected an error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %q, want %q", err.Error(), tc.want)
			}
			if ExitCode(err) != 1 {
				t.Errorf("exit code = %d, want 1", ExitCode(err))
			}
			if out.Len() != 0 {
				t.Errorf("prompt was sent: %q", out.String())
			}
		})
	}
	if requests != 0 {
		t.Errorf("provider received %d requests", requests)
	}
}

func TestImageFlagsRequirePrint(t *testing.T) {
	for _, args := range [][]string{
		{"-i", "shot.png"},
		{"--no-session"},
		{"--no-mcp"},
	} {
		err := Run(context.Background(), args, Streams{In: strings.NewReader(""), Out: &bytes.Buffer{}, Err: &bytes.Buffer{}})
		if !errors.Is(err, ErrUsage) {
			t.Errorf("%v: err = %v, want ErrUsage", args, err)
		}
	}
}

func TestRunNoSessionLeavesNoFiles(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = new(bytes.Buffer).ReadFrom(r.Body)
		w.Header().Set("content-type", "text/event-stream")
		_, _ = w.Write([]byte(testAnthropicSSE))
	}))
	defer server.Close()
	agentDir := writeAgentDir(t, server.URL)
	sessionDir := t.TempDir()

	var out, errOut bytes.Buffer
	err := Run(context.Background(), []string{
		"-p", "--json", "--no-session", "--session-dir", sessionDir, "--agent-dir", agentDir, "hi",
	}, Streams{In: strings.NewReader(""), Out: &out, Err: &errOut})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if entries, readErr := os.ReadDir(sessionDir); readErr != nil || len(entries) != 0 {
		t.Errorf("session dir was written: %v, %v", entries, readErr)
	}
	path := ""
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var event map[string]any
		if json.Unmarshal([]byte(line), &event) == nil && event["type"] == "session" {
			path, _ = event["path"].(string)
		}
	}
	if path == "" {
		t.Fatalf("no session event path in %q", out.String())
	}
	if strings.HasPrefix(path, sessionDir) {
		t.Errorf("session path = %q, want it outside the session dir", path)
	}
	if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
		t.Errorf("ephemeral session file still exists: %s (%v)", path, statErr)
	}
}

func TestRunNoMCPSkipsServers(t *testing.T) {
	var requestBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw := new(bytes.Buffer)
		_, _ = raw.ReadFrom(r.Body)
		_ = json.Unmarshal(raw.Bytes(), &requestBody)
		w.Header().Set("content-type", "text/event-stream")
		_, _ = w.Write([]byte(testAnthropicSSE))
	}))
	defer server.Close()
	agentDir := writeAgentDir(t, server.URL)
	mcpConfig := `{"mcpServers": {"ghost": {"command": "ezpi-no-such-mcp-server-xyz"}}}`
	if err := os.WriteFile(filepath.Join(agentDir, "mcp.json"), []byte(mcpConfig), 0o644); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	err := Run(context.Background(), []string{"-p", "--no-mcp", "--agent-dir", agentDir, "hi"}, Streams{
		In: strings.NewReader(""), Out: &out, Err: &errOut,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if strings.Contains(errOut.String(), "mcp server") || strings.Contains(errOut.String(), "ghost") {
		t.Errorf("stderr = %q, want no MCP warning", errOut.String())
	}
	if strings.Contains(fmt.Sprint(requestBody), "ghost") {
		t.Errorf("request mentions the skipped MCP server")
	}

	// Without --no-mcp the same mcp.json produces the connection warning.
	var out2, errOut2 bytes.Buffer
	err = Run(context.Background(), []string{"-p", "--agent-dir", agentDir, "hi"}, Streams{
		In: strings.NewReader(""), Out: &out2, Err: &errOut2,
	})
	if err != nil {
		t.Fatalf("Run without --no-mcp: %v", err)
	}
	if !strings.Contains(errOut2.String(), `mcp server "ghost"`) {
		t.Errorf("stderr = %q, want the ghost MCP warning", errOut2.String())
	}
}

func TestRunNestedPromptOmitsImageHint(t *testing.T) {
	var requestBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw := new(bytes.Buffer)
		_, _ = raw.ReadFrom(r.Body)
		_ = json.Unmarshal(raw.Bytes(), &requestBody)
		w.Header().Set("content-type", "text/event-stream")
		_, _ = w.Write([]byte(testAnthropicSSE))
	}))
	defer server.Close()
	agentDir := writeAgentDir(t, server.URL)
	t.Setenv("EZPI_NESTED", "1")

	var out, errOut bytes.Buffer
	err := Run(context.Background(), []string{"-p", "--agent-dir", agentDir, "hi"}, Streams{
		In: strings.NewReader(""), Out: &out, Err: &errOut,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if strings.Contains(fmt.Sprint(requestBody), "ezpi --no-session --no-mcp -i") {
		t.Errorf("nested run still carries the image hint")
	}
}

func TestBashEnvInjectsNestedMarkerAndAgentDir(t *testing.T) {
	env := bashEnv("sid", "/s.jsonl", "/c.json", "prov", "model", provider.ThinkingOff, "/agent-dir")
	if env[envNested] != "1" {
		t.Errorf("env[%s] = %q, want 1", envNested, env[envNested])
	}
	if env[envAgentDir] != "/agent-dir" {
		t.Errorf("env[%s] = %q, want /agent-dir", envAgentDir, env[envAgentDir])
	}
	for _, key := range []string{"PI_SESSION_ID", "PI_SESSION_FILE", "PI_CONTEXT_FILE", "PI_PROVIDER", "PI_MODEL", "AI_AGENT", "EZPI_CODING_AGENT"} {
		if env[key] == "" {
			t.Errorf("env[%s] is missing", key)
		}
	}
}
