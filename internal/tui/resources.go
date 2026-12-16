package tui

import "github.com/geekjam/ezpi/internal/keymap"

// SkillInfo is one discovered skill shown by /skills and the startup header.
type SkillInfo struct {
	Name        string
	Description string
	Path        string
	Scope       string
}

// TemplateInfo is one prompt template exposed as a slash command.
type TemplateInfo struct {
	Name        string
	Description string
	Hint        string
	Content     string
}

// MCPServerInfo is one configured MCP server for the startup header and
// /mcp. Enabled servers also register their tools at agent startup
// (README.md §4.5).
type MCPServerInfo struct {
	Name        string
	Description string
	Type        string
	Enabled     bool
	Source      string
}

// Resources is the reloadable resource bundle: metadata, the startup header,
// keybindings, and the active theme. /reload and the trust prompt apply it.
type Resources struct {
	Meta    Meta
	Startup StartupOptions
	Keys    *keymap.Map
	Theme   *Theme
}
