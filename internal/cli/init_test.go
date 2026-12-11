package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func runInit(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out, errOut bytes.Buffer
	err := Run(context.Background(), append([]string{"init"}, args...), Streams{
		In: strings.NewReader(""), Out: &out, Err: &errOut,
	})
	return out.String(), err
}

// writeInitSource builds a pi-shaped agent directory to copy from.
func writeInitSource(t *testing.T) string {
	t.Helper()
	source := t.TempDir()
	files := map[string]string{
		"settings.json":                     `{"defaultProvider":"p"}`,
		"models.json":                       `{"providers":{}}`,
		"auth.json":                         `{"p":{"type":"api_key","key":"secret"}}`,
		"mcp.json":                          `{"servers":{}}`,
		"trust.json":                        `{}`,
		"keybindings.json":                  `{}`,
		"ezpi.json":                         `{"meter":false}`,
		"AGENTS.md":                         "instructions",
		"skills/foo/SKILL.md":               "---\nname: foo\ndescription: d\n---\nbody\n",
		"skills/foo/.git/config":            "[core]",
		"prompts/review.md":                 "---\ndescription: r\n---\nreview\n",
		"themes/mine.json":                  `{"name":"mine"}`,
		"sessions/--p--/s.jsonl":            "{\"type\":\"session\"}\n",
		"extensions/big/index.js":           "x",
		"models-store.json":                 "{}",
		"settings.json.bak-20260101-000000": "{}",
	}
	for name, content := range files {
		path := filepath.Join(source, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return source
}

func TestInitCreatesAgentDir(t *testing.T) {
	agentDir := filepath.Join(t.TempDir(), "agent")
	out, err := runInit(t, "--agent-dir", agentDir)
	if err != nil {
		t.Fatalf("init: %v", err)
	}
	for _, name := range []string{"skills", "prompts", "themes"} {
		info, statErr := os.Stat(filepath.Join(agentDir, name))
		if statErr != nil || !info.IsDir() {
			t.Errorf("%s missing: %v", name, statErr)
		}
	}
	data, readErr := os.ReadFile(filepath.Join(agentDir, "settings.json"))
	if readErr != nil {
		t.Fatalf("settings.json: %v", readErr)
	}
	if strings.TrimSpace(string(data)) != "{}" {
		t.Errorf("settings.json = %q, want {}", data)
	}
	if !strings.Contains(out, agentDir) {
		t.Errorf("output does not mention the agent dir:\n%s", out)
	}
}

func TestInitFromCopiesConfigurationOnly(t *testing.T) {
	source := writeInitSource(t)
	agentDir := filepath.Join(t.TempDir(), "agent")
	if _, err := runInit(t, "--agent-dir", agentDir, "--from", source); err != nil {
		t.Fatalf("init --from: %v", err)
	}
	for _, name := range []string{
		"settings.json", "models.json", "auth.json", "mcp.json", "trust.json",
		"keybindings.json", "ezpi.json", "AGENTS.md",
		"skills/foo/SKILL.md", "prompts/review.md", "themes/mine.json",
	} {
		if _, err := os.Stat(filepath.Join(agentDir, filepath.FromSlash(name))); err != nil {
			t.Errorf("%s was not copied: %v", name, err)
		}
	}
	for _, name := range []string{"sessions", "extensions", "models-store.json", "settings.json.bak-20260101-000000", "skills/foo/.git"} {
		if _, err := os.Stat(filepath.Join(agentDir, filepath.FromSlash(name))); !os.IsNotExist(err) {
			t.Errorf("%s must not be copied (err %v)", name, err)
		}
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(agentDir, "auth.json"))
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Errorf("auth.json mode = %04o, want 0600", perm)
		}
	}
}

func TestInitKeepsExistingFilesUnlessForced(t *testing.T) {
	source := writeInitSource(t)
	agentDir := t.TempDir()
	existing := filepath.Join(agentDir, "settings.json")
	if err := os.WriteFile(existing, []byte(`{"keep":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := runInit(t, "--agent-dir", agentDir, "--from", source)
	if err != nil {
		t.Fatalf("init: %v", err)
	}
	data, _ := os.ReadFile(existing)
	if strings.TrimSpace(string(data)) != `{"keep":true}` {
		t.Errorf("settings.json was overwritten: %q", data)
	}
	if !strings.Contains(out, "skipped") {
		t.Errorf("output does not report the skip:\n%s", out)
	}
	if _, err := runInit(t, "--agent-dir", agentDir, "--from", source, "--force"); err != nil {
		t.Fatalf("init --force: %v", err)
	}
	data, _ = os.ReadFile(existing)
	if strings.TrimSpace(string(data)) != `{"defaultProvider":"p"}` {
		t.Errorf("settings.json was not overwritten: %q", data)
	}
	backups, err := filepath.Glob(existing + ".bak-*")
	if err != nil || len(backups) != 1 {
		t.Errorf("backups = %v (err %v), want one", backups, err)
	}
}

func TestInitDryRunWritesNothing(t *testing.T) {
	source := writeInitSource(t)
	agentDir := filepath.Join(t.TempDir(), "agent")
	out, err := runInit(t, "--agent-dir", agentDir, "--from", source, "--dry-run")
	if err != nil {
		t.Fatalf("init --dry-run: %v", err)
	}
	if _, err := os.Stat(agentDir); !os.IsNotExist(err) {
		t.Fatalf("dry run created %s (err %v)", agentDir, err)
	}
	if !strings.Contains(out, "would copy") {
		t.Errorf("dry run output:\n%s", out)
	}
}

func TestInitRejectsSameSourceAndTarget(t *testing.T) {
	agentDir := t.TempDir()
	if _, err := runInit(t, "--agent-dir", agentDir, "--from", agentDir); err == nil {
		t.Fatal("expected an error when source and target are the same")
	}
}

func TestInitHelp(t *testing.T) {
	out, err := runInit(t, "--help")
	if err != nil {
		t.Fatalf("init --help: %v", err)
	}
	if !strings.Contains(out, "--from-pi") {
		t.Errorf("help text:\n%s", out)
	}
}
