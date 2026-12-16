package test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geekjam/ezpi/internal/cli"
	"github.com/geekjam/ezpi/internal/pi"
)

// captureProvider wraps the static Anthropic provider and records the last
// request body so tests can assert what reached the model.
func captureProvider(t *testing.T) (baseURL string, body *string) {
	t.Helper()
	last := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(r.Body)
		last = buf.String()
		w.Header().Set("content-type", "text/event-stream")
		_, _ = w.Write([]byte(anthropicReplySSE))
	}))
	t.Cleanup(server.Close)
	return server.URL, &last
}

func writeProject(t *testing.T, withTrust bool, agentDir string) string {
	t.Helper()
	project := t.TempDir()
	if err := os.MkdirAll(filepath.Join(project, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	skillDir := filepath.Join(project, ".ezpi", "skills", "project-helper")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	skill := "---\nname: project-helper\ndescription: Project-only skill for the e2e test.\n---\n# Helper\n"
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(skill), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(project, ".ezpi", "prompts"), 0o755); err != nil {
		t.Fatal(err)
	}
	prompt := "---\ndescription: Project review\n---\nReview ${1:-everything}.\n"
	if err := os.WriteFile(filepath.Join(project, ".ezpi", "prompts", "review.md"), []byte(prompt), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "AGENTS.md"), []byte("PROJECT RULE 42\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	trust := map[string]bool{project: withTrust}
	payload, err := json.Marshal(trust)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agentDir, "trust.json"), payload, 0o644); err != nil {
		t.Fatal(err)
	}
	return project
}

