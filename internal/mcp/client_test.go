package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/geekjam/ezpi/internal/config"
)

// TestMCPStdioHelper is the fake stdio server. The test binary re-executes
// itself with EZPI_MCP_HELPER=1 and speaks JSON-RPC on stdin/stdout.
func TestMCPStdioHelper(t *testing.T) {
	if os.Getenv("EZPI_MCP_HELPER") != "1" {
		return
	}
	decoder := json.NewDecoder(os.Stdin)
	encoder := json.NewEncoder(os.Stdout)
	for {
		var request rpcRequest
		if err := decoder.Decode(&request); err != nil {
			return
		}
		if request.ID == nil {
			continue // notifications/initialized
		}
		respond(encoder, *request.ID, request.Method, request.Params)
	}
}

func respond(encoder *json.Encoder, id int, method string, params any) {
	send := func(result any) {
		_ = encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	}
	sendError := func(code int, message string) {
		_ = encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": code, "message": message}})
	}
	switch method {
	case "initialize":
		send(map[string]any{
			"protocolVersion": ProtocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "fake-stdio", "version": "1.0"},
		})
	case "tools/list":
		send(map[string]any{"tools": []map[string]any{
			{"name": "echo", "description": "echo text back", "inputSchema": map[string]any{"type": "object"}},
			{"name": "fail", "description": "always fails"},
		}})
	case "tools/call":
		raw, _ := json.Marshal(params)
		var call struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		_ = json.Unmarshal(raw, &call)
		switch call.Name {
		case "echo":
			text, _ := call.Arguments["text"].(string)
			switch text {
			case "image":
				send(map[string]any{"content": []map[string]any{
					{"type": "text", "text": "see attached"},
					{"type": "image", "data": "aGk=", "mimeType": "image/png"},
				}})
			case "image-only":
				send(map[string]any{"content": []map[string]any{
					{"type": "image", "data": "aGk=", "mimeType": "image/png"},
				}})
			case "bad-image":
				send(map[string]any{"content": []map[string]any{
					{"type": "image", "data": "!!!", "mimeType": "image/png"},
					{"type": "image", "data": "", "mimeType": "image/png"},
				}})
			default:
				send(map[string]any{"content": []map[string]any{{"type": "text", "text": "echo: " + text}}})
			}
		case "fail":
			send(map[string]any{"content": []map[string]any{{"type": "text", "text": "boom"}}, "isError": true})
		default:
			sendError(-32602, "unknown tool "+call.Name)
		}
	default:
		sendError(-32601, "unknown method "+method)
	}
}

func stdioServer(t *testing.T) *config.MCPServer {
	t.Helper()
	return &config.MCPServer{
		Command: os.Args[0],
		Args:    []string{"-test.run=TestMCPStdioHelper", "--"},
		Env:     map[string]string{"EZPI_MCP_HELPER": "1"},
	}
}

func TestStdioClient(t *testing.T) {
	client, err := Dial(stdioServer(t), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ctx := context.Background()
	if err := client.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	if client.ServerInfo != "fake-stdio 1.0" {
		t.Errorf("serverInfo = %q", client.ServerInfo)
	}
	if len(client.Tools) != 2 || client.Tools[0].Name != "echo" {
		t.Fatalf("tools = %+v", client.Tools)
	}
	result, err := client.CallTool(ctx, "echo", json.RawMessage(`{"text":"hi"}`))
	if err != nil {
		t.Fatal(err)
	}
	if result.Text() != "echo: hi" || result.IsError {
		t.Errorf("result = %+v", result)
	}
	failure, err := client.CallTool(ctx, "fail", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !failure.IsError || failure.Error() == nil || failure.Error().Error() != "boom" {
		t.Errorf("failure = %+v", failure)
	}
	if _, err := client.CallTool(ctx, "missing", nil); err == nil || !strings.Contains(err.Error(), "unknown tool") {
		t.Errorf("missing tool error = %v", err)
	}
	if _, err := client.CallTool(ctx, "echo", json.RawMessage(`not json`)); err == nil {
		t.Error("invalid JSON arguments were accepted")
	}
}

func TestHTTPClient(t *testing.T) {
	const session = "session-123"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request rpcRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if request.Method != "initialize" && r.Header.Get("Mcp-Session-Id") != session {
			http.Error(w, "missing session", http.StatusBadRequest)
			return
		}
		if request.ID == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		response := map[string]any{"jsonrpc": "2.0", "id": *request.ID}
		switch request.Method {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", session)
			response["result"] = map[string]any{
				"protocolVersion": ProtocolVersion,
				"serverInfo":      map[string]any{"name": "fake-http", "version": "2.0"},
			}
		case "tools/list":
			response["result"] = map[string]any{"tools": []map[string]any{
				{"name": "lookup", "description": "look something up"},
			}}
		case "tools/call":
			w.Header().Set("Content-Type", "text/event-stream")
			payload, _ := json.Marshal(map[string]any{
				"jsonrpc": "2.0",
				"id":      *request.ID,
				"result":  map[string]any{"content": []map[string]any{{"type": "text", "text": "found it"}}},
			})
			fmt.Fprintf(w, "event: message\ndata: %s\n\n", payload)
			return
		default:
			response["error"] = map[string]any{"code": -32601, "message": "unknown method"}
		}
		_ = json.NewEncoder(w).Encode(response)
	}))
	defer server.Close()

	client, err := Dial(&config.MCPServer{URL: server.URL + "/mcp", Headers: map[string]string{"X-Token": "${MCP_TEST_TOKEN}"}}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ctx := context.Background()
	if err := client.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	if client.ServerInfo != "fake-http 2.0" || len(client.Tools) != 1 || client.Tools[0].Name != "lookup" {
		t.Fatalf("serverInfo=%q tools=%+v", client.ServerInfo, client.Tools)
	}
	result, err := client.CallTool(ctx, "lookup", nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.Text() != "found it" {
		t.Errorf("result = %q", result.Text())
	}
}

func TestExpandEnv(t *testing.T) {
	t.Setenv("MCP_TEST_TOKEN", "secret")
	if got := expandEnv("Bearer ${MCP_TEST_TOKEN}"); got != "Bearer secret" {
		t.Errorf("got %q", got)
	}
	if got := expandEnv("${MCP_MISSING_VAR}"); got != "" {
		t.Errorf("missing var = %q", got)
	}
	if got := expandEnv("plain"); got != "plain" {
		t.Errorf("plain = %q", got)
	}
}

func TestDialWithoutTransport(t *testing.T) {
	if _, err := Dial(&config.MCPServer{}, t.TempDir()); err == nil {
		t.Fatal("server without command/url was accepted")
	}
}
