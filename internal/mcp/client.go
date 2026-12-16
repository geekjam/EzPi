// Package mcp is a minimal Model Context Protocol client used by the ezpi
// CLI, the TUI, and the agent. It speaks JSON-RPC over stdio and streamable
// HTTP and only implements the calls ezpi needs: initialize, tools/list, and
// tools/call. Connect (agent.go) adapts the tools of enabled servers for the
// agent's tool table.
package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/geekjam/ezpi/internal/config"
)

// ProtocolVersion is the MCP revision ezpi announces during initialize.
const ProtocolVersion = "2025-06-18"

// defaultTimeout matches pi's per-request default.
const defaultTimeout = 60 * time.Second

// Client is one initialized MCP connection.
type Client struct {
	Server     string
	ServerInfo string
	Tools      []Tool

	transport transport
	timeout   time.Duration
	nextID    int
	mu        sync.Mutex
}

// Dial starts or connects to a server without initializing it yet.
func Dial(server *config.MCPServer, sessionDir string) (*Client, error) {
	timeout := defaultTimeout
	if server.Timeout > 0 {
		timeout = time.Duration(server.Timeout) * time.Second
	}
	client := &Client{timeout: timeout, nextID: 1}
	switch {
	case strings.TrimSpace(server.Command) != "":
		transport, err := newStdioTransport(server, sessionDir)
		if err != nil {
			return nil, err
		}
		client.transport = transport
	case strings.TrimSpace(server.URL) != "":
		transport, err := newHTTPTransport(server)
		if err != nil {
			return nil, err
		}
		client.transport = transport
	default:
		return nil, fmt.Errorf("mcp server %q has neither command nor url", server.Type)
	}
	return client, nil
}

