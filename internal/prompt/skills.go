package prompt

import "strings"

// maxSkillDescription is the per-skill description cap from Standards.md §8.3.
const maxSkillDescription = 200

// SkillList formats one line per skill:
//
//   - name (relative/path): description
//
// Skill bodies are not loaded here; they enter the context only when the
// model reads them.
func SkillList(skills []SkillLine) string {
	lines := make([]string, 0, len(skills))
	for _, skill := range skills {
		name := strings.TrimSpace(skill.Name)
		if name == "" {
			continue
		}
		line := "- " + name
		if path := strings.TrimSpace(skill.Path); path != "" {
			line += " (" + path + ")"
		}
		if description := strings.TrimSpace(skill.Description); description != "" {
			line += ": " + truncateRunes(description, maxSkillDescription)
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

func truncateRunes(text string, max int) string {
	runes := []rune(text)
	if len(runes) <= max {
		return text
	}
	return string(runes[:max-1]) + "…"
}
