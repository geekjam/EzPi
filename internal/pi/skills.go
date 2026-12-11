package pi

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	maxSkillNameLength        = 64
	maxSkillDescriptionLength = 1024
)

// Skill is one discovered skill. The full instructions are not part of the
// startup context; read them with ReadSkillInstructions when the skill is used
// (Standards.md §8.3).
type Skill struct {
	Name                   string
	Description            string
	Path                   string // absolute path to SKILL.md
	BaseDir                string // directory containing SKILL.md
	Scope                  string // "user" or "project"
	DisableModelInvocation bool
}

// SkillDir is one directory to scan for skills. Scope is copied onto every
// skill found below it.
type SkillDir struct {
	Dir   string
	Scope string
}

// DiscoverSkills scans skill directories recursively. A directory containing
// SKILL.md is a skill root and is not traversed further; otherwise its
// subdirectories are scanned. Later duplicates keep the first skill and emit a
// warning, so user-level skills win over project skills.
func DiscoverSkills(dirs []SkillDir) ([]Skill, []string) {
	var skills []Skill
	var warnings []string
	seen := map[string]string{}
	for _, entry := range dirs {
		if strings.TrimSpace(entry.Dir) == "" {
			continue
		}
		found, foundWarnings := loadSkillsFromDir(entry.Dir, entry.Scope, true)
		warnings = append(warnings, foundWarnings...)
		for _, skill := range found {
			if previous, ok := seen[skill.Name]; ok {
				warnings = append(warnings, fmt.Sprintf("skill %q at %s ignored: the name is already used by %s", skill.Name, skill.Path, previous))
				continue
			}
			seen[skill.Name] = skill.Path
			skills = append(skills, skill)
		}
	}
	sort.SliceStable(skills, func(i, j int) bool { return skills[i].Name < skills[j].Name })
	return skills, warnings
}

func loadSkillsFromDir(dir, scope string, includeRoot bool) ([]Skill, []string) {
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return nil, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, []string{fmt.Sprintf("skills: cannot read %s: %v", dir, err)}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })

	// A directory with SKILL.md is one skill; do not scan inside it.
	for _, entry := range entries {
		if entry.Name() != "SKILL.md" || entry.IsDir() {
			continue
		}
		skill, warnings := loadSkillFile(filepath.Join(dir, "SKILL.md"), scope)
		if skill == nil {
			return nil, warnings
		}
		return []Skill{*skill}, warnings
	}
	if !includeRoot {
		return nil, nil
	}

	var skills []Skill
	var warnings []string
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") || name == "node_modules" {
			continue
		}
		if !entry.IsDir() {
			continue
		}
		found, foundWarnings := loadSkillsFromDir(filepath.Join(dir, name), scope, true)
		skills = append(skills, found...)
		warnings = append(warnings, foundWarnings...)
	}
	return skills, warnings
}

func loadSkillFile(path, scope string) (*Skill, []string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, []string{fmt.Sprintf("skill %s: %v", path, err)}
	}
	values, _, err := parseFrontmatter(data)
	if err != nil {
		return nil, []string{fmt.Sprintf("skill %s: %v", path, err)}
	}
	name := frontmatterString(values, "name")
	if name == "" {
		name = filepath.Base(filepath.Dir(path))
	}
	description := strings.TrimSpace(frontmatterString(values, "description"))
	var warnings []string
	if description == "" {
		warnings = append(warnings, fmt.Sprintf("skill %s skipped: description is required", path))
		return nil, warnings
	}
	if len(description) > maxSkillDescriptionLength {
		warnings = append(warnings, fmt.Sprintf("skill %s: description exceeds %d characters", path, maxSkillDescriptionLength))
	}
	for _, message := range validateSkillName(name) {
		warnings = append(warnings, fmt.Sprintf("skill %s: %s", path, message))
	}
	return &Skill{
		Name:                   name,
		Description:            description,
		Path:                   path,
		BaseDir:                filepath.Dir(path),
		Scope:                  scope,
		DisableModelInvocation: frontmatterBool(values, "disable-model-invocation"),
	}, warnings
}

func validateSkillName(name string) []string {
	var problems []string
	if len(name) > maxSkillNameLength {
		problems = append(problems, fmt.Sprintf("name exceeds %d characters (%d)", maxSkillNameLength, len(name)))
	}
	if !isLowerAlphaNumericDash(name) {
		problems = append(problems, "name contains invalid characters (lowercase a-z, 0-9, hyphens only)")
	}
	if strings.HasPrefix(name, "-") || strings.HasSuffix(name, "-") {
		problems = append(problems, "name must not start or end with a hyphen")
	}
	if strings.Contains(name, "--") {
		problems = append(problems, "name must not contain consecutive hyphens")
	}
	return problems
}

func isLowerAlphaNumericDash(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
			return false
		}
	}
	return true
}

// ReadSkillInstructions returns the SKILL.md body without its frontmatter.
// This is what /skill:name sends to the model.
func ReadSkillInstructions(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	_, body, err := parseFrontmatter(data)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(body), nil
}
