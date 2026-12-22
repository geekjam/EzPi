package prompt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestBuildPreambleAndEnvironment(t *testing.T) {
	agentDir := t.TempDir()
	cwd := t.TempDir()
	memoryDir := filepath.Join(agentDir, "sessions", "--E--MyWork-foo--", "s1", "memory")

	sections, err := Build(Options{
		AgentDir:         agentDir,
		Cwd:              cwd,
		MemoryDir:        memoryDir,
		Shell:            "/bin/bash",
		Language:         "zh-CN",
		SkillsDir:        filepath.Join(agentDir, "skills"),
		ProjectSkillsDir: filepath.Join(cwd, ".ezpi", "skills"),
		ExecPath:         "/usr/local/bin/ezpi",
		Now:              time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC),
		GOOS:             "linux",
		GitRoot:          cwd,
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if !strings.Contains(sections.Preamble, memoryDir) {
		t.Errorf("preamble does not mention the memory directory:\n%s", sections.Preamble)
	}
	if strings.Contains(sections.Preamble, MemoryDirPlaceholder) {
		t.Error("placeholder was not replaced")
	}
	// The model no longer manages context.json: the prompt must not mention it.
	if strings.Contains(sections.Preamble, "context.json") {
		t.Errorf("preamble still describes context.json:\n%s", sections.Preamble)
	}
	if !strings.Contains(sections.Preamble, "INDEX.md") {
		t.Errorf("preamble does not point at the memory index:\n%s", sections.Preamble)
	}
	if !strings.Contains(sections.Preamble, "You have one tool: bash.") {
		t.Errorf("preamble does not describe the default tool set:\n%s", sections.Preamble)
	}
	if strings.Contains(sections.Preamble, ToolsNotePlaceholder) {
		t.Error("tools note placeholder was not replaced")
	}
	for _, want := range []string{"- cwd: " + cwd, "- os: linux/", "- date: 2026-12-11",
		"- shell: /bin/bash", "- language: zh-CN", "- git root: " + cwd,
		"- agent dir: " + agentDir, "- skills dir: " + filepath.Join(agentDir, "skills"),
		"- project skills dir: " + filepath.Join(cwd, ".ezpi", "skills"),
		"- executable: /usr/local/bin/ezpi"} {
		if !strings.Contains(sections.Environment, want) {
			t.Errorf("environment missing %q:\n%s", want, sections.Environment)
		}
	}
	if !strings.Contains(sections.System(), sections.Environment) {
		t.Error("System() should include the environment block")
	}
}

func TestEnvironmentBlockFieldOrder(t *testing.T) {
	env := environment{
		Cwd: "/work", GOOS: "linux", GOARCH: "amd64", Shell: "/bin/bash",
		Language: "zh-CN", Date: "2026-12-18", GitRoot: "/work",
		AgentDir: "/home/u/.ezpi", SkillsDir: "/home/u/.ezpi/skills",
		ProjectSkillsDir: "/work/.ezpi/skills", ExecPath: "/usr/local/bin/ezpi",
	}
	want := strings.Join([]string{
		"Environment:",
		"- cwd: /work",
		"- os: linux/amd64",
		"- shell: /bin/bash",
		"- language: zh-CN",
		"- date: 2026-12-18",
		"- git root: /work",
		"- agent dir: /home/u/.ezpi",
		"- skills dir: /home/u/.ezpi/skills",
		"- project skills dir: /work/.ezpi/skills",
		"- executable: /usr/local/bin/ezpi",
	}, "\n")
	if got := environmentBlock(env); got != want {
		t.Errorf("environment block =\n%s\nwant\n%s", got, want)
	}

	// The project skills dir disappears when the project is untrusted; the
	// user-level skills dir stays (it reports a configuration location).
	env.ProjectSkillsDir = ""
	want = strings.Join([]string{
		"Environment:",
		"- cwd: /work",
		"- os: linux/amd64",
		"- shell: /bin/bash",
		"- language: zh-CN",
		"- date: 2026-12-18",
		"- git root: /work",
		"- agent dir: /home/u/.ezpi",
		"- skills dir: /home/u/.ezpi/skills",
		"- executable: /usr/local/bin/ezpi",
	}, "\n")
	if got := environmentBlock(env); got != want {
		t.Errorf("environment block without project skills dir =\n%s\nwant\n%s", got, want)
	}

	// Every optional field empty: the required lines remain and no optional
	// line appears.
	env = environment{Cwd: "/work", GOOS: "linux", GOARCH: "amd64", Date: "2026-12-18"}
	want = strings.Join([]string{
		"Environment:",
		"- cwd: /work",
		"- os: linux/amd64",
		"- date: 2026-12-18",
	}, "\n")
	if got := environmentBlock(env); got != want {
		t.Errorf("minimal environment block =\n%s\nwant\n%s", got, want)
	}
}

func TestBuildSystemAndAppendFiles(t *testing.T) {
	agentDir := t.TempDir()
	writeFile(t, filepath.Join(agentDir, "SYSTEM.md"), "Custom system for {{MEMORY_DIR}}")
	writeFile(t, filepath.Join(agentDir, "APPEND_SYSTEM.md"), "Extra rules")

	sections, err := Build(Options{
		AgentDir: agentDir, Cwd: t.TempDir(), MemoryDir: "/memory",
		GOOS: "linux", Now: time.Unix(0, 0),
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if !strings.HasPrefix(sections.Preamble, "Custom system for /memory") {
		t.Errorf("preamble = %q", sections.Preamble)
	}
	if !strings.HasSuffix(sections.Preamble, "Extra rules") {
		t.Errorf("APPEND_SYSTEM.md not appended: %q", sections.Preamble)
	}
}

func TestBuildToolsNote(t *testing.T) {
	sections, err := Build(Options{
		AgentDir: t.TempDir(), Cwd: t.TempDir(), MemoryDir: "/memory",
		GOOS: "linux", Now: time.Unix(0, 0),
		MCP: []MCPServerInfo{
			{Name: "zword", Prefix: "zword", Tools: 2},
			{Name: "files", Prefix: "files", Tools: 1},
		},
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	for _, want := range []string{
		"You have bash and MCP tools from the following servers:",
		"- zword: zword_* (2 tools)",
		"- files: files_* (1 tool)",
	} {
		if !strings.Contains(sections.Preamble, want) {
			t.Errorf("preamble missing %q:\n%s", want, sections.Preamble)
		}
	}
	if strings.Contains(sections.Preamble, "You have one tool: bash.") {
		t.Error("preamble still claims bash is the only tool")
	}
}

func TestBuildToolsNoteInAppendOnly(t *testing.T) {
	agentDir := t.TempDir()
	writeFile(t, filepath.Join(agentDir, "SYSTEM.md"), "Custom system")
	writeFile(t, filepath.Join(agentDir, "APPEND_SYSTEM.md"), "{{TOOLS_NOTE}}")

	sections, err := Build(Options{
		AgentDir: agentDir, Cwd: t.TempDir(), MemoryDir: "/memory",
		GOOS: "linux", Now: time.Unix(0, 0),
		MCP: []MCPServerInfo{{Name: "zword", Prefix: "zword", Tools: 3}},
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if strings.Contains(sections.Preamble, "You have one tool: bash.") {
		t.Error("a custom SYSTEM.md must not gain the default note")
	}
	if !strings.Contains(sections.Preamble, "- zword: zword_* (3 tools)") {
		t.Errorf("APPEND_SYSTEM.md placeholder not replaced:\n%s", sections.Preamble)
	}
}

func TestInstructionChain(t *testing.T) {
	root := t.TempDir()
	agentDir := t.TempDir()
	writeFile(t, filepath.Join(root, ".git", "HEAD"), "ref: refs/heads/main\n")
	writeFile(t, filepath.Join(agentDir, "AGENTS.md"), "agent rules")
	writeFile(t, filepath.Join(root, "AGENTS.md"), "root rules")
	a := filepath.Join(root, "a")
	b := filepath.Join(a, "b")
	c := filepath.Join(b, "c")
	writeFile(t, filepath.Join(a, "AGENTS.md"), "a rules")
	writeFile(t, filepath.Join(a, "AGENTS.override.md"), "a override")
	writeFile(t, filepath.Join(b, "CLAUDE.md"), "b claude")
	if err := os.MkdirAll(c, 0o755); err != nil {
		t.Fatal(err)
	}

	if got := GitRoot(c); got != root {
		t.Fatalf("GitRoot = %q, want %q", got, root)
	}

	files := InstructionFiles(agentDir, c, true)
	want := []string{
		filepath.Join(agentDir, "AGENTS.md"),
		filepath.Join(root, "AGENTS.md"),
		filepath.Join(a, "AGENTS.override.md"),
		filepath.Join(b, "CLAUDE.md"),
	}
	if len(files) != len(want) {
		t.Fatalf("files = %v", files)
	}
	for i := range want {
		if files[i] != want[i] {
			t.Errorf("files[%d] = %q, want %q", i, files[i], want[i])
		}
	}

	text, err := LoadInstructions(files)
	if err != nil {
		t.Fatalf("LoadInstructions: %v", err)
	}
	for _, want := range []string{"agent rules", "root rules", "a override", "b claude"} {
		if !strings.Contains(text, want) {
			t.Errorf("instructions missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "a rules") {
		t.Error("AGENTS.override.md should win over AGENTS.md")
	}

	untrusted := InstructionFiles(agentDir, c, false)
	if len(untrusted) != 1 || untrusted[0] != filepath.Join(agentDir, "AGENTS.md") {
		t.Errorf("untrusted files = %v", untrusted)
	}
}

func TestSkillListFormatting(t *testing.T) {
	long := strings.Repeat("é", 300)
	list := SkillList([]SkillLine{
		{Name: "ezrun", Path: "skills/ezrun/SKILL.md", Description: "Execute task files."},
		{Name: "", Description: "ignored"},
		{Name: "long", Path: "long/SKILL.md", Description: long},
	})
	lines := strings.Split(list, "\n")
	if len(lines) != 2 {
		t.Fatalf("lines = %d:\n%s", len(lines), list)
	}
	if lines[0] != "- ezrun (skills/ezrun/SKILL.md): Execute task files." {
		t.Errorf("line 0 = %q", lines[0])
	}
	if !strings.HasPrefix(lines[1], "- long (long/SKILL.md): ") {
		t.Errorf("line 1 = %q", lines[1])
	}
	description := strings.TrimPrefix(lines[1], "- long (long/SKILL.md): ")
	if len([]rune(description)) != 200 {
		t.Errorf("description runes = %d, want 200", len([]rune(description)))
	}
	if !strings.HasSuffix(description, "…") {
		t.Errorf("description should end with an ellipsis: %q", description)
	}
}

func TestBuildToolsNoteWithExtensions(t *testing.T) {
	sections, err := Build(Options{
		AgentDir: t.TempDir(), Cwd: t.TempDir(), MemoryDir: "/memory",
		GOOS: "linux", Now: time.Unix(0, 0),
		Extensions: []ToolLine{
			{Name: "ask_user_question", Snippet: "Ask the user 1-4 structured questions"},
			{Name: "quiet_tool", Snippet: ""},
		},
		MCP: []MCPServerInfo{{Name: "zword", Prefix: "zword", Tools: 2}},
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	for _, want := range []string{
		"You have bash, these tools, and MCP tools from the following servers:",
		"- ask_user_question: Ask the user 1-4 structured questions",
		"- quiet_tool: extension tool",
		"- zword: zword_* (2 tools)",
	} {
		if !strings.Contains(sections.Preamble, want) {
			t.Errorf("preamble missing %q:\n%s", want, sections.Preamble)
		}
	}
}

func TestBuildToolsNoteExtensionsOnly(t *testing.T) {
	sections, err := Build(Options{
		AgentDir: t.TempDir(), Cwd: t.TempDir(), MemoryDir: "/memory",
		GOOS: "linux", Now: time.Unix(0, 0),
		Extensions: []ToolLine{{Name: "ask_user_question", Snippet: "Ask the user"}},
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if !strings.Contains(sections.Preamble, "You have bash and these tools:") {
		t.Errorf("preamble = %q", sections.Preamble)
	}
	if !strings.Contains(sections.Preamble, "- ask_user_question: Ask the user") {
		t.Errorf("preamble = %q", sections.Preamble)
	}
}

func TestBuildToolsNoteImageHint(t *testing.T) {
	base := Options{AgentDir: t.TempDir(), Cwd: t.TempDir(), MemoryDir: "/memory", GOOS: "linux", Now: time.Unix(0, 0)}

	withHint, err := Build(base)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if !strings.Contains(withHint.Preamble, imageHintText) {
		t.Errorf("default preamble missing the image hint:\n%s", withHint.Preamble)
	}
	if !strings.Contains(withHint.Preamble, "You have one tool: bash.") {
		t.Errorf("preamble lost the bash sentence:\n%s", withHint.Preamble)
	}

	nested := base
	nested.Nested = true
	withoutHint, err := Build(nested)
	if err != nil {
		t.Fatalf("Build nested: %v", err)
	}
	if strings.Contains(withoutHint.Preamble, imageHintText) || strings.Contains(withoutHint.Preamble, "ezpi --no-session") {
		t.Errorf("nested preamble still has the image hint:\n%s", withoutHint.Preamble)
	}
	if !strings.Contains(withoutHint.Preamble, "You have one tool: bash.") {
		t.Errorf("nested preamble lost the bash sentence:\n%s", withoutHint.Preamble)
	}

	withMCP := base
	withMCP.MCP = []MCPServerInfo{{Name: "zword", Prefix: "zword", Tools: 2}}
	sections, err := Build(withMCP)
	if err != nil {
		t.Fatalf("Build MCP: %v", err)
	}
	if !strings.Contains(sections.Preamble, imageHintText) {
		t.Errorf("MCP preamble missing the image hint:\n%s", sections.Preamble)
	}
	if !strings.Contains(sections.Preamble, "use an MCP tool when it directly matches the task. "+imageHintText) {
		t.Errorf("image hint is not after the MCP sentence:\n%s", sections.Preamble)
	}

	withExt := base
	withExt.Extensions = []ToolLine{{Name: "ask_user_question", Snippet: "ask the user"}}
	extSections, err := Build(withExt)
	if err != nil {
		t.Fatalf("Build extension: %v", err)
	}
	if !strings.Contains(extSections.Preamble, imageHintText) {
		t.Errorf("extension preamble missing the image hint:\n%s", extSections.Preamble)
	}
}
