// Package prompt assembles the system prompt from the built-in runtime
// description, the environment block, instruction files, and the skill list
// (Standards.md §8). Tool descriptions travel in the provider request, not in
// the system text.
package prompt

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

//go:embed prompt.md
var builtinPrompt string

// MemoryDirPlaceholder is replaced with the session's memory page directory.
// The pages live in the session state directory, so the placeholder carries an
// absolute path the model can open from any working directory.
const MemoryDirPlaceholder = "{{MEMORY_DIR}}"

// ToolsNotePlaceholder is replaced with the tool description of the session.
const ToolsNotePlaceholder = "{{TOOLS_NOTE}}"

// MCPServerInfo is one connected MCP server for the tool description.
type MCPServerInfo struct {
	Name   string
	Prefix string
	Tools  int
}

// SkillLine is one skill entry for the system prompt.
type SkillLine struct {
	Name        string
	Path        string
	Description string
}

// Options configure Build.
type Options struct {
	AgentDir  string
	Cwd       string
	MemoryDir string
	// Trusted loads project instruction files. Non-interactive runs pass
	// false until the trust store is wired up (task 006).
	Trusted bool
	Skills  []SkillLine
	// MCP lists the connected MCP servers, in registration order. It is
	// empty when no server is configured or every connection failed.
	MCP []MCPServerInfo
	// Extensions lists the enabled extension tools that declared a prompt
	// snippet, in registration order (README.md §7.2).
	Extensions []ToolLine
	Shell      string
	// Now and GOOS are injectable for deterministic tests.
	Now  time.Time
	GOOS string
	// GitRoot overrides repository root detection when set.
	GitRoot string
}

// Sections is the assembled system prompt. Empty sections are omitted.
type Sections struct {
	Preamble     string
	Environment  string
	Instructions string
	Skills       string
}

// Build assembles the prompt sections.
func Build(opts Options) (*Sections, error) {
	preamble, err := loadPreamble(opts.AgentDir, opts.MemoryDir, toolsNote(opts.MCP, opts.Extensions))
	if err != nil {
		return nil, err
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	goos := opts.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}
	gitRoot := opts.GitRoot
	if gitRoot == "" {
		gitRoot = GitRoot(opts.Cwd)
	}
	sections := &Sections{
		Preamble: preamble,
		Environment: environmentBlock(environment{
			Cwd:      opts.Cwd,
			GOOS:     goos,
			GOARCH:   runtime.GOARCH,
			Shell:    opts.Shell,
			Date:     now.Format("2006-01-02"),
			GitRoot:  gitRoot,
			AgentDir: opts.AgentDir,
		}),
	}
	files := InstructionFiles(opts.AgentDir, opts.Cwd, opts.Trusted)
	if len(files) > 0 {
		text, err := LoadInstructions(files)
		if err != nil {
			return nil, err
		}
		sections.Instructions = text
	}
	if list := SkillList(opts.Skills); list != "" {
		sections.Skills = "Skills:\n" + list
	}
	return sections, nil
}

// System joins the non-empty sections with blank lines.
func (s *Sections) System() string {
	parts := make([]string, 0, 4)
	for _, part := range []string{s.Preamble, s.Environment, s.Instructions, s.Skills} {
		if strings.TrimSpace(part) != "" {
			parts = append(parts, strings.TrimSpace(part))
		}
	}
	return strings.Join(parts, "\n\n")
}

func loadPreamble(agentDir, memoryDir, toolsNote string) (string, error) {
	text := builtinPrompt
	if agentDir != "" {
		if data, err := os.ReadFile(filepath.Join(agentDir, "SYSTEM.md")); err == nil {
			text = string(data)
		} else if !os.IsNotExist(err) {
			return "", fmt.Errorf("read SYSTEM.md: %w", err)
		}
	}
	text = strings.ReplaceAll(text, MemoryDirPlaceholder, memoryDir)
	text = strings.TrimSpace(text)

	if agentDir != "" {
		if data, err := os.ReadFile(filepath.Join(agentDir, "APPEND_SYSTEM.md")); err == nil {
			text += "\n\n" + strings.TrimSpace(string(data))
		} else if !os.IsNotExist(err) {
			return "", fmt.Errorf("read APPEND_SYSTEM.md: %w", err)
		}
	}
	// Replacement happens after APPEND_SYSTEM.md so a custom prompt can
	// position the tool description with the same placeholder.
	text = strings.ReplaceAll(text, ToolsNotePlaceholder, toolsNote)
	return text, nil
}

// ToolLine is one non-bash tool the prompt should mention. Extension tools
// carry the snippet their registration declared.
type ToolLine struct {
	Name    string
	Snippet string
}

// toolsNote describes the tool set: bash, any enabled extension tools, and the
// connected MCP servers. Tool schemas themselves travel in the provider
// request; this paragraph only gives names and usage guidance.
func toolsNote(servers []MCPServerInfo, extensions []ToolLine) string {
	var b strings.Builder
	switch {
	case len(servers) == 0 && len(extensions) == 0:
		return "You have one tool: bash. Use it to explore, edit files, run tests, and check your work. " +
			"You may choose your own timeouts or run long commands in the background."
	case len(servers) == 0:
		b.WriteString("You have bash and these tools:\n")
	case len(extensions) == 0:
		b.WriteString("You have bash and MCP tools from the following servers:\n")
	default:
		b.WriteString("You have bash, these tools, and MCP tools from the following servers:\n")
	}
	for _, extension := range extensions {
		snippet := extension.Snippet
		if snippet == "" {
			snippet = "extension tool"
		}
		fmt.Fprintf(&b, "- %s: %s\n", extension.Name, snippet)
	}
	for _, server := range servers {
		prefix := server.Prefix
		if prefix == "" {
			prefix = server.Name
		}
		label := "tools"
		if server.Tools == 1 {
			label = "tool"
		}
		fmt.Fprintf(&b, "- %s: %s_* (%d %s)\n", server.Name, prefix, server.Tools, label)
	}
	b.WriteString("Use bash to explore, edit files, run tests, and check your work; ")
	if len(servers) > 0 {
		b.WriteString("use an MCP tool when it directly matches the task. ")
	} else {
		b.WriteString("use one of these tools when it directly matches the task. ")
	}
	b.WriteString("You may choose your own timeouts or run long commands in the background.")
	return b.String()
}

type environment struct {
	Cwd      string
	GOOS     string
	GOARCH   string
	Shell    string
	Date     string
	GitRoot  string
	AgentDir string
}

func environmentBlock(env environment) string {
	var b strings.Builder
	b.WriteString("Environment:\n")
	fmt.Fprintf(&b, "- cwd: %s\n", env.Cwd)
	fmt.Fprintf(&b, "- os: %s/%s\n", env.GOOS, env.GOARCH)
	if env.Shell != "" {
		fmt.Fprintf(&b, "- shell: %s\n", env.Shell)
	}
	fmt.Fprintf(&b, "- date: %s\n", env.Date)
	if env.GitRoot != "" {
		fmt.Fprintf(&b, "- git root: %s\n", env.GitRoot)
	}
	if env.AgentDir != "" {
		fmt.Fprintf(&b, "- agent dir: %s\n", env.AgentDir)
	}
	return strings.TrimRight(b.String(), "\n")
}
