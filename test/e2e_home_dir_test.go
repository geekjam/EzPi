package test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geekjam/ezpi/internal/cli"
	"github.com/geekjam/ezpi/internal/pi"
)

// setTestHome points the OS home directory at dir and clears the agent/pi
// environment overrides so the default ~/.ezpi path is exercised.
func setTestHome(t *testing.T, dir string) {
	t.Helper()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("HOMEDRIVE", "")
	t.Setenv("HOMEPATH", "")
	t.Setenv("EZPI_AGENT_DIR", "")
	t.Setenv("PI_CODING_AGENT_DIR", "")
	t.Setenv("EZPI_SESSION_DIR", "")
	t.Setenv("PI_CODING_AGENT_SESSION_DIR", "")
}

// writeHomeAgentDir writes models.json and settings.json into <home>/.ezpi.
func writeHomeAgentDir(t *testing.T, home, baseURL string) string {
	t.Helper()
	agentDir := filepath.Join(home, ".ezpi")
	if err := os.MkdirAll(agentDir, 0o755); err != nil {
		t.Fatal(err)
	}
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

func runJSON(t *testing.T, args ...string) (session map[string]any, stdout string) {
	t.Helper()
	var out, errOut bytes.Buffer
	if err := cli.Run(context.Background(), args, cli.Streams{
		In: strings.NewReader(""), Out: &out, Err: &errOut,
	}); err != nil {
		t.Fatalf("ezpi %v: %v\nstderr: %s", args, err, errOut.String())
	}
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var event map[string]any
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("event line %q: %v", line, err)
		}
		if event["type"] == "session" {
			session = event
		}
	}
	if session == nil {
		t.Fatalf("missing session event:\n%s", out.String())
	}
	return session, out.String()
}

// TestE2EDefaultAgentDirIsEzp is the core of task 015: without flags or
// environment overrides, ezpi reads ~/.ezpi and writes sessions plus state
// under ~/.ezpi/sessions/--<cwd>--/.
func TestE2EDefaultAgentDirIsEzp(t *testing.T) {
	home := t.TempDir()
	setTestHome(t, home)
	server := startLocalProvider(t)
	agentDir := writeHomeAgentDir(t, home, server.URL)

	session, _ := runJSON(t, "-p", "--json", "say hi")
	path, _ := session["path"].(string)
	id, _ := session["id"].(string)
	if !strings.HasPrefix(filepath.Clean(path), filepath.Join(agentDir, "sessions")) {
		t.Fatalf("session path = %q, want it under %s", path, filepath.Join(agentDir, "sessions"))
	}
	if filepath.Base(filepath.Dir(path)) != pi.SessionDirName(mustGetwd(t)) {
		t.Errorf("project session dir = %q", filepath.Base(filepath.Dir(path)))
	}
	stateDir := filepath.Join(filepath.Dir(path), id)
	for _, name := range []string{"context.json", "journal.jsonl"} {
		if _, err := os.Stat(filepath.Join(stateDir, name)); err != nil {
			t.Errorf("%s missing: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(agentDir, "ezpi")); !os.IsNotExist(err) {
		t.Errorf("legacy <agent-dir>/ezpi must not be created (err %v)", err)
	}
}

// TestE2EInitFromPi copies the configuration of a pi agent directory and
// leaves its sessions behind.
func TestE2EInitFromPi(t *testing.T) {
	home := t.TempDir()
	setTestHome(t, home)
	legacy := filepath.Join(home, ".pi", "agent")
	if err := os.MkdirAll(filepath.Join(legacy, "sessions", "--p--"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(legacy, "skills", "helper"), 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"settings.json":          `{"defaultProvider":"local"}`,
		"models.json":            `{"providers":{}}`,
		"auth.json":              `{"local":{"type":"api_key","key":"k"}}`,
		"skills/helper/SKILL.md": "---\nname: helper\ndescription: d\n---\n",
		"sessions/--p--/s.jsonl": "{\"type\":\"session\"}\n",
	}
	for name, content := range files {
		path := filepath.Join(legacy, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var out, errOut bytes.Buffer
	if err := cli.Run(context.Background(), []string{"init", "--from-pi"}, cli.Streams{
		In: strings.NewReader(""), Out: &out, Err: &errOut,
	}); err != nil {
		t.Fatalf("init --from-pi: %v\nstderr: %s", err, errOut.String())
	}
	target := filepath.Join(home, ".ezpi")
	for _, name := range []string{"settings.json", "models.json", "auth.json", "skills/helper/SKILL.md"} {
		if _, err := os.Stat(filepath.Join(target, filepath.FromSlash(name))); err != nil {
			t.Errorf("%s was not copied: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(target, "sessions")); !os.IsNotExist(err) {
		t.Errorf("sessions must not be copied (err %v)", err)
	}
}

// TestE2EPiEnvAliases keeps the documented PI_* aliases working.
func TestE2EPiEnvAliases(t *testing.T) {
	server := startLocalProvider(t)
	agentDir := writeLocalAgentDir(t, server.URL)
	sessionDir := filepath.Join(t.TempDir(), "pi-sessions")
	t.Setenv("EZPI_AGENT_DIR", "")
	t.Setenv("EZPI_SESSION_DIR", "")
	t.Setenv("PI_CODING_AGENT_DIR", agentDir)
	t.Setenv("PI_CODING_AGENT_SESSION_DIR", sessionDir)

	session, _ := runJSON(t, "-p", "--json", "say hi")
	path, _ := session["path"].(string)
	if !strings.HasPrefix(filepath.Clean(path), filepath.Join(sessionDir, pi.SessionDirName(mustGetwd(t)))) {
		t.Fatalf("session path = %q, want it under %s", path, sessionDir)
	}
}

func mustGetwd(t *testing.T) string {
	t.Helper()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	return cwd
}
