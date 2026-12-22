package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/geekjam/ezpi/internal/config"
	"github.com/geekjam/ezpi/internal/tool"
)

// maxToolNameLen is the longest tool name the provider APIs accept
// (Standards.md §6).
const maxToolNameLen = 64

// ServerInfo describes one connected MCP server for the system prompt.
type ServerInfo struct {
	// Name is the configured server name.
	Name string
	// Prefix is the sanitized namespace of the server's tools.
	Prefix string
	// Tools is the number of tools that were registered.
	Tools int
}

// Manager owns the MCP connections and the tools they contributed. Close it
// when the agent closes.
type Manager struct {
	clients []*Client
	tools   []tool.Tool
	servers []ServerInfo

	closeOnce sync.Once
	closeErr  error
}

// Connect dials every enabled server in parallel, initializes it, and wraps
// its tools for the agent. A server that fails to connect produces a warning
// and is skipped; the returned Manager is never nil.
func Connect(
	ctx context.Context,
	servers map[string]*config.MCPServer,
	sessionDir string,
	maxOutputChars int,
) (*Manager, []string) {
	manager := &Manager{}
	warnings := make([]string, 0, len(servers))
	names := make([]string, 0, len(servers))
	for name, server := range servers {
		if server == nil || (server.Enabled != nil && !*server.Enabled) {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)

	results := make([]connectResult, len(names))
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Add(1)
		go func(index int, name string, server *config.MCPServer) {
			defer wg.Done()
			results[index] = connectOne(ctx, name, server, sessionDir)
		}(i, name, servers[name])
	}
	wg.Wait()

	// bash is always offered; never shadow it with an MCP tool name.
	used := map[string]bool{"bash": true}
	for _, result := range results {
		if result.err != nil {
			warnings = append(warnings, fmt.Sprintf("mcp server %q: %v", result.name, result.err))
			continue
		}
		manager.clients = append(manager.clients, result.client)
		info := ServerInfo{Name: result.name, Prefix: sanitizeToolName(result.name)}
		for _, remote := range result.tools {
			name := uniqueToolName(ToolName(result.name, remote.Name), used)
			used[name] = true
			info.Tools++
			manager.tools = append(manager.tools, &agentTool{
				client:         result.client,
				server:         result.name,
				remote:         remote,
				name:           name,
				maxOutputChars: maxOutputChars,
			})
		}
		manager.servers = append(manager.servers, info)
	}
	return manager, warnings
}

type connectResult struct {
	name   string
	client *Client
	tools  []Tool
	err    error
}

// connectOne owns one server for the whole handshake. The per-request timeout
// bounds the total handshake so one slow server cannot stall startup.
func connectOne(ctx context.Context, name string, server *config.MCPServer, sessionDir string) connectResult {
	client, err := Dial(server, sessionDir)
	if err != nil {
		return connectResult{name: name, err: err}
	}
	initCtx, cancel := context.WithTimeout(ctx, client.timeout)
	defer cancel()
	if err := client.Initialize(initCtx); err != nil {
		_ = client.Close()
		return connectResult{name: name, err: err}
	}
	return connectResult{name: name, client: client, tools: client.Tools}
}

// Tools returns the registered tools in server order.
func (m *Manager) Tools() []tool.Tool {
	if m == nil {
		return nil
	}
	return append([]tool.Tool(nil), m.tools...)
}

// Servers returns the connected servers in name order.
func (m *Manager) Servers() []ServerInfo {
	if m == nil {
		return nil
	}
	return append([]ServerInfo(nil), m.servers...)
}

// Close releases every connection. It is safe to call multiple times.
func (m *Manager) Close() error {
	if m == nil {
		return nil
	}
	m.closeOnce.Do(func() {
		for _, client := range m.clients {
			if err := client.Close(); err != nil && m.closeErr == nil {
				m.closeErr = err
			}
		}
	})
	return m.closeErr
}

// ToolName returns the model-facing name of one MCP tool: <server>_<tool>,
// sanitized to the characters providers accept and truncated to 64 bytes.
func ToolName(server, toolName string) string {
	return sanitizeToolName(server + "_" + toolName)
}

// sanitizeToolName keeps [A-Za-z0-9_-] and replaces everything else with "_".
func sanitizeToolName(name string) string {
	var b strings.Builder
	b.Grow(len(name))
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := b.String()
	if out == "" {
		out = "tool"
	}
	if len(out) > maxToolNameLen {
		out = out[:maxToolNameLen]
	}
	return out
}

// uniqueToolName appends -2, -3, ... until the name is free, keeping the
// result within the provider limit.
func uniqueToolName(base string, used map[string]bool) string {
	name := base
	for i := 2; used[name]; i++ {
		suffix := fmt.Sprintf("-%d", i)
		trimmed := base
		if len(trimmed)+len(suffix) > maxToolNameLen {
			trimmed = trimmed[:maxToolNameLen-len(suffix)]
		}
		name = strings.TrimRight(trimmed, "-_") + suffix
	}
	return name
}

// agentTool adapts one remote MCP tool to the tool.Tool interface.
type agentTool struct {
	client         *Client
	server         string
	remote         Tool
	name           string
	maxOutputChars int
}

func (t *agentTool) Name() string { return t.name }

func (t *agentTool) Description() string {
	description := strings.TrimSpace(t.remote.Description)
	if description == "" {
		return fmt.Sprintf("MCP tool %s from server %s", t.remote.Name, t.server)
	}
	return description
}

func (t *agentTool) InputSchema() map[string]any {
	schema, _ := t.remote.InputSchema.(map[string]any)
	if schema == nil {
		return map[string]any{"type": "object"}
	}
	return schema
}

func (t *agentTool) Call(ctx context.Context, args map[string]any) (tool.Result, error) {
	payload, err := json.Marshal(args)
	if err != nil {
		return tool.Result{}, fmt.Errorf("mcp %s: %w", t.name, err)
	}
	result, err := t.client.CallTool(ctx, t.remote.Name, payload)
	if err != nil {
		return tool.Result{}, fmt.Errorf("mcp %s: %w", t.name, err)
	}
	text, images := result.Parts()
	if text == "" && result.IsError {
		text = "mcp tool returned an error"
	}
	return tool.Result{
		Text:    tool.Truncate(text, t.maxOutputChars),
		Images:  images,
		IsError: result.IsError,
	}, nil
}
