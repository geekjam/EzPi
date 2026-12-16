package test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/geekjam/ezpi/internal/agent"
	"github.com/geekjam/ezpi/internal/config"
	"github.com/geekjam/ezpi/internal/mcp"
	"github.com/geekjam/ezpi/internal/pi"
	"github.com/geekjam/ezpi/internal/prompt"
	"github.com/geekjam/ezpi/internal/provider"
	"github.com/geekjam/ezpi/internal/provider/fake"
	"github.com/geekjam/ezpi/internal/tool"
	"github.com/geekjam/ezpi/internal/tool/bash"
)

// TestMCPFakeServer is the fake stdio MCP server. The test binary re-executes
// itself with EZPI_MCP_HELPER=1 and speaks JSON-RPC on stdin/stdout.
func TestMCPFakeServer(t *testing.T) {
	if os.Getenv("EZPI_MCP_HELPER") != "1" {
		return
	}
	decoder := json.NewDecoder(os.Stdin)
	encoder := json.NewEncoder(os.Stdout)
	for {
		var request struct {
			ID     *int            `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := decoder.Decode(&request); err != nil {
			return
		}
		if request.ID == nil {
			continue // notifications/initialized
		}
		send := func(result any) {
			_ = encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": *request.ID, "result": result})
		}
		switch request.Method {
		case "initialize":
			send(map[string]any{
				"protocolVersion": mcp.ProtocolVersion,
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "e2e-fake", "version": "1.0"},
			})
		case "tools/list":
			send(map[string]any{"tools": []map[string]any{{
				"name":        "echo",
				"description": "echo text back",
				"inputSchema": map[string]any{"type": "object"},
			}}})
		case "tools/call":
			var call struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			}
			_ = json.Unmarshal(request.Params, &call)
			text, _ := call.Arguments["text"].(string)
			send(map[string]any{"content": []map[string]any{{"type": "text", "text": "echo: " + text}}})
		default:
			_ = encoder.Encode(map[string]any{
				"jsonrpc": "2.0", "id": *request.ID,
				"error": map[string]any{"code": -32601, "message": "unknown method " + request.Method},
			})
		}
	}
}

func fakeMCPServer() *config.MCPServer {
	return &config.MCPServer{
		Command: os.Args[0],
		Args:    []string{"-test.run=TestMCPFakeServer", "--"},
		Env:     map[string]string{"EZPI_MCP_HELPER": "1"},
	}
}

// TestAgentRunsMCPTool drives a full agent run in which the model calls a tool
// registered from a fake MCP server, then checks the next request carries the
// tool result and the system prompt describes the server.
func TestAgentRunsMCPTool(t *testing.T) {
	shell := resolveTestShell(t)
	dir := t.TempDir()
	ctx := context.Background()

	manager, warnings := mcp.Connect(ctx, map[string]*config.MCPServer{"fake": fakeMCPServer()}, dir, 65536)
	if len(warnings) != 0 {
		t.Fatalf("connect warnings = %v", warnings)
	}
	defer manager.Close()

	bashTool, err := bash.New(bash.Config{
		ShellPath:      shell,
		Dir:            dir,
		DefaultTimeout: 30 * time.Second,
		MaxOutputChars: 65536,
		OutputsDir:     t.TempDir(),
	})
	if err != nil {
		t.Fatalf("bash.New: %v", err)
	}
	sections, err := prompt.Build(prompt.Options{
		AgentDir: dir, Cwd: dir, MemoryDir: filepath.Join(dir, "memory"),
		MCP: []prompt.MCPServerInfo{{Name: "fake", Prefix: "fake", Tools: 1}},
	})
	if err != nil {
		t.Fatalf("prompt.Build: %v", err)
	}

	p := fake.New(
		fake.Step{ToolCalls: []provider.ToolCall{{
			ID: "call_1", Name: "fake_echo", Arguments: map[string]any{"text": "hello"},
		}}},
		fake.Step{Text: "done"},
	)
	ag, err := agent.New(agent.Options{
		Provider: p,
		Tools:    tool.NewRegistry(append([]tool.Tool{bashTool}, manager.Tools()...)...),
		Model:    provider.Model{ID: "fake-model", API: "fake", MaxTokens: 4096},
		System:   sections.System(),
		Session: agent.SessionInfo{
			Schema: 1, ID: "e2e-mcp", Path: filepath.Join(dir, "session.jsonl"), Version: 3,
		},
		Cleanup: []func() error{manager.Close},
		Retry:   agent.RetryPolicy{Enabled: true, MaxRetries: 1, BaseDelay: time.Millisecond},
	})
	if err != nil {
		t.Fatalf("agent.New: %v", err)
	}
	defer ag.Close()

	result, err := ag.Run(ctx, "use the mcp tool")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.Status != "ok" || result.Summary != "done" {
		t.Fatalf("result = %+v", result)
	}

	requests := p.Requests()
	if len(requests) != 2 {
		t.Fatalf("requests = %d, want 2", len(requests))
	}
	names := map[string]bool{}
	for _, spec := range requests[0].Tools {
		names[spec.Name] = true
	}
	if !names["bash"] || !names["fake_echo"] {
		t.Errorf("tool specs = %v", names)
	}
	if !strings.Contains(requests[0].System, "- fake: fake_* (1 tool)") {
		t.Errorf("system prompt does not describe the server:\n%s", requests[0].System)
	}

	found := false
	for _, message := range requests[1].Messages {
		if message.Role == pi.RoleToolResult && strings.Contains(message.TextContent(), "echo: hello") {
			found = true
			break
		}
	}
	if !found {
		t.Error("second request does not carry the MCP tool result")
	}
}

func TestMCPBadServerDegrades(t *testing.T) {
	manager, warnings := mcp.Connect(context.Background(), map[string]*config.MCPServer{
		"good": fakeMCPServer(),
		"bad":  {Command: filepath.Join(t.TempDir(), "definitely-missing-mcp-server")},
	}, t.TempDir(), 0)
	defer manager.Close()

	if len(warnings) != 1 || !strings.Contains(warnings[0], `mcp server "bad"`) {
		t.Fatalf("warnings = %v", warnings)
	}
	if len(manager.Tools()) != 1 || manager.Tools()[0].Name() != "good_echo" {
		t.Fatalf("tools = %v", manager.Tools())
	}
	result, err := manager.Tools()[0].Call(context.Background(), map[string]any{"text": "ok"})
	if err != nil || result.Text != "echo: ok" {
		t.Fatalf("result = %+v, err = %v", result, err)
	}
}