func writeUserSkill(t *testing.T, agentDir string) {
	t.Helper()
	dir := filepath.Join(agentDir, "skills", "user-helper")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "---\nname: user-helper\ndescription: User-level skill for the e2e test.\n---\n"
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func runCapture(t *testing.T, agentDir, sessionDir string, args ...string) (string, string) {
	t.Helper()
	all := append([]string{"--agent-dir", agentDir, "--session-dir", sessionDir}, args...)
	var out, errOut bytes.Buffer
	if err := cli.Run(context.Background(), all, cli.Streams{
		In: strings.NewReader(""), Out: &out, Err: &errOut,
	}); err != nil {
		t.Fatalf("ezpi %v: %v\nstderr: %s", args, err, errOut.String())
	}
	return out.String(), errOut.String()
}

func TestE2EResourcesTrustAndSkills(t *testing.T) {
	baseURL, requestBody := captureProvider(t)
	agentDir := writeLocalAgentDir(t, baseURL)
	writeUserSkill(t, agentDir)
	project := writeProject(t, true, agentDir)
	t.Chdir(project)
	sessionDir := t.TempDir()

	runCapture(t, agentDir, sessionDir, "-p", "--json", "hello")
	if !strings.Contains(*requestBody, "PROJECT RULE 42") {
		t.Errorf("trusted project instructions missing from the request:\n%s", *requestBody)
	}
	for _, want := range []string{"user-helper", "project-helper", "Project-only skill"} {
		if !strings.Contains(*requestBody, want) {
			t.Errorf("skill list missing %q:\n%s", want, *requestBody)
		}
	}

	// ezpi skills lists both scopes, and the template is discovered.
	output, stderr := runCapture(t, agentDir, sessionDir, "skills", "--json")
	var listing struct {
		Skills []struct {
			Name  string `json:"name"`
			Scope string `json:"scope"`
		} `json:"skills"`
	}
	if err := json.Unmarshal([]byte(output), &listing); err != nil {
		t.Fatalf("skills JSON: %v\n%s", err, output)
	}
	scopes := map[string]string{}
	for _, skill := range listing.Skills {
		scopes[skill.Name] = skill.Scope
	}
	if scopes["user-helper"] != "user" || scopes["project-helper"] != "project" {
		t.Fatalf("skills = %v (stderr %s)", scopes, stderr)
	}

	templates, warnings := pi.DiscoverPrompts([]pi.PromptDir{{Dir: filepath.Join(project, ".ezpi", "prompts"), Scope: "project"}})
	if len(warnings) != 0 || len(templates) != 1 {
		t.Fatalf("templates = %+v warnings = %v", templates, warnings)
	}
	if got := pi.ExpandTemplate(&templates[0], `"the diff"`); !strings.Contains(got, "Review the diff.") {
		t.Errorf("template expansion = %q", got)
	}
}

func TestE2EResourcesUntrusted(t *testing.T) {
	baseURL, requestBody := captureProvider(t)
	agentDir := writeLocalAgentDir(t, baseURL)
	writeUserSkill(t, agentDir)
	project := writeProject(t, false, agentDir)
	t.Chdir(project)
	sessionDir := t.TempDir()

	_, stderr := runCapture(t, agentDir, sessionDir, "-p", "--json", "hello")
	if strings.Contains(*requestBody, "PROJECT RULE 42") || strings.Contains(*requestBody, "project-helper") {
		t.Errorf("untrusted project resources leaked into the request:\n%s", *requestBody)
	}
	if !strings.Contains(*requestBody, "user-helper") {
		t.Errorf("user skill should still load:\n%s", *requestBody)
	}
	if !strings.Contains(stderr, "not trusted") {
		t.Errorf("stderr should explain the trust decision: %q", stderr)
	}

	output, _ := runCapture(t, agentDir, sessionDir, "skills", "--json")
	if strings.Contains(output, "project-helper") {
		t.Errorf("untrusted project skill listed: %s", output)
	}
}

func TestE2EMCPCallAndList(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			ID     *int            `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if request.ID == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		result := map[string]any{}
		switch request.Method {
		case "initialize":
			result = map[string]any{
				"protocolVersion": "2025-06-18",
				"serverInfo":      map[string]any{"name": "e2e-mcp", "version": "1.0"},
			}
		case "tools/list":
			result = map[string]any{"tools": []map[string]any{
				{"name": "echo", "description": "echo text"},
			}}
		case "tools/call":
			var params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			}
			_ = json.Unmarshal(request.Params, &params)
			result = map[string]any{"content": []map[string]any{
				{"type": "text", "text": fmt.Sprintf("echo: %v", params.Arguments["text"])},
			}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": *request.ID, "result": result})
	}))
	defer server.Close()

	agentDir := t.TempDir()
	mcpConfig := fmt.Sprintf(`{"mcpServers":{"fake":{"url":%q,"description":"e2e server"}}}`, server.URL+"/mcp")
	if err := os.WriteFile(filepath.Join(agentDir, "mcp.json"), []byte(mcpConfig), 0o644); err != nil {
		t.Fatal(err)
	}
	sessionDir := t.TempDir()

	output, _ := runCapture(t, agentDir, sessionDir, "mcp", "list")
	if !strings.Contains(output, "ready") || !strings.Contains(output, "1 tool") {
		t.Fatalf("mcp list = %q", output)
	}
	output, _ = runCapture(t, agentDir, sessionDir, "mcp", "tools", "fake")
	if !strings.Contains(output, "echo") {
		t.Fatalf("mcp tools = %q", output)
	}
	output, _ = runCapture(t, agentDir, sessionDir, "mcp", "call", "fake", "echo", "--args", `{"text":"hi"}`)
	if !strings.Contains(output, "echo: hi") {
		t.Fatalf("mcp call = %q", output)
	}

	// add/remove round-trip on the same file.
	runCapture(t, agentDir, sessionDir, "mcp", "add", "local", "--description", "local server", "--", "true")
	configData, err := os.ReadFile(filepath.Join(agentDir, "mcp.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(configData), `"local"`) || !strings.Contains(string(configData), `"true"`) {
		t.Fatalf("mcp.json = %s", configData)
	}
	runCapture(t, agentDir, sessionDir, "mcp", "remove", "local")
	configData, _ = os.ReadFile(filepath.Join(agentDir, "mcp.json"))
	if strings.Contains(string(configData), `"local"`) {
		t.Fatalf("mcp.json after remove = %s", configData)
	}
}
