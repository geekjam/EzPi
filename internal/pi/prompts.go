package pi

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// PromptTemplate is one Markdown prompt template from a prompts directory.
type PromptTemplate struct {
	Name         string
	Description  string
	ArgumentHint string
	Content      string
	Path         string
	Scope        string
}

// PromptDir is one directory of direct .md children to load.
type PromptDir struct {
	Dir   string
	Scope string
}

// DiscoverPrompts loads direct .md children from each directory. Nested files
// are ignored, matching pi's conventional prompt directories. Later duplicates
// keep the first template and emit a warning.
func DiscoverPrompts(dirs []PromptDir) ([]PromptTemplate, []string) {
	var templates []PromptTemplate
	var warnings []string
	seen := map[string]string{}
	for _, entry := range dirs {
		if strings.TrimSpace(entry.Dir) == "" {
			continue
		}
		found, foundWarnings := loadTemplatesFromDir(entry.Dir, entry.Scope)
		warnings = append(warnings, foundWarnings...)
		for _, template := range found {
			if previous, ok := seen[template.Name]; ok {
				warnings = append(warnings, fmt.Sprintf("prompt %q at %s ignored: the name is already used by %s", template.Name, template.Path, previous))
				continue
			}
			seen[template.Name] = template.Path
			templates = append(templates, template)
		}
	}
	sort.SliceStable(templates, func(i, j int) bool { return templates[i].Name < templates[j].Name })
	return templates, warnings
}

func loadTemplatesFromDir(dir, scope string) ([]PromptTemplate, []string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, []string{fmt.Sprintf("prompts: cannot read %s: %v", dir, err)}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	var templates []PromptTemplate
	var warnings []string
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		template, err := loadTemplate(path, scope)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("prompt %s: %v", path, err))
			continue
		}
		templates = append(templates, *template)
	}
	return templates, warnings
}

func loadTemplate(path, scope string) (*PromptTemplate, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	values, body, err := parseFrontmatter(data)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSuffix(filepath.Base(path), ".md")
	description := strings.TrimSpace(frontmatterString(values, "description"))
	if description == "" {
		for _, line := range strings.Split(body, "\n") {
			if strings.TrimSpace(line) != "" {
				description = truncateDescription(strings.TrimSpace(line))
				break
			}
		}
	}
	return &PromptTemplate{
		Name:         name,
		Description:  description,
		ArgumentHint: strings.TrimSpace(frontmatterString(values, "argument-hint")),
		Content:      body,
		Path:         path,
		Scope:        scope,
	}, nil
}

func truncateDescription(line string) string {
	const limit = 60
	if len(line) <= limit {
		return line
	}
	return line[:limit] + "..."
}

// ParseCommandArgs splits a command argument string with shell-like quoting.
// Quotes only open at the start of an argument, an unclosed quote is kept as
// text, and a backslash before the opening quote character keeps it literal.
func ParseCommandArgs(argsString string) []string {
	var args []string
	current := ""
	hasToken := false
	var quote rune
	quoteStart := 0
	runes := []rune(argsString)
	for i := 0; i < len(runes); i++ {
		char := runes[i]
		switch {
		case quote != 0:
			if char == '\\' && i+1 < len(runes) && runes[i+1] == quote {
				current += string(quote)
				i++
			} else if char == quote {
				quote = 0
			} else {
				current += string(char)
			}
		case (char == '"' || char == '\'') && !hasToken:
			quote = char
			quoteStart = i
			hasToken = true
		case isSpace(char):
			if hasToken {
				args = append(args, current)
				current = ""
				hasToken = false
			}
		default:
			current += string(char)
			hasToken = true
		}
		if quote != 0 && i == len(runes)-1 {
			// Unclosed quote: keep the quote character as text and re-read the
			// rest as unquoted input.
			quote = 0
			current = string(runes[quoteStart])
			i = quoteStart
		}
	}
	if hasToken {
		args = append(args, current)
	}
	return args
}

func isSpace(char rune) bool {
	return char == ' ' || char == '\t' || char == '\n' || char == '\r' || char == '\v' || char == '\f'
}

var argumentPattern = regexp.MustCompile(`\$\{(\d+|ARGUMENTS|@):-([^}]*)\}|\$\{@:(\d+)(?::(\d+))?\}|\$(ARGUMENTS|@|\d+)`)

// SubstituteArgs expands $1, $@, $ARGUMENTS, ${N:-default}, ${@:-default},
// ${@:N}, and ${@:N:L} in template content. Substituted values are not
// expanded again.
func SubstituteArgs(content string, args []string) string {
	all := strings.Join(args, " ")
	return argumentPattern.ReplaceAllStringFunc(content, func(match string) string {
		groups := argumentPattern.FindStringSubmatch(match)
		if groups[2] != "" || groups[1] != "" {
			target, fallback := groups[1], groups[2]
			var value string
			if target == "@" || target == "ARGUMENTS" {
				value = all
			} else {
				index, _ := strconv.Atoi(target)
				if index >= 1 && index <= len(args) {
					value = args[index-1]
				}
			}
			if value != "" {
				return value
			}
			return fallback
		}
		if groups[3] != "" {
			start, _ := strconv.Atoi(groups[3])
			start--
			if start < 0 {
				start = 0
			}
			if start > len(args) {
				return ""
			}
			if groups[4] != "" {
				length, _ := strconv.Atoi(groups[4])
				end := start + length
				if end > len(args) {
					end = len(args)
				}
				return strings.Join(args[start:end], " ")
			}
			return strings.Join(args[start:], " ")
		}
		simple := groups[5]
		if simple == "@" || simple == "ARGUMENTS" {
			return all
		}
		index, _ := strconv.Atoi(simple)
		if index >= 1 && index <= len(args) {
			return args[index-1]
		}
		return ""
	})
}

// ExpandTemplate substitutes the argument string into a template.
func ExpandTemplate(template *PromptTemplate, argsString string) string {
	return SubstituteArgs(template.Content, ParseCommandArgs(argsString))
}
