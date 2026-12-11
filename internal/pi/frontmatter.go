package pi

import (
	"fmt"
	"strconv"
	"strings"
)

// frontmatter is the small YAML subset used by SKILL.md files and prompt
// templates: scalar string, boolean, and number values on `key: value` lines.
// Nested mappings are not needed by either format and are rejected.
type frontmatter map[string]any

// parseFrontmatter splits a Markdown file into its frontmatter and body. A
// file without an opening `---` line has an empty frontmatter and the whole
// content as its body, matching pi.
func parseFrontmatter(data []byte) (frontmatter, string, error) {
	text := strings.TrimPrefix(string(data), "\ufeff")
	lines := strings.Split(text, "\n")
	if len(lines) == 0 || strings.TrimSpace(strings.TrimSuffix(lines[0], "\r")) != "---" {
		return frontmatter{}, text, nil
	}
	values := frontmatter{}
	for i := 1; i < len(lines); i++ {
		line := strings.TrimSuffix(lines[i], "\r")
		if strings.TrimSpace(line) == "---" {
			body := strings.Join(lines[i+1:], "\n")
			body = strings.TrimPrefix(body, "\n")
			return values, body, nil
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
			// Continuation of a nested mapping, list, or block scalar that the
			// caller does not use; skip it rather than failing the file.
			continue
		}
		key, raw, ok := strings.Cut(line, ":")
		if !ok {
			return nil, "", fmt.Errorf("invalid frontmatter line %d: %q", i+1, line)
		}
		key = strings.TrimSpace(key)
		if key == "" {
			return nil, "", fmt.Errorf("invalid frontmatter line %d: empty key", i+1)
		}
		value := strings.TrimSpace(raw)
		if isBlockScalar(value) {
			var content []string
			for i+1 < len(lines) {
				next := strings.TrimSuffix(lines[i+1], "\r")
				if strings.TrimSpace(next) != "" && !strings.HasPrefix(next, " ") && !strings.HasPrefix(next, "\t") {
					break
				}
				i++
				content = append(content, next)
			}
			values[key] = foldBlockScalar(value, content)
			continue
		}
		parsed, err := parseScalar(value)
		if err != nil {
			return nil, "", fmt.Errorf("frontmatter %q: %w", key, err)
		}
		values[key] = parsed
	}
	return nil, "", fmt.Errorf("unterminated frontmatter: missing closing ---")
}

func isBlockScalar(value string) bool {
	switch value {
	case ">", ">-", ">+", "|", "|-", "|+":
		return true
	}
	return false
}

// foldBlockScalar implements the YAML block scalar subset used by SKILL.md
// descriptions: "|" keeps newlines, ">" folds them into spaces, and a "-"
// suffix strips the final newline.
func foldBlockScalar(header string, lines []string) string {
	indent := -1
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		spaces := len(line) - len(strings.TrimLeft(line, " \t"))
		if indent < 0 || spaces < indent {
			indent = spaces
		}
	}
	if indent < 0 {
		indent = 0
	}
	var parts []string
	for _, line := range lines {
		if len(line) >= indent {
			parts = append(parts, line[indent:])
		} else {
			parts = append(parts, strings.TrimSpace(line))
		}
	}
	literal := strings.HasPrefix(header, "|")
	var text string
	if literal {
		text = strings.Join(parts, "\n")
	} else {
		var folded []string
		for _, part := range parts {
			if strings.TrimSpace(part) == "" {
				folded = append(folded, "\n")
				continue
			}
			folded = append(folded, strings.TrimSpace(part))
		}
		text = strings.Join(folded, " ")
		text = strings.ReplaceAll(text, " \n ", "\n")
	}
	if !strings.HasSuffix(header, "+") {
		text = strings.TrimRight(text, "\n")
	}
	return strings.TrimSpace(text)
}

func parseScalar(raw string) (any, error) {
	if raw == "" {
		return "", nil
	}
	if raw[0] == '"' || raw[0] == '\'' {
		quote := raw[0]
		if len(raw) < 2 || raw[len(raw)-1] != quote {
			return nil, fmt.Errorf("unterminated quoted value")
		}
		inner := raw[1 : len(raw)-1]
		if quote == '"' {
			inner = strings.ReplaceAll(inner, `\"`, `"`)
		} else {
			inner = strings.ReplaceAll(inner, `\'`, `'`)
		}
		return inner, nil
	}
	switch strings.ToLower(raw) {
	case "true":
		return true, nil
	case "false":
		return false, nil
	}
	if number, err := strconv.ParseFloat(raw, 64); err == nil {
		return number, nil
	}
	return raw, nil
}

func frontmatterString(values frontmatter, key string) string {
	if value, ok := values[key].(string); ok {
		return value
	}
	return ""
}

func frontmatterBool(values frontmatter, key string) bool {
	value, _ := values[key].(bool)
	return value
}
