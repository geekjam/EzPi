package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/geekjam/ezpi/internal/config"
	"github.com/geekjam/ezpi/internal/mcp"
)

func printMCPUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: ezpi mcp list
       ezpi mcp tools SERVER
       ezpi mcp call SERVER TOOL [--args JSON|-]
       ezpi mcp add NAME [flags] [-- COMMAND ARGS...]
       ezpi mcp remove NAME

Inspect and manage the MCP servers in <agent-dir>/mcp.json. Servers are also
connected at agent startup, so the tools of enabled servers are available to
the model. These commands remain for management and inspection; /mcp lists
what is configured. Both stdio (command) and streamable HTTP (url) are
supported, and ${VAR} in env/headers is replaced from the environment.

Flags for add:
      --url URL            HTTP endpoint (instead of a command)
      --env KEY=VALUE      environment variable (repeatable)
      --header KEY=VALUE   HTTP header (repeatable)
      --description TEXT   what the server offers
      --timeout SECONDS    per-request timeout (default 60)
      --type TYPE          stdio, http, or streamable-http
      --disabled           keep the entry without connecting
  -h, --help               show this help

Flags for call:
      --args JSON          tool arguments (default {}); "-" reads stdin
  -h, --help               show this help
`)
}

// cmdMCP implements ezpi mcp (README.md §4.5, §5.1).
func cmdMCP(g globalFlags, args []string, streams Streams) error {
	if len(args) == 0 {
		printMCPUsage(streams.Err)
		return fmt.Errorf("%w: mcp needs a subcommand", ErrUsage)
	}
	subcommand, rest := args[0], args[1:]
	for _, arg := range rest {
		if arg == "-h" || arg == "--help" {
			printMCPUsage(streams.Out)
			return nil
		}
	}
	switch subcommand {
	case "list":
		return cmdMCPList(g, rest, streams)
	case "tools":
		return cmdMCPTools(g, rest, streams)
	case "call":
		return cmdMCPCall(g, rest, streams)
	case "add":
		return cmdMCPAdd(g, rest, streams)
	case "remove", "rm":
		return cmdMCPRemove(g, rest, streams)
	default:
		return fmt.Errorf("%w: unknown mcp subcommand %q", ErrUsage, subcommand)
	}
}

func mcpConfigFor(g globalFlags) (agentDir, cwd string, servers *config.MCPConfig, err error) {
	agentDir, err = resolveAgentDir(g)
	if err != nil {
		return "", "", nil, fmt.Errorf("%w: %v", ErrConfig, err)
	}
	cwd, err = os.Getwd()
	if err != nil {
		return "", "", nil, fmt.Errorf("%w: %v", ErrConfig, err)
	}
	servers, err = config.LoadMCP(filepath.Join(agentDir, "mcp.json"))
	if err != nil {
		return "", "", nil, fmt.Errorf("%w: %v", ErrConfig, err)
	}
	return agentDir, cwd, servers, nil
}

func connectMCP(server *config.MCPServer, cwd string) (*mcp.Client, error) {
	client, err := mcp.Dial(server, cwd)
	if err != nil {
		return nil, err
	}
	if err := client.Initialize(context.Background()); err != nil {
		client.Close()
		return nil, err
	}
	return client, nil
}

func cmdMCPList(g globalFlags, args []string, streams Streams) error {
	fs := flag.NewFlagSet("mcp list", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	var help bool
	addHelpFlags(fs, &help)
	g.register(fs)
	ok, err := parseCommand(fs, args, &help, printMCPUsage, streams.Out)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	_, cwd, servers, err := mcpConfigFor(g)
	if err != nil {
		return err
	}
	if len(servers.Servers) == 0 {
		fmt.Fprintln(streams.Out, "no MCP servers configured in mcp.json")
		return nil
	}
	failures := 0
	for _, name := range servers.ServerNames() {
		server := servers.Servers[name]
		fmt.Fprintf(streams.Out, "%-20s ", name)
		if server.Enabled != nil && !*server.Enabled {
			fmt.Fprintln(streams.Out, "disabled")
			continue
		}
		client, err := connectMCP(server, cwd)
		if err != nil {
			fmt.Fprintln(streams.Out, "error: "+err.Error())
			failures++
			continue
		}
		info := client.ServerInfo
		if info != "" {
			info = " · " + info
		}
		fmt.Fprintf(streams.Out, "ready · %d tool(s)%s\n", len(client.Tools), info)
		client.Close()
	}
	if failures > 0 {
		return fmt.Errorf("%d MCP server(s) failed", failures)
	}
	return nil
}

func cmdMCPTools(g globalFlags, args []string, streams Streams) error {
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		return fmt.Errorf("%w: api usage: ezpi mcp tools SERVER", ErrUsage)
	}
	name := args[0]
	_, cwd, servers, err := mcpConfigFor(g)
	if err != nil {
		return err
	}
	server, ok := servers.Servers[name]
	if !ok {
		return fmt.Errorf("%w: unknown MCP server %q", ErrUsage, name)
	}
	client, err := connectMCP(server, cwd)
	if err != nil {
		return err
	}
	defer client.Close()
	if len(client.Tools) == 0 {
		fmt.Fprintln(streams.Out, "no tools")
		return nil
	}
	for _, tool := range client.Tools {
		fmt.Fprintln(streams.Out, tool.Name)
		if description := strings.TrimSpace(tool.Description); description != "" {
			for _, line := range strings.Split(description, "\n") {
				fmt.Fprintln(streams.Out, "  "+line)
			}
		}
	}
	return nil
}

func cmdMCPCall(g globalFlags, args []string, streams Streams) error {
	serverName, toolName := "", ""
	rawArgs := "{}"
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help":
			printMCPUsage(streams.Out)
			return nil
		case arg == "--args" || strings.HasPrefix(arg, "--args="):
			name, value, hasValue := strings.Cut(strings.TrimLeft(arg, "-"), "=")
			if name != "args" {
				return fmt.Errorf("%w: unknown flag --%s", ErrUsage, name)
			}
			if !hasValue {
				i++
				if i >= len(args) {
					return fmt.Errorf("%w: --args needs a value", ErrUsage)
				}
				value = args[i]
			}
			rawArgs = value
		case strings.HasPrefix(arg, "-") && arg != "-":
			return fmt.Errorf("%w: unknown flag %s", ErrUsage, arg)
		case serverName == "":
			serverName = arg
		case toolName == "":
			toolName = arg
		default:
			return fmt.Errorf("%w: usage: ezpi mcp call SERVER TOOL [--args JSON]", ErrUsage)
		}
	}
	if serverName == "" || toolName == "" {
		return fmt.Errorf("%w: usage: ezpi mcp call SERVER TOOL [--args JSON]", ErrUsage)
	}
	_, cwd, servers, err := mcpConfigFor(g)
	if err != nil {
		return err
	}
	server, ok := servers.Servers[serverName]
	if !ok {
		return fmt.Errorf("%w: unknown MCP server %q", ErrUsage, serverName)
	}
	payload := []byte(rawArgs)
	if rawArgs == "-" {
		payload, err = io.ReadAll(streams.In)
		if err != nil {
			return fmt.Errorf("read arguments: %w", err)
		}
	}
	if !json.Valid(payload) {
		return fmt.Errorf("%w: --args is not valid JSON", ErrUsage)
	}
	client, err := connectMCP(server, cwd)
	if err != nil {
		return err
	}
	defer client.Close()
	result, err := client.CallTool(context.Background(), toolName, payload)
	if err != nil {
		return err
	}
	if text := result.Text(); text != "" {
		fmt.Fprintln(streams.Out, text)
	}
	return result.Error()
}

func cmdMCPRemove(g globalFlags, args []string, streams Streams) error {
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		return fmt.Errorf("%w: usage: ezpi mcp remove NAME", ErrUsage)
	}
	agentDir, _, servers, err := mcpConfigFor(g)
	if err != nil {
		return err
	}
	if !servers.Remove(args[0]) {
		return fmt.Errorf("%w: unknown MCP server %q", ErrUsage, args[0])
	}
	if err := servers.Save(); err != nil {
		return fmt.Errorf("%w: %v", ErrConfig, err)
	}
	fmt.Fprintf(streams.Out, "removed %s from %s\n", args[0], filepath.Join(agentDir, "mcp.json"))
	return nil
}

type repeatedFlag map[string]string

func (r repeatedFlag) String() string {
	parts := make([]string, 0, len(r))
	for key := range r {
		parts = append(parts, key)
	}
	return strings.Join(parts, ",")
}

func (r repeatedFlag) Set(value string) error {
	key, val, ok := strings.Cut(value, "=")
	if !ok || strings.TrimSpace(key) == "" {
		return fmt.Errorf("expected KEY=VALUE, got %q", value)
	}
	r[key] = val
	return nil
}

func cmdMCPAdd(g globalFlags, args []string, streams Streams) error {
	var name string
	server := &config.MCPServer{Env: map[string]string{}, Headers: map[string]string{}}
	env := repeatedFlag(server.Env)
	headers := repeatedFlag(server.Headers)
	var command []string

	i := 0
	for i < len(args) {
		arg := args[i]
		if arg == "--" {
			command = args[i+1:]
			break
		}
		if strings.HasPrefix(arg, "-") {
			flagName, value, hasValue := strings.Cut(strings.TrimLeft(arg, "-"), "=")
			needsValue := map[string]bool{
				"url": true, "env": true, "header": true, "description": true,
				"timeout": true, "type": true,
			}
			if needsValue[flagName] && !hasValue {
				if i+1 >= len(args) {
					return fmt.Errorf("%w: --%s needs a value", ErrUsage, flagName)
				}
				i++
				value = args[i]
			}
			switch flagName {
			case "url":
				server.URL = value
			case "env":
				if err := env.Set(value); err != nil {
					return fmt.Errorf("%w: --env: %v", ErrUsage, err)
				}
			case "header":
				if err := headers.Set(value); err != nil {
					return fmt.Errorf("%w: --header: %v", ErrUsage, err)
				}
			case "description":
				server.Description = value
			case "type":
				server.Type = value
			case "timeout":
				parsed, err := strconv.Atoi(value)
				if err != nil || parsed <= 0 {
					return fmt.Errorf("%w: --timeout needs a positive number", ErrUsage)
				}
				server.Timeout = parsed
			case "disabled":
				disabled := false
				server.Enabled = &disabled
			case "help", "h":
				printMCPUsage(streams.Out)
				return nil
			default:
				return fmt.Errorf("%w: unknown flag --%s", ErrUsage, flagName)
			}
			i++
			continue
		}
		if name == "" {
			name = arg
			i++
			continue
		}
		return fmt.Errorf("%w: unexpected argument %q (put the server command after --)", ErrUsage, arg)
	}

	if name == "" {
		return fmt.Errorf("%w: missing server name", ErrUsage)
	}
	if !validMCPServerName(name) {
		return fmt.Errorf("%w: server names may contain only letters, digits, _ and -", ErrUsage)
	}
	if server.Type != "" && server.Type != "stdio" && server.Type != "http" && server.Type != "streamable-http" {
		return fmt.Errorf("%w: unsupported MCP type %q", ErrUsage, server.Type)
	}
	switch {
	case server.URL != "" && len(command) > 0:
		return fmt.Errorf("%w: use either --url or a command, not both", ErrUsage)
	case server.URL == "" && len(command) == 0:
		return fmt.Errorf("%w: give a command after -- or pass --url", ErrUsage)
	case len(command) > 0:
		server.Command = command[0]
		server.Args = command[1:]
		if server.Type == "" {
			server.Type = "stdio"
		}
	}
	if server.Type == "" {
		server.Type = "http"
	}

	agentDir, _, servers, err := mcpConfigFor(g)
	if err != nil {
		return err
	}
	servers.Add(name, server)
	if err := servers.Save(); err != nil {
		return fmt.Errorf("%w: %v", ErrConfig, err)
	}
	fmt.Fprintf(streams.Out, "added %s to %s\n", name, filepath.Join(agentDir, "mcp.json"))
	return nil
}

func validMCPServerName(name string) bool {
	for _, r := range name {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '_' && r != '-' {
			return false
		}
	}
	return name != ""
}
