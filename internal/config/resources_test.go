package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestLoadKeybindings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keybindings.json")
	content := `{
  "$schema": "https://pi.dev/schemas/keybindings.schema.json",
  "app.session.new": "ctrl+shift+n",
  "app.session.tree": ["ctrl+shift+t", "alt+shift+t"],
  "tui.altScreen.pageUp": [],
  "future.action": 3
}`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	k, err := LoadKeybindings(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := k.Bindings["$schema"]; ok {
		t.Error("$schema must be ignored")
	}
	if got := k.Bindings["app.session.new"]; !reflect.DeepEqual(got, []string{"ctrl+shift+n"}) {
		t.Errorf("single binding = %v", got)
	}
	want := []string{"ctrl+shift+t", "alt+shift+t"}
	if got := k.Bindings["app.session.tree"]; !reflect.DeepEqual(got, want) {
		t.Errorf("list binding = %v", got)
	}
	if got, ok := k.Bindings["tui.altScreen.pageUp"]; !ok || len(got) != 0 {
		t.Errorf("empty list = %v ok=%v", got, ok)
	}
	if _, ok := k.Bindings["future.action"]; ok {
		t.Error("non string/list values must be ignored")
	}
}

func TestLoadKeybindingsMissing(t *testing.T) {
	k, err := LoadKeybindings(filepath.Join(t.TempDir(), "keybindings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(k.Bindings) != 0 {
		t.Fatalf("bindings = %v", k.Bindings)
	}
}

func TestMCPWriteBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mcp.json")
	content := `{
  "mcpServers": {
    "keep": {
      "command": "keep-server",
      "args": ["--x"],
      "exposure": "direct"
    },
  },
  "futureKey": 1
}`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := LoadMCP(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Servers) != 1 || c.Servers["keep"].Command != "keep-server" {
		t.Fatalf("servers = %+v", c.Servers)
	}
	enabled := false
	c.Add("new", &MCPServer{
		URL:         "https://example.invalid/mcp",
		Headers:     map[string]string{"Authorization": "Bearer ${DOCS_TOKEN}"},
		Description: "docs",
		Timeout:     30,
		Enabled:     &enabled,
	})
	if c.Remove("keep") != true {
		t.Fatal("Remove should report true")
	}
	if c.Remove("absent") {
		t.Fatal("Remove should report false")
	}
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}

	reloaded, err := LoadMCP(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := reloaded.Servers["keep"]; ok {
		t.Error("removed server still present")
	}
	server := reloaded.Servers["new"]
	if server == nil {
		t.Fatal("new server missing")
	}
	if server.URL != "https://example.invalid/mcp" || server.Timeout != 30 || server.Enabled == nil || *server.Enabled {
		t.Errorf("server = %+v", server)
	}
	if server.Headers["Authorization"] != "Bearer ${DOCS_TOKEN}" {
		t.Errorf("headers = %v", server.Headers)
	}
	if _, ok := reloaded.raw["futureKey"]; !ok {
		t.Error("unknown top level key was dropped")
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "keep-server") {
		t.Error("removed server still in the file")
	}
	backups, _ := filepath.Glob(path + ".bak-*")
	if len(backups) != 1 {
		t.Fatalf("backups = %v", backups)
	}
}

func TestTrustReadWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "trust.json")
	dir := filepath.Join(t.TempDir(), "project")
	if err := os.WriteFile(path, []byte(`{"`+strings.ReplaceAll(dir, `\`, `\\`)+`": false, "other": true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	tr, err := LoadTrust(path)
	if err != nil {
		t.Fatal(err)
	}
	trusted, ok := tr.Lookup(dir)
	if !ok || trusted {
		t.Fatalf("lookup = %v ok=%v", trusted, ok)
	}
	if _, ok := tr.Lookup(filepath.Join(dir, "..")); ok {
		t.Error("unknown directory should not be found")
	}
	tr.Set(dir, true)
	if err := tr.Save(); err != nil {
		t.Fatal(err)
	}

	reloaded, err := LoadTrust(path)
	if err != nil {
		t.Fatal(err)
	}
	if trusted, ok := reloaded.Lookup(dir); !ok || !trusted {
		t.Fatalf("after save lookup = %v ok=%v", trusted, ok)
	}
	if trusted, ok := reloaded.Lookup("other"); !ok || !trusted {
		t.Fatalf("other lookup = %v ok=%v", trusted, ok)
	}
}

func TestTrustWindowsCaseInsensitive(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("case-insensitive path matching is Windows only")
	}
	path := filepath.Join(t.TempDir(), "trust.json")
	if err := os.WriteFile(path, []byte(`{"C:\\Work\\Proj": true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	tr, err := LoadTrust(path)
	if err != nil {
		t.Fatal(err)
	}
	if trusted, ok := tr.Lookup(`c:\work\proj`); !ok || !trusted {
		t.Fatalf("lookup = %v ok=%v", trusted, ok)
	}
}

func TestTrustLookupClosest(t *testing.T) {
	path := filepath.Join(t.TempDir(), "trust.json")
	root := filepath.Join(t.TempDir(), "repo")
	child := filepath.Join(root, "sub", "pkg")
	if err := os.MkdirAll(child, 0o755); err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(map[string]bool{root: true, child: false})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	tr, err := LoadTrust(path)
	if err != nil {
		t.Fatal(err)
	}
	if trusted, ok := tr.LookupClosest(filepath.Join(root, "sub", "other")); !ok || !trusted {
		t.Fatalf("ancestor lookup = %v ok=%v", trusted, ok)
	}
	if trusted, ok := tr.LookupClosest(child); !ok || trusted {
		t.Fatalf("closest decision = %v ok=%v", trusted, ok)
	}
	if _, ok := tr.LookupClosest(filepath.Join(t.TempDir(), "elsewhere")); ok {
		t.Fatal("unrelated directory matched")
	}
}

func TestHasProjectResources(t *testing.T) {
	dir := t.TempDir()
	if HasProjectResources(dir) {
		t.Fatal("empty directory must not require trust")
	}
	if err := os.MkdirAll(filepath.Join(dir, ".ezpi"), 0o755); err != nil {
		t.Fatal(err)
	}
	if HasProjectResources(dir) {
		t.Fatal("a bare .ezpi directory must not require trust")
	}
	if err := os.MkdirAll(filepath.Join(dir, ".ezpi", "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".ezpi", "skills", "README.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !HasProjectResources(dir) {
		t.Fatal("project skills must require trust")
	}
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "AGENTS.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !HasProjectResources(other) {
		t.Fatal("project instructions must require trust")
	}
}
