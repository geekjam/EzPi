package tui

import (
	"context"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/geekjam/ezpi/internal/pi"
	"github.com/geekjam/ezpi/internal/provider"
)

// CommandInfo describes one slash command for the menu and tests.
type CommandInfo struct {
	Name        string // without the leading slash
	Description string
	ArgsHint    string
	Insert      string // defaults to "/"+Name
}

// builtinCommands is the v1 slash command set (README.md §5.3).
var builtinCommands = []CommandInfo{
	{Name: "model", Description: "choose a model", ArgsHint: "[provider/model]"},
	{Name: "thinking", Description: "set the thinking level", ArgsHint: "[level]"},
	{Name: "settings", Description: "theme, thinking, compaction, status line, meter", ArgsHint: ""},
	{Name: "new", Description: "start a new session", ArgsHint: ""},
	{Name: "resume", Description: "resume a session", ArgsHint: ""},
	{Name: "name", Description: "name the current session", ArgsHint: "[name]"},
	{Name: "fork", Description: "fork the session from here", ArgsHint: ""},
	{Name: "clone", Description: "copy the session", ArgsHint: ""},
	{Name: "session", Description: "session information", ArgsHint: ""},
	{Name: "tree", Description: "navigate the session tree", ArgsHint: ""},
	{Name: "compact", Description: "curate older messages into a memory page", ArgsHint: "[instructions]"},
	{Name: "memory", Description: "open the memory pages folder", ArgsHint: ""},
	{Name: "copy", Description: "copy the last reply", ArgsHint: ""},
	{Name: "export", Description: "export the session", ArgsHint: "[path]"},
	{Name: "trust", Description: "save the trust decision for this directory", ArgsHint: ""},
	{Name: "skills", Description: "list loaded skills", ArgsHint: ""},
	{Name: "mcp", Description: "list MCP servers", ArgsHint: ""},
	{Name: "init", Description: "write an AGENTS.md for this repository", ArgsHint: ""},
	{Name: "reload", Description: "reload prompts, skills, themes, keybindings", ArgsHint: ""},
	{Name: "hotkeys", Description: "show keyboard shortcuts", ArgsHint: ""},
	{Name: "quit", Description: "exit ezpi", ArgsHint: ""},
}

// ParseCommand splits "/name args" into its parts. A leading slash is
// required; unknown commands still parse so the caller can report them.
func ParseCommand(input string) (name, args string, ok bool) {
	trimmed := strings.TrimSpace(input)
	if !strings.HasPrefix(trimmed, "/") {
		return "", "", false
	}
	trimmed = strings.TrimPrefix(trimmed, "/")
	name, args, _ = strings.Cut(trimmed, " ")
	name = strings.TrimSpace(name)
	args = strings.TrimSpace(args)
	if name == "" {
		return "", "", false
	}
	return strings.ToLower(name), args, true
}

func (a *App) commandInfos() []CommandInfo {
	infos := append([]CommandInfo(nil), builtinCommands...)
	for _, template := range a.meta.Templates {
		description := template.Description
		if description == "" {
			description = "prompt template"
		}
		infos = append(infos, CommandInfo{
			Name:        template.Name,
			Description: description,
			ArgsHint:    template.Hint,
		})
	}
	for _, skill := range a.meta.Skills {
		description := skill.Description
		if description == "" {
			description = "skill"
		}
		infos = append(infos, CommandInfo{
			Name:        "skill:" + skill.Name,
			Description: "load skill: " + oneLineText(description),
			ArgsHint:    "[request]",
		})
	}
	return infos
}

