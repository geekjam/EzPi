package cli

import (
	"path/filepath"

	"github.com/geekjam/ezpi/internal/config"
	"github.com/geekjam/ezpi/internal/pi"
	"github.com/geekjam/ezpi/internal/prompt"
	"github.com/geekjam/ezpi/internal/tui"
)

// resourceSet is everything discovered from the agent directory and the
// trusted project for one working directory. It is shared by the TUI, the
// ezpi skills command, and ezpi doctor so discovery order and warnings stay
// identical.
type resourceSet struct {
	AgentDir    string
	ProjectRoot string
	Trusted     bool
	TrustKnown  bool
	TrustPath   string
	Trust       *config.Trust
	Skills      []pi.Skill
	Templates   []pi.PromptTemplate
	Themes      []pi.ThemeInfo
	Compat      pi.Compat
	Warnings    []string
}

// loadResources reads trust.json and discovers user-level resources plus
// project resources when the directory (or an ancestor) is trusted. A missing
// trust entry means untrusted; callers decide whether to ask.
func loadResources(agentDir, cwd string, settings *config.Settings) (*resourceSet, error) {
	root := prompt.GitRoot(cwd)
	if root == "" {
		root = filepath.Clean(cwd)
	}
	trustPath := filepath.Join(agentDir, "trust.json")
	trust, err := config.LoadTrust(trustPath)
	if err != nil {
		return nil, err
	}
	trusted, trustKnown := trust.LookupClosest(cwd)

	set := &resourceSet{
		AgentDir:    agentDir,
		ProjectRoot: root,
		Trusted:     trusted,
		TrustKnown:  trustKnown,
		TrustPath:   trustPath,
		Trust:       trust,
	}
	skillDirs := []pi.SkillDir{{Dir: filepath.Join(agentDir, "skills"), Scope: "user"}}
	promptDirs := []pi.PromptDir{{Dir: filepath.Join(agentDir, "prompts"), Scope: "user"}}
	themeDirs := []pi.ThemeDir{{Dir: filepath.Join(agentDir, "themes"), Scope: "user"}}
	if trusted {
		projectConfig := filepath.Join(root, ".ezpi")
		skillDirs = append(skillDirs, pi.SkillDir{Dir: filepath.Join(projectConfig, "skills"), Scope: "project"})
		promptDirs = append(promptDirs, pi.PromptDir{Dir: filepath.Join(projectConfig, "prompts"), Scope: "project"})
		themeDirs = append(themeDirs, pi.ThemeDir{Dir: filepath.Join(projectConfig, "themes"), Scope: "project"})
	}
	skills, skillWarnings := pi.DiscoverSkills(skillDirs)
	templates, promptWarnings := pi.DiscoverPrompts(promptDirs)
	themes, themeWarnings := pi.DiscoverThemes(themeDirs)
	set.Skills = skills
	set.Templates = templates
	set.Themes = themes
	set.Warnings = append(set.Warnings, skillWarnings...)
	set.Warnings = append(set.Warnings, promptWarnings...)
	set.Warnings = append(set.Warnings, themeWarnings...)

	var packages []string
	if settings != nil {
		packages = settings.Packages
	}
	set.Compat = pi.ProbeCompat(agentDir, packages)
	return set, nil
}

// ThemeNames is the selectable theme list: built-ins first, then custom themes.
func (r *resourceSet) ThemeNames() []string {
	names := tui.BuiltinNames()
	for _, theme := range r.Themes {
		names = append(names, theme.Name)
	}
	return names
}

// ThemeDirs is the search path for custom themes, in precedence order.
func (r *resourceSet) ThemeDirs() []string {
	dirs := []string{filepath.Join(r.AgentDir, "themes")}
	if r.Trusted {
		dirs = append(dirs, filepath.Join(r.ProjectRoot, ".ezpi", "themes"))
	}
	return dirs
}

// SkillDirs reports the skill directories the environment block advertises.
// The user-level directory is always reported (it is a configuration
// location, like the agent dir); the project directory only when project
// resources are loaded, matching the discovery list built by loadResources.
func (r *resourceSet) SkillDirs() (user, project string) {
	user = filepath.Join(r.AgentDir, "skills")
	if r.Trusted {
		project = filepath.Join(r.ProjectRoot, ".ezpi", "skills")
	}
	return user, project
}

// SkillLines maps discovered skills onto the prompt package's one-line form.
// Skills with disable-model-invocation are left out: they remain available as
// /skill:name commands but are not advertised to the model (pi semantics).
func (r *resourceSet) SkillLines() []prompt.SkillLine {
	lines := make([]prompt.SkillLine, 0, len(r.Skills))
	for _, skill := range r.Skills {
		if skill.DisableModelInvocation {
			continue
		}
		base := r.AgentDir
		if skill.Scope == "project" {
			base = r.ProjectRoot
		}
		lines = append(lines, prompt.SkillLine{
			Name:        skill.Name,
			Path:        relativePath(base, skill.Path),
			Description: skill.Description,
		})
	}
	return lines
}

func relativePath(base, path string) string {
	if base == "" {
		return path
	}
	relative, err := filepath.Rel(base, path)
	if err != nil || relative == ".." || filepath.IsAbs(relative) {
		return path
	}
	return filepath.ToSlash(relative)
}
