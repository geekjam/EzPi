package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/geekjam/ezpi/internal/config"
	"github.com/geekjam/ezpi/internal/ext"
)

func TestStartExtensionsLoadsBuiltinAndRespectsDisabled(t *testing.T) {
	cfg := &config.EzpiConfig{
		Extensions: config.Extensions{Enabled: true, TimeoutS: 5, Config: map[string]map[string]any{}},
	}
	host, warnings, err := startExtensions(cfg, nil, ext.Options{AgentDir: t.TempDir(), Mode: "test"})
	if err != nil {
		t.Fatalf("startExtensions: %v", err)
	}
	defer host.Close()
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	names := host.ToolNames()
	if len(names) != 1 || names[0] != "ask_user_question" {
		t.Fatalf("tools = %v", names)
	}

	cfg.Extensions.Disabled = []string{"ask-user-question"}
	host2, _, err := startExtensions(cfg, nil, ext.Options{AgentDir: t.TempDir(), Mode: "test"})
	if err != nil {
		t.Fatalf("startExtensions: %v", err)
	}
	defer host2.Close()
	if names := host2.ToolNames(); len(names) != 0 {
		t.Fatalf("disabled extension still loaded: %v", names)
	}
}

func TestStartExtensionsLoadsUserFiles(t *testing.T) {
	dir := t.TempDir()
	extDir := filepath.Join(dir, "extensions")
	if err := os.MkdirAll(extDir, 0o755); err != nil {
		t.Fatal(err)
	}
	source := `export default function (pi) {
  pi.registerTool({
    name: "greet",
    description: "say hello",
    promptSnippet: "Say hello",
    parameters: { type: "object" },
    async execute() { return { text: "hello" }; },
  });
}
`
	if err := os.WriteFile(filepath.Join(extDir, "greet.js"), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := &config.EzpiConfig{Extensions: config.Extensions{Enabled: true, TimeoutS: 5}}
	host, warnings, err := startExtensions(cfg, nil, ext.Options{
		AgentDir:     dir,
		ExtensionDir: extDir,
		Mode:         "test",
	})
	if err != nil {
		t.Fatalf("startExtensions: %v", err)
	}
	defer host.Close()
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	lines := promptExtensionLines(host)
	if len(lines) != 2 {
		t.Fatalf("lines = %+v", lines)
	}
	if lines[0].Name != "ask_user_question" || lines[1].Name != "greet" || lines[1].Snippet != "Say hello" {
		t.Fatalf("lines = %+v", lines)
	}
}

func TestExtensionHooksNilHost(t *testing.T) {
	if extensionHooks(nil) != nil {
		t.Fatal("a run without extensions must not install hooks")
	}
}
