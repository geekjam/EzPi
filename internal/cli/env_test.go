package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// clearEnvVars blanks every variable `ezpi env` reports so host settings do
// not leak into the golden output.
func clearEnvVars(t *testing.T) {
	t.Helper()
	for _, name := range envValueVars {
		t.Setenv(name, "")
	}
	for _, name := range envSecretVars {
		t.Setenv(name, "")
	}
}

// envFixture builds an agent directory with settings.json, models.json,
// auth.json and ezpi.json; mcp.json, keybindings.json and trust.json stay
// missing.
func envFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	copyFixture(t, filepath.Join("..", "..", "testdata", "models", "custom-provider.json"), filepath.Join(dir, "models.json"))
	settings := fmt.Sprintf(`{
  "defaultProvider": "anthropic-proxy",
  "defaultModel": "claude-sonnet-5",
  "shellPath": %q,
  "packages": ["npm:@juicesharp/rpiv-ask-user-question"]
}
`, filepath.Join(dir, "bin", "bash"))
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(settings), 0o644); err != nil {
		t.Fatal(err)
	}
	auth := `{"local":{"type":"api_key","key":"$LOCAL_KEY"},"literal":{"type":"api_key","key":"sk-test-secret-key-1234"}}`
	if err := os.WriteFile(filepath.Join(dir, "auth.json"), []byte(auth), 0o600); err != nil {
		t.Fatal(err)
	}
	ezpi := `{"bash_timeout_s": 90, "extensions": {"config": {"ask-user-question": {"collapseKey": "ctrl+]"}}}}`
	if err := os.WriteFile(filepath.Join(dir, "ezpi.json"), []byte(ezpi), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestEnvGolden(t *testing.T) {
	clearEnvVars(t)
	t.Setenv("VISUAL", "vim")
	t.Setenv("HTTP_PROXY", "http://proxy:8080")
	t.Setenv("ANTHROPIC_API_KEY", "sk-env-secret-0000")
	dir := envFixture(t)
	err, out, _ := runCommand(t, []string{"env", "--agent-dir", dir}, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := normalizeDoctorOutput(out.String(), dir)
	compareGolden(t, filepath.Join("testdata", "env.golden"), got)
}

func TestEnvJSON(t *testing.T) {
	clearEnvVars(t)
	t.Setenv("VISUAL", "vim")
	t.Setenv("OPENAI_API_KEY", "sk-env-secret-0000")
	dir := envFixture(t)
	err, out, _ := runCommand(t, []string{"env", "--agent-dir", dir, "--json"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		Version string `json:"version"`
		Paths   struct {
			AgentDir         string `json:"agent_dir"`
			AgentDirSource   string `json:"agent_dir_source"`
			SessionDir       string `json:"session_dir"`
			SessionDirSource string `json:"session_dir_source"`
			Files            []struct {
				Name   string `json:"name"`
				Path   string `json:"path"`
				Status string `json:"status"`
			} `json:"files"`
		} `json:"paths"`
		Settings    map[string]any                                 `json:"settings"`
		Ezpi        map[string]any                                 `json:"ezpi"`
		Auth        []struct{ Provider, Type, Source, Key string } `json:"auth"`
		Environment []map[string]any                               `json:"environment"`
	}
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatalf("json: %v\n%s", err, out.String())
	}
	if payload.Paths.AgentDir != dir || payload.Paths.AgentDirSource != "--agent-dir" {
		t.Fatalf("agent dir = %q (%q)", payload.Paths.AgentDir, payload.Paths.AgentDirSource)
	}
	if payload.Paths.SessionDir != filepath.Join(dir, "sessions") || payload.Paths.SessionDirSource != "default" {
		t.Fatalf("session dir = %q (%q)", payload.Paths.SessionDir, payload.Paths.SessionDirSource)
	}
	if len(payload.Paths.Files) != 7 {
		t.Fatalf("files = %d", len(payload.Paths.Files))
	}
	status := map[string]string{}
	for _, file := range payload.Paths.Files {
		status[file.Name] = file.Status
	}
	for _, name := range []string{"settings.json", "models.json", "auth.json", "ezpi.json"} {
		if status[name] != "present" {
			t.Fatalf("%s status = %q", name, status[name])
		}
	}
	for _, name := range []string{"mcp.json", "keybindings.json", "trust.json"} {
		if status[name] != "missing" {
			t.Fatalf("%s status = %q", name, status[name])
		}
	}
	if payload.Settings["defaultThinkingLevel"] != "high" {
		t.Fatalf("defaultThinkingLevel = %v", payload.Settings["defaultThinkingLevel"])
	}
	compaction, _ := payload.Settings["compaction"].(map[string]any)
	if compaction == nil || compaction["reserveTokens"] != float64(65536) {
		t.Fatalf("compaction = %v", payload.Settings["compaction"])
	}
	if payload.Ezpi["bash_timeout_s"] != float64(90) || payload.Ezpi["windows_utf8"] != true {
		t.Fatalf("ezpi = %v", payload.Ezpi)
	}
	if strings.Contains(out.String(), "sk-test-secret-key-1234") || strings.Contains(out.String(), "sk-env-secret-0000") {
		t.Fatalf("output leaks a secret: %s", out.String())
	}
	literal := ""
	for _, cred := range payload.Auth {
		if cred.Provider == "literal" {
			literal = cred.Key
		}
	}
	if literal != "sk-t…1234" {
		t.Fatalf("literal key = %q", literal)
	}
	env := map[string]map[string]any{}
	for _, variable := range payload.Environment {
		name, _ := variable["name"].(string)
		env[name] = variable
	}
	if env["VISUAL"]["value"] != "vim" || env["VISUAL"]["set"] != true {
		t.Fatalf("VISUAL = %v", env["VISUAL"])
	}
	if _, hasValue := env["OPENAI_API_KEY"]["value"]; hasValue {
		t.Fatalf("secret variable has a value: %v", env["OPENAI_API_KEY"])
	}
	if env["OPENAI_API_KEY"]["set"] != true || env["OPENAI_API_KEY"]["secret"] != true {
		t.Fatalf("OPENAI_API_KEY = %v", env["OPENAI_API_KEY"])
	}
	if env["EDITOR"]["set"] != false {
		t.Fatalf("EDITOR = %v", env["EDITOR"])
	}
}

func TestEnvMissingAndErrors(t *testing.T) {
	clearEnvVars(t)
	dir := t.TempDir()
	err, out, _ := runCommand(t, []string{"env", "--agent-dir", dir}, nil)
	if err != nil {
		t.Fatalf("missing files must not fail: %v", err)
	}
	text := out.String()
	if !strings.Contains(text, "missing") || !strings.Contains(text, "no credentials") {
		t.Fatalf("output = %q", text)
	}

	bad := t.TempDir()
	if writeErr := os.WriteFile(filepath.Join(bad, "settings.json"), []byte(`{"a": `), 0o644); writeErr != nil {
		t.Fatal(writeErr)
	}
	err, out, _ = runCommand(t, []string{"env", "--agent-dir", bad}, nil)
	if err != nil {
		t.Fatalf("parse errors must not fail: %v", err)
	}
	text = out.String()
	if !strings.Contains(text, "error") || !strings.Contains(text, "settings.json") {
		t.Fatalf("output = %q", text)
	}
}

func TestEnvSources(t *testing.T) {
	clearEnvVars(t)
	agentDir := t.TempDir()
	sessionDir := filepath.Join(t.TempDir(), "sessions")
	settings := fmt.Sprintf(`{"sessionDir": %q}`, sessionDir)
	if err := os.WriteFile(filepath.Join(agentDir, "settings.json"), []byte(settings), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EZPI_AGENT_DIR", agentDir)

	err, out, _ := runCommand(t, []string{"env", "--json"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		Paths struct {
			AgentDir         string `json:"agent_dir"`
			AgentDirSource   string `json:"agent_dir_source"`
			SessionDir       string `json:"session_dir"`
			SessionDirSource string `json:"session_dir_source"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatalf("json: %v\n%s", err, out.String())
	}
	if payload.Paths.AgentDirSource != "EZPI_AGENT_DIR" {
		t.Fatalf("agent_dir_source = %q", payload.Paths.AgentDirSource)
	}
	if payload.Paths.SessionDir != sessionDir || payload.Paths.SessionDirSource != "settings.sessionDir" {
		t.Fatalf("session dir = %q (%q)", payload.Paths.SessionDir, payload.Paths.SessionDirSource)
	}
}

func TestEnvHelp(t *testing.T) {
	err, out, _ := runCommand(t, []string{"env", "--help"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Usage: ezpi env") {
		t.Fatalf("output = %q", out.String())
	}
}

func TestEnvUnexpectedArgument(t *testing.T) {
	err, _, _ := runCommand(t, []string{"env", "extra"}, nil)
	if !errors.Is(err, ErrUsage) || ExitCode(err) != 2 {
		t.Fatalf("err = %v exit = %d", err, ExitCode(err))
	}
}
