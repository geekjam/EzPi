package mcp

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geekjam/ezpi/internal/config"
)

func TestConnectRegistersTools(t *testing.T) {
	manager, warnings := Connect(context.Background(), map[string]*config.MCPServer{
		"fake": stdioServer(t),
	}, t.TempDir(), 65536)
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	defer manager.Close()

	tools := manager.Tools()
	if len(tools) != 2 {
		t.Fatalf("tools = %d, want 2", len(tools))
	}
	if tools[0].Name() != "fake_echo" || tools[1].Name() != "fake_fail" {
		t.Fatalf("names = %q, %q", tools[0].Name(), tools[1].Name())
	}
	if tools[0].Description() != "echo text back" {
		t.Errorf("description = %q", tools[0].Description())
	}
	if tools[1].Description() != "always fails" {
		t.Errorf("description = %q", tools[1].Description())
	}
	fallback := &agentTool{server: "s", remote: Tool{Name: "x", Description: "  "}}
	if fallback.Description() != "MCP tool x from server s" {
		t.Errorf("fallback description = %q", fallback.Description())
	}
	if schema := tools[1].InputSchema(); schema["type"] != "object" {
		t.Errorf("schema = %#v", schema)
	}

	result, err := tools[0].Call(context.Background(), map[string]any{"text": "hi"})
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if result.Text != "echo: hi" || result.IsError {
		t.Errorf("result = %+v", result)
	}

	failure, err := tools[1].Call(context.Background(), nil)
	if err != nil {
		t.Fatalf("Call fail: %v", err)
	}
	if !failure.IsError || failure.Text != "boom" {
		t.Errorf("failure = %+v", failure)
	}

	servers := manager.Servers()
	if len(servers) != 1 || servers[0].Name != "fake" || servers[0].Prefix != "fake" || servers[0].Tools != 2 {
		t.Errorf("servers = %+v", servers)
	}

	if err := manager.Close(); err != nil {
		t.Errorf("first Close: %v", err)
	}
	if err := manager.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
}

func TestConnectSkipsDisabledAndReportsFailures(t *testing.T) {
	disabled := false
	manager, warnings := Connect(context.Background(), map[string]*config.MCPServer{
		"good": stdioServer(t),
		"bad":  {Command: filepath.Join(t.TempDir(), "definitely-missing-mcp-server")},
		"off":  {Command: "ignored", Enabled: &disabled},
	}, t.TempDir(), 0)
	defer manager.Close()

	if len(warnings) != 1 || !strings.Contains(warnings[0], `mcp server "bad"`) {
		t.Fatalf("warnings = %v", warnings)
	}
	if tools := manager.Tools(); len(tools) != 2 {
		t.Errorf("tools = %d, want the good server's 2", len(tools))
	}
	servers := manager.Servers()
	if len(servers) != 1 || servers[0].Name != "good" {
		t.Errorf("servers = %+v", servers)
	}
}

func TestConnectWithoutServers(t *testing.T) {
	manager, warnings := Connect(context.Background(), nil, t.TempDir(), 0)
	defer manager.Close()
	if len(warnings) != 0 || len(manager.Tools()) != 0 || len(manager.Servers()) != 0 {
		t.Fatalf("manager = %+v, warnings = %v", manager, warnings)
	}
}

func TestToolName(t *testing.T) {
	long := strings.Repeat("s", 70)
	cases := []struct {
		server string
		tool   string
		want   string
	}{
		{"fake", "echo", "fake_echo"},
		{"z-word", "read.file", "z-word_read_file"},
		{"my server", "my/tool", "my_server_my_tool"},
		{"中文", "工具", "_____"},
		{long, "x", long[:64]},
	}
	for _, test := range cases {
		if got := ToolName(test.server, test.tool); got != test.want {
			t.Errorf("ToolName(%q, %q) = %q, want %q", test.server, test.tool, got, test.want)
		}
	}
	if got := ToolName(long, "x"); len(got) != maxToolNameLen {
		t.Errorf("long name length = %d, want %d", len(got), maxToolNameLen)
	}
}

func TestUniqueToolName(t *testing.T) {
	used := map[string]bool{"bash": true}
	first := uniqueToolName("bash", used)
	if first != "bash-2" {
		t.Errorf("first = %q", first)
	}
	used[first] = true
	if second := uniqueToolName("bash", used); second != "bash-3" {
		t.Errorf("second = %q", second)
	}

	base := strings.Repeat("a", maxToolNameLen)
	used = map[string]bool{base: true}
	got := uniqueToolName(base, used)
	if len(got) != maxToolNameLen || !strings.HasSuffix(got, "-2") {
		t.Errorf("truncated suffix = %q (%d)", got, len(got))
	}
}

func TestAgentToolTruncatesResult(t *testing.T) {
	manager, _ := Connect(context.Background(), map[string]*config.MCPServer{
		"fake": stdioServer(t),
	}, t.TempDir(), 10)
	defer manager.Close()

	result, err := manager.Tools()[0].Call(context.Background(), map[string]any{"text": strings.Repeat("x", 100)})
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if !strings.Contains(result.Text, "[truncated") {
		t.Errorf("result was not truncated: %q", result.Text)
	}
}
