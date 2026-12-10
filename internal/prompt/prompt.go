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

// ContextPathPlaceholder is replaced with the session's editable context path.
const ContextPathPlaceholder = "{{CONTEXT_PATH}}"

// SkillLine is one skill entry for the system prompt.
type SkillLine struct {
	Name        string
	Path        string
	Description string
}

// Options configure Build.
type Options struct {
	AgentDir    string
	Cwd         string
	ContextPath string
	// Trusted loads project instruction files. Non-interactive runs pass
	// false until the trust store is wired up (task 006).
	Trusted bool
	Skills  []SkillLine
	Shell   string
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
	preamble, err := loadPreamble(opts.AgentDir, opts.ContextPath)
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

func loadPreamble(agentDir, contextPath string) (string, error) {
	text := builtinPrompt
	if agentDir != "" {
		if data, err := os.ReadFile(filepath.Join(agentDir, "SYSTEM.md")); err == nil {
			text = string(data)
		} else if !os.IsNotExist(err) {
			return "", fmt.Errorf("read SYSTEM.md: %w", err)
		}
	}
	text = strings.ReplaceAll(text, ContextPathPlaceholder, contextPath)
	text = strings.TrimSpace(text)

	if agentDir != "" {
		if data, err := os.ReadFile(filepath.Join(agentDir, "APPEND_SYSTEM.md")); err == nil {
			text += "\n\n" + strings.TrimSpace(string(data))
		} else if !os.IsNotExist(err) {
			return "", fmt.Errorf("read APPEND_SYSTEM.md: %w", err)
		}
	}
	return text, nil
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