// Initialize performs the MCP handshake and loads the tool list.
func (c *Client) Initialize(ctx context.Context) error {
	result, err := c.call(ctx, "initialize", map[string]any{
		"protocolVersion": ProtocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "ezpi", "version": "0.1.0"},
	})
	if err != nil {
		return fmt.Errorf("initialize: %w", err)
	}
	var info struct {
		ProtocolVersion string `json:"protocolVersion"`
		ServerInfo      struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"serverInfo"`
	}
	if err := json.Unmarshal(result, &info); err == nil && info.ServerInfo.Name != "" {
		c.ServerInfo = strings.TrimSpace(info.ServerInfo.Name + " " + info.ServerInfo.Version)
	}
	if err := c.notify(ctx, "notifications/initialized", map[string]any{}); err != nil {
		return fmt.Errorf("initialized notification: %w", err)
	}
	tools, err := c.ListTools(ctx)
	if err != nil {
		return err
	}
	c.Tools = tools
	return nil
}

// ListTools fetches every page of tools/list.
func (c *Client) ListTools(ctx context.Context) ([]Tool, error) {
	var tools []Tool
	cursor := ""
	for page := 0; page < 20; page++ {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		result, err := c.call(ctx, "tools/list", params)
		if err != nil {
			return nil, fmt.Errorf("tools/list: %w", err)
		}
		var listing struct {
			Tools      []Tool `json:"tools"`
			NextCursor string `json:"nextCursor"`
		}
		if err := json.Unmarshal(result, &listing); err != nil {
			return nil, fmt.Errorf("tools/list: %w", err)
		}
		tools = append(tools, listing.Tools...)
		if listing.NextCursor == "" {
			break
		}
		cursor = listing.NextCursor
	}
	return tools, nil
}

// CallTool invokes one tool with raw JSON arguments.
func (c *Client) CallTool(ctx context.Context, name string, args json.RawMessage) (*CallResult, error) {
	if len(bytes.TrimSpace(args)) == 0 {
		args = json.RawMessage("{}")
	}
	if !json.Valid(args) {
		return nil, fmt.Errorf("arguments are not valid JSON")
	}
	result, err := c.call(ctx, "tools/call", map[string]any{
		"name":      name,
		"arguments": json.RawMessage(args),
	})
	if err != nil {
		return nil, err
	}
	var call CallResult
	if err := json.Unmarshal(result, &call); err != nil {
		return nil, fmt.Errorf("tools/call: %w", err)
	}
	return &call, nil
}

// Close releases the transport.
func (c *Client) Close() error {
	if c.transport == nil {
		return nil
	}
	return c.transport.close()
}

func (c *Client) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	c.mu.Lock()
	id := c.nextID
	c.nextID++
	c.mu.Unlock()
	callCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	return c.transport.call(callCtx, id, method, params)
}

func (c *Client) notify(ctx context.Context, method string, params any) error {
	callCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	return c.transport.notify(callCtx, method, params)
}

type transport interface {
	call(ctx context.Context, id int, method string, params any) (json.RawMessage, error)
	notify(ctx context.Context, method string, params any) error
	close() error
}

type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      *int   `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string {
	if e == nil {
		return ""
	}
	return fmt.Sprintf("mcp error %d: %s", e.Code, e.Message)
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      *int            `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *rpcError       `json:"error"`
}

// expandEnv replaces ${VAR} in MCP env and header values. A missing variable
// becomes an empty string, matching pi. Values that are a single "!command"
// are not executed in v1.
var envPattern = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

func expandEnv(value string) string {
	return envPattern.ReplaceAllStringFunc(value, func(match string) string {
		return os.Getenv(envPattern.FindStringSubmatch(match)[1])
	})
}

func expandHome(path string) string {
	if path == "~" || strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		home, err := os.UserHomeDir()
		if err == nil {
			return filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(path, "~"), string(filepath.Separator)))
		}
	}
	return path
}

// stdioTransport runs one child process and speaks newline-delimited JSON-RPC.
type stdioTransport struct {
	command *exec.Cmd
	stdin   io.WriteCloser
	decoder *json.Decoder
	stderr  *boundedBuffer

	mu      sync.Mutex
	pending map[int]chan rpcResponse
	done    chan struct{}
	readErr error
}

type boundedBuffer struct {
	mu    sync.Mutex
	data  []byte
	limit int
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.limit == 0 {
		b.limit = 4096
	}
	b.data = append(b.data, p...)
	if len(b.data) > b.limit {
		b.data = b.data[len(b.data)-b.limit:]
	}
	return len(p), nil
}

func (b *boundedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.TrimSpace(string(b.data))
}

func newStdioTransport(server *config.MCPServer, sessionDir string) (*stdioTransport, error) {
	command := expandHome(server.Command)
	if command == "" {
		return nil, fmt.Errorf("mcp server %q has no command", server.Type)
	}
	args := make([]string, 0, len(server.Args))
	for _, arg := range server.Args {
		args = append(args, expandHome(arg))
	}
	cwd := expandHome(server.Cwd)
	if cwd != "" && !filepath.IsAbs(cwd) {
		cwd = filepath.Join(sessionDir, cwd)
	}
	cmd := exec.Command(command, args...)
	if cwd != "" {
		cmd.Dir = cwd
	}
	env := os.Environ()
	for key, value := range server.Env {
		env = append(env, key+"="+expandEnv(value))
	}
	cmd.Env = env
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("mcp stdio %q: %w", command, err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("mcp stdio %q: %w", command, err)
	}
	stderr := &boundedBuffer{}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("mcp stdio %q: %w", command, err)
	}
	transport := &stdioTransport{
		command: cmd,
		stdin:   stdin,
		decoder: json.NewDecoder(bufio.NewReaderSize(stdout, 64*1024)),
		stderr:  stderr,
		pending: map[int]chan rpcResponse{},
		done:    make(chan struct{}),
	}
	go transport.readLoop()
	return transport, nil
}

func (t *stdioTransport) readLoop() {
	defer close(t.done)
	for {
		var response rpcResponse
		if err := t.decoder.Decode(&response); err != nil {
			t.mu.Lock()
			if t.readErr == nil {
				t.readErr = err
			}
			for _, ch := range t.pending {
				close(ch)
			}
			t.pending = map[int]chan rpcResponse{}
			t.mu.Unlock()
			return
		}
		if response.ID == nil {
			continue // notification
		}
		t.mu.Lock()
		ch, ok := t.pending[*response.ID]
		if ok {
			delete(t.pending, *response.ID)
		}
		t.mu.Unlock()
		if ok {
			ch <- response
		}
	}
}

func (t *stdioTransport) call(ctx context.Context, id int, method string, params any) (json.RawMessage, error) {
	ch := make(chan rpcResponse, 1)
	t.mu.Lock()
	if t.readErr != nil {
		err := t.readErr
		t.mu.Unlock()
		return nil, fmt.Errorf("%w%s", err, t.stderrSuffix())
	}
	t.pending[id] = ch
	t.mu.Unlock()

	request := rpcRequest{JSONRPC: "2.0", ID: &id, Method: method, Params: params}
	encoded, err := json.Marshal(request)
	if err != nil {
		return nil, err
	}
	if _, err := t.stdin.Write(append(encoded, '\n')); err != nil {
		return nil, fmt.Errorf("mcp stdio write: %w%s", err, t.stderrSuffix())
	}
	select {
	case response, ok := <-ch:
		if !ok {
			return nil, fmt.Errorf("mcp stdio closed%s", t.stderrSuffix())
		}
		if response.Error != nil {
			return nil, response.Error
		}
		return response.Result, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("mcp %s: %w%s", method, ctx.Err(), t.stderrSuffix())
	}
}

func (t *stdioTransport) notify(ctx context.Context, method string, params any) error {
	request := rpcRequest{JSONRPC: "2.0", Method: method, Params: params}
	encoded, err := json.Marshal(request)
	if err != nil {
		return err
	}
	if _, err := t.stdin.Write(append(encoded, '\n')); err != nil {
		return err
	}
	return nil
}

func (t *stdioTransport) stderrSuffix() string {
	if text := t.stderr.String(); text != "" {
		return ": " + text
	}
	return ""
}

func (t *stdioTransport) close() error {
	_ = t.stdin.Close()
	select {
	case <-t.done:
	case <-time.After(2 * time.Second):
	}
	if t.command.Process != nil {
		_ = t.command.Process.Kill()
	}
	_ = t.command.Wait()
	return nil
}

// httpTransport speaks streamable HTTP JSON-RPC.
type httpTransport struct {
	url     string
	headers map[string]string
	client  *http.Client

	mu        sync.Mutex
	sessionID string
}

func newHTTPTransport(server *config.MCPServer) (*httpTransport, error) {
	headers := map[string]string{}
	for key, value := range server.Headers {
		headers[key] = expandEnv(value)
	}
	return &httpTransport{
		url:     expandHome(server.URL),
		headers: headers,
		client:  &http.Client{},
	}, nil
}

func (t *httpTransport) call(ctx context.Context, id int, method string, params any) (json.RawMessage, error) {
	request := rpcRequest{JSONRPC: "2.0", ID: &id, Method: method, Params: params}
	body, contentType, err := t.post(ctx, request)
	if err != nil {
		return nil, err
	}
	var response rpcResponse
	if strings.HasPrefix(contentType, "text/event-stream") {
		response, err = sseResponse(body)
		if err != nil {
			return nil, fmt.Errorf("mcp http %s: %w", method, err)
		}
	} else if err := json.Unmarshal(body, &response); err != nil {
		return nil, fmt.Errorf("mcp http %s: %w", method, err)
	}
	if response.Error != nil {
		return nil, response.Error
	}
	return response.Result, nil
}

func (t *httpTransport) notify(ctx context.Context, method string, params any) error {
	request := rpcRequest{JSONRPC: "2.0", Method: method, Params: params}
	_, _, err := t.post(ctx, request)
	return err
}

// post sends one JSON-RPC message and returns the raw body and content type.
// Streamable HTTP servers answer either with a JSON envelope or an SSE stream.
func (t *httpTransport) post(ctx context.Context, request rpcRequest) ([]byte, string, error) {
	encoded, err := json.Marshal(request)
	if err != nil {
		return nil, "", err
	}
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, t.url, bytes.NewReader(encoded))
	if err != nil {
		return nil, "", err
	}
	httpRequest.Header.Set("Content-Type", "application/json")
	httpRequest.Header.Set("Accept", "application/json, text/event-stream")
	for key, value := range t.headers {
		httpRequest.Header.Set(key, value)
	}
	t.mu.Lock()
	sessionID := t.sessionID
	t.mu.Unlock()
	if sessionID != "" {
		httpRequest.Header.Set("Mcp-Session-Id", sessionID)
	}
	response, err := t.client.Do(httpRequest)
	if err != nil {
		return nil, "", fmt.Errorf("mcp http %s: %w", request.Method, err)
	}
	defer response.Body.Close()
	if session := response.Header.Get("Mcp-Session-Id"); session != "" {
		t.mu.Lock()
		t.sessionID = session
		t.mu.Unlock()
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 8<<20))
	if err != nil {
		return nil, "", fmt.Errorf("mcp http %s: %w", request.Method, err)
	}
	if response.StatusCode >= 400 {
		return nil, "", fmt.Errorf("mcp http %s: %s: %s", request.Method, response.Status, tail(string(body), 300))
	}
	return body, response.Header.Get("Content-Type"), nil
}

// sseResponse extracts a JSON-RPC response from a server-sent event stream.
func sseResponse(body []byte) (rpcResponse, error) {
	var last rpcResponse
	for _, line := range strings.Split(string(body), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" || payload == "[DONE]" {
			continue
		}
		var response rpcResponse
		if err := json.Unmarshal([]byte(payload), &response); err != nil {
			continue
		}
		if response.ID != nil || response.Result != nil || response.Error != nil {
			return response, nil
		}
		last = response
	}
	if last.Result != nil || last.Error != nil {
		return last, nil
	}
	return rpcResponse{}, fmt.Errorf("no JSON-RPC response in event stream")
}

func (t *httpTransport) close() error { return nil }

func tail(text string, limit int) string {
	text = strings.TrimSpace(text)
	if len(text) <= limit {
		return text
	}
	return text[len(text)-limit:]
}
