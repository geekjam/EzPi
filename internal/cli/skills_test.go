package cli

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/geekjam/ezpi/internal/pi"
)

func TestSkillLinesSkipDisabledAndRelativize(t *testing.T) {
	agentDir := t.TempDir()
	projectRoot := t.TempDir()
	resources := &resourceSet{
		AgentDir:    agentDir,
		ProjectRoot: projectRoot,
		Skills: []pi.Skill{
			{Name: "user-skill", Path: filepath.Join(agentDir, "skills", "user-skill", "SKILL.md"), Description: "user"},
			{Name: "hidden-skill", Path: filepath.Join(agentDir, "skills", "hidden", "SKILL.md"), DisableModelInvocation: true},
			{Name: "project-skill", Scope: "project", Path: filepath.Join(projectRoot, ".ezpi", "skills", "proj", "SKILL.md"), Description: "project"},
		},
	}
	lines := resources.SkillLines()
	if len(lines) != 2 {
		t.Fatalf("lines = %+v; disable-model-invocation must be skipped", lines)
	}
	if lines[0].Name != "user-skill" || lines[0].Path != "skills/user-skill/SKILL.md" {
		t.Errorf("user line = %+v", lines[0])
	}
	if lines[1].Name != "project-skill" || !strings.HasPrefix(lines[1].Path, ".ezpi/skills/proj") {
		t.Errorf("project line = %+v", lines[1])
	}
}

func TestSkillDirs(t *testing.T) {
	agentDir := t.TempDir()
	projectRoot := t.TempDir()

	trusted := &resourceSet{AgentDir: agentDir, ProjectRoot: projectRoot, Trusted: true}
	user, project := trusted.SkillDirs()
	if user != filepath.Join(agentDir, "skills") {
		t.Errorf("user skills dir = %q", user)
	}
	if project != filepath.Join(projectRoot, ".ezpi", "skills") {
		t.Errorf("project skills dir = %q", project)
	}

	untrusted := &resourceSet{AgentDir: agentDir, ProjectRoot: projectRoot}
	user, project = untrusted.SkillDirs()
	if user != filepath.Join(agentDir, "skills") {
		t.Errorf("untrusted user skills dir = %q", user)
	}
	if project != "" {
		t.Errorf("untrusted project skills dir = %q, want empty", project)
	}
}

func TestThemeNamesIncludeCustom(t *testing.T) {
	resources := &resourceSet{Themes: []pi.ThemeInfo{{Name: "mine"}, {Name: "other"}}}
	names := strings.Join(resources.ThemeNames(), ",")
	if !strings.Contains(names, "system,dark,light") || !strings.Contains(names, "mine") || !strings.Contains(names, "other") {
		t.Errorf("names = %q", names)
	}
}
