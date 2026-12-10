package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
)

// MCPConfig is the parsed mcp.json. Unknown keys and untouched servers are
// preserved on write-back.
type MCPConfig struct {
	path    string
	raw     map[string]any
	Servers map[string]*MCPServer
}

// MCPServer is one entry under "mcpServers".
type MCPServer struct {
	Type        string
	Command     string
	Args        []string
	Env         map[string]string
	Cwd         string
	URL         string
	Headers     map[string]string
	Description string
	Timeout     int
	Enabled     *bool
}

// LoadMCP reads mcp.json. A missing file yields an empty server set.
func LoadMCP(path string) (*MCPConfig, error) {
	c := &MCPConfig{path: path, raw: map[string]any{}, Servers: map[string]*MCPServer{}}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return c, nil
		}
		return nil, err
	}
	var root map[string]any
	if err := UnmarshalJSONC(data, &root); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	c.raw = root
	for name, value := range asMap(root["mcpServers"]) {
		raw := asMap(value)
		if raw == nil {
			continue
		}
		c.Servers[name] = &MCPServer{
			Type:        asString(raw["type"]),
			Command:     asString(raw["command"]),
			Args:        asStringSlice(raw["args"]),
			Env:         asStringMap(raw["env"]),
			Cwd:         asString(raw["cwd"]),
			URL:         asString(raw["url"]),
			Headers:     asStringMap(raw["headers"]),
			Description: asString(raw["description"]),
			Timeout:     asInt(raw["timeout"]),
			Enabled:     asBoolPtr(raw["enabled"]),
		}
	}
	return c, nil
}

// Path returns the mcp.json path this value was loaded from.
func (c *MCPConfig) Path() string { return c.path }

// Raw returns the underlying decoded JSON object.
func (c *MCPConfig) Raw() map[string]any { return c.raw }

// ServerNames returns configured server names sorted alphabetically.
func (c *MCPConfig) ServerNames() []string {
	return sortedKeys(c.Servers)
}

// Add writes a server entry, replacing an entry with the same name.
func (c *MCPConfig) Add(name string, server *MCPServer) {
	servers := asMap(c.raw["mcpServers"])
	if servers == nil {
		servers = map[string]any{}
		c.raw["mcpServers"] = servers
	}
	servers[name] = server.toRaw()
	c.Servers[name] = server
}

// Remove deletes a server entry. It reports whether the server existed.
func (c *MCPConfig) Remove(name string) bool {
	if _, ok := c.Servers[name]; !ok {
		return false
	}
	delete(asMap(c.raw["mcpServers"]), name)
	delete(c.Servers, name)
	return true
}

// Save backs up and atomically writes mcp.json.
func (c *MCPConfig) Save() error {
	if c.path == "" {
		return errors.New("mcp.json: no path")
	}
	if _, err := backupFile(c.path, 0o644); err != nil {
		return err
	}
	data, err := marshalIndent(c.raw)
	if err != nil {
		return fmt.Errorf("mcp.json: %w", err)
	}
	if err := writeFileAtomic(c.path, data, 0o644); err != nil {
		return fmt.Errorf("mcp.json: %w", err)
	}
	return nil
}

func (s *MCPServer) toRaw() map[string]any {
	raw := map[string]any{}
	if s.Type != "" {
		raw["type"] = s.Type
	}
	if s.Command != "" {
		raw["command"] = s.Command
	}
	if len(s.Args) > 0 {
		raw["args"] = s.Args
	}
	if len(s.Env) > 0 {
		raw["env"] = s.Env
	}
	if s.Cwd != "" {
		raw["cwd"] = s.Cwd
	}
	if s.URL != "" {
		raw["url"] = s.URL
	}
	if len(s.Headers) > 0 {
		raw["headers"] = s.Headers
	}
	if s.Description != "" {
		raw["description"] = s.Description
	}
	if s.Timeout > 0 {
		raw["timeout"] = s.Timeout
	}
	if s.Enabled != nil {
		raw["enabled"] = *s.Enabled
	}
	return raw
}