func oneLineText(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

// executeCommand runs a slash command.
func (a *App) executeCommand(name, args string) tea.Cmd {
	switch name {
	case "model":
		if args == "" {
			a.openModelPicker()
			return nil
		}
		providerID, modelID := splitModelRef(args, a.meta.Provider)
		return a.reload(ReloadOptions{Provider: providerID, Model: modelID, Thinking: a.meta.Thinking})
	case "thinking":
		if args == "" {
			a.note("thinking level: " + a.meta.Thinking)
			return nil
		}
		level, err := provider.ParseThinkingLevel(args)
		if err != nil {
			a.note("unknown thinking level: " + args)
			return nil
		}
		return a.reload(ReloadOptions{Provider: a.meta.Provider, Model: a.meta.Model, Thinking: string(level)})
	case "settings":
		a.openSettings()
		return nil
	case "new":
		return a.reload(ReloadOptions{NewSession: true})
	case "resume":
		return a.openResumePicker()
	case "name":
		if args == "" {
			a.note("session: " + a.meta.SessionID)
			return nil
		}
		if a.runner == nil {
			return nil
		}
		if err := a.runner.SetSessionName(args); err != nil {
			a.note("rename failed: " + err.Error())
			return nil
		}
		if err := a.host.SaveSetting("sessionName", args); err != nil {
			a.note("save failed: " + err.Error())
		}
		a.note("session named " + args)
		return nil
	case "fork", "clone":
		return a.reload(ReloadOptions{Fork: true})
	case "session":
		a.note("session " + a.meta.SessionID + "\nmodel " + a.meta.Provider + "/" + a.meta.Model + " · thinking " + a.meta.Thinking + "\n" + a.meta.SessionPath)
		return nil
	case "tree":
		return a.openTree()
	case "compact":
		if args != "" {
			a.note("note: custom compaction instructions are not supported yet")
		}
		return a.compact()
	case "memory":
		path := a.meta.MemoryDir
		host := a.host
		return func() tea.Msg { return pathDoneMsg{err: host.OpenPath(path)} }
	case "copy":
		return a.copyLast()
	case "export":
		return a.export(args)
	case "quit":
		a.quit = true
		return tea.Quit
	case "hotkeys":
		a.overlay = overlayHotkeys
		return nil
	case "trust":
		switch strings.ToLower(strings.TrimSpace(args)) {
		case "":
			state := "not trusted"
			if a.meta.Trusted {
				state = "trusted"
			}
			a.note("directory: " + a.meta.Cwd + "\nproject root: " + a.meta.ProjectRoot +
				"\ntrust: " + state + "\nuse /trust yes or /trust no to save a decision")
		case "yes", "on", "trust":
			return a.trustSelected(true)
		case "no", "off", "untrust", "deny":
			return a.trustSelected(false)
		default:
			a.note("usage: /trust [yes|no]")
		}
		return nil
	case "skills":
		if len(a.meta.Skills) == 0 {
			a.note("no skills loaded")
			return nil
		}
		var b strings.Builder
		for _, skill := range a.meta.Skills {
			fmt.Fprintf(&b, "%s (%s)\n  %s\n  %s\n", skill.Name, skill.Scope, oneLineText(skill.Description), skill.Path)
		}
		a.note(strings.TrimRight(b.String(), "\n"))
		return nil
	case "mcp":
		if strings.TrimSpace(args) == "" {
			if len(a.meta.MCPServers) == 0 {
				a.note("no MCP servers configured")
				return nil
			}
			var b strings.Builder
			for _, server := range a.meta.MCPServers {
				state := ""
				if !server.Enabled {
					state = " [disabled]"
				}
				line := server.Name + " (" + server.Type + ")" + state
				if server.Description != "" {
					line += " — " + oneLineText(server.Description)
				}
				b.WriteString(line + "\n")
			}
			b.WriteString("use /mcp NAME to list a server's tools")
			a.note(strings.TrimRight(b.String(), "\n"))
			return nil
		}
		name := strings.Fields(args)[0]
		for _, server := range a.meta.MCPServers {
			if strings.EqualFold(server.Name, name) {
				host := a.host
				return func() tea.Msg {
					tools, err := host.MCPTools(context.Background(), name)
					return mcpToolsMsg{name: name, tools: tools, err: err}
				}
			}
		}
		a.note("unknown MCP server: " + name)
		return nil
	case "init":
		return a.startRun(initPrompt, nil, true)
	case "reload":
		return a.loadResourcesCmd()
	}
	if strings.HasPrefix(name, "skill:") {
		return a.loadSkill(strings.TrimPrefix(name, "skill:"), args)
	}
	for _, template := range a.meta.Templates {
		if strings.EqualFold(template.Name, name) {
			text := pi.SubstituteArgs(template.Content, pi.ParseCommandArgs(args))
			return a.startRun(strings.TrimSpace(text), nil, true)
		}
	}
	a.note("unknown command: /" + name)
	return nil
}

// initPrompt asks the model to write a repository AGENTS.md, like pi's /init.
const initPrompt = "Create an AGENTS.md file for this repository. " +
	"Start by inspecting the build files, README, and source layout. " +
	"Document how to build, test, and run the project, plus conventions a new contributor must know. " +
	"Keep it concise and factual; write the file when you are done."

type compactDoneMsg struct{ err error }
type exportDoneMsg struct {
	path string
	err  error
}

func (a *App) compact() tea.Cmd {
	host := a.host
	return func() tea.Msg {
		return compactDoneMsg{err: host.Compact(context.Background())}
	}
}

func (a *App) export(path string) tea.Cmd {
	host := a.host
	return func() tea.Msg {
		written, err := host.Export(path)
		return exportDoneMsg{path: written, err: err}
	}
}

// splitModelRef parses "provider/model" or plain "model".
func splitModelRef(ref, defaultProvider string) (providerID, modelID string) {
	if strings.Contains(ref, "/") {
		providerID, modelID, _ = strings.Cut(ref, "/")
		return providerID, modelID
	}
	return defaultProvider, ref
}
