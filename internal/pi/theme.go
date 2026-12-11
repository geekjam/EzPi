package pi

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Theme is a validated pi theme file. Color values stay in their raw JSON
// form; internal/tui converts them to terminal colors. Validation rejects
// unknown top-level fields and color tokens that are neither a supported color
// literal, a 256-color index, a variable reference, nor the terminal default
// (docs/themes.md).
type Theme struct {
	Name       string
	Appearance string
	Vars       map[string]any
	Colors     map[string]any
	Export     map[string]any
	Raw        map[string]any
}

var allowedThemeKeys = map[string]bool{
	"$schema":    true,
	"name":       true,
	"appearance": true,
	"vars":       true,
	"colors":     true,
	"export":     true,
}

// ParseTheme validates a theme JSON document. The name must be unique in
// practice, cannot contain "/", and cannot be the reserved "system".
func ParseTheme(data []byte) (*Theme, error) {
	var root map[string]any
	if err := json.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("parse theme JSON: %w", err)
	}
	for key := range root {
		if !allowedThemeKeys[key] {
			return nil, fmt.Errorf("unknown theme field %q", key)
		}
	}
	name, _ := root["name"].(string)
	if strings.TrimSpace(name) == "" {
		return nil, fmt.Errorf("theme is missing the required \"name\" field")
	}
	if name == "system" {
		return nil, fmt.Errorf("theme name %q is reserved", name)
	}
	if strings.Contains(name, "/") {
		return nil, fmt.Errorf("theme name %q cannot contain \"/\"", name)
	}
	appearance, _ := root["appearance"].(string)
	switch appearance {
	case "", "dark", "light":
	default:
		return nil, fmt.Errorf("invalid theme appearance %q", appearance)
	}
	vars, err := themeObject(root["vars"], "vars")
	if err != nil {
		return nil, err
	}
	for key, value := range vars {
		if err := validateThemeValue(value, vars, map[string]bool{key: true}); err != nil {
			return nil, fmt.Errorf("var %q: %w", key, err)
		}
	}
	colors, err := themeObject(root["colors"], "colors")
	if err != nil {
		return nil, err
	}
	if len(colors) == 0 {
		return nil, fmt.Errorf("theme is missing the required \"colors\" map")
	}
	for role, value := range colors {
		if err := validateThemeValue(value, vars, map[string]bool{}); err != nil {
			return nil, fmt.Errorf("color %q: %w", role, err)
		}
	}
	export, err := themeObject(root["export"], "export")
	if err != nil {
		return nil, err
	}
	for role, value := range export {
		if err := validateThemeValue(value, vars, map[string]bool{}); err != nil {
			return nil, fmt.Errorf("export color %q: %w", role, err)
		}
	}
	return &Theme{
		Name:       name,
		Appearance: appearance,
		Vars:       vars,
		Colors:     colors,
		Export:     export,
		Raw:        root,
	}, nil
}

func themeObject(value any, field string) (map[string]any, error) {
	if value == nil {
		return map[string]any{}, nil
	}
	object, ok := value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("theme %q must be an object", field)
	}
	return object, nil
}

func validateThemeValue(value any, vars map[string]any, seen map[string]bool) error {
	switch typed := value.(type) {
	case float64:
		if typed != float64(int(typed)) || typed < 0 || typed > 255 {
			return fmt.Errorf("256-color index must be an integer between 0 and 255, got %v", typed)
		}
		return nil
	case string:
		if typed == "" {
			return nil // terminal default
		}
		if isThemeColorLiteral(typed) {
			return nil
		}
		if _, ok := vars[typed]; !ok {
			return fmt.Errorf("unknown color %q (not a color literal or a vars entry)", typed)
		}
		if seen[typed] {
			return fmt.Errorf("circular variable reference %q", typed)
		}
		seen[typed] = true
		return validateThemeValue(vars[typed], vars, seen)
	default:
		return fmt.Errorf("color must be a string or a 256-color index, got %T", value)
	}
}

// isThemeColorLiteral reports whether value uses one of the documented color
// forms: #rgb, #rrggbb, okhsl(...), or oklch(...).
func isThemeColorLiteral(value string) bool {
	if strings.HasPrefix(value, "#") {
		rest := strings.TrimPrefix(value, "#")
		if len(rest) != 3 && len(rest) != 6 {
			return false
		}
		for _, r := range rest {
			if !isHexDigit(r) {
				return false
			}
		}
		return true
	}
	for _, prefix := range []string{"okhsl(", "oklch("} {
		if strings.HasPrefix(value, prefix) && strings.HasSuffix(value, ")") {
			return true
		}
	}
	return false
}

func isHexDigit(r rune) bool {
	return (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')
}

// ThemeInfo is one theme file found on disk.
type ThemeInfo struct {
	Name  string
	Path  string
	Scope string
}

// ThemeDir is one directory of *.json theme files.
type ThemeDir struct {
	Dir   string
	Scope string
}

// DiscoverThemes validates every theme file in dirs and returns the usable
// ones sorted by name. Invalid files, reserved names, and duplicate names
// produce warnings; the first occurrence of a name wins.
func DiscoverThemes(dirs []ThemeDir) ([]ThemeInfo, []string) {
	var themes []ThemeInfo
	var warnings []string
	seen := map[string]string{}
	for _, entry := range dirs {
		if entry.Dir == "" {
			continue
		}
		files, err := os.ReadDir(entry.Dir)
		if err != nil {
			continue
		}
		for _, file := range files {
			if file.IsDir() || !strings.HasSuffix(file.Name(), ".json") {
				continue
			}
			path := filepath.Join(entry.Dir, file.Name())
			data, err := os.ReadFile(path)
			if err != nil {
				warnings = append(warnings, fmt.Sprintf("theme %s: %v", path, err))
				continue
			}
			theme, err := ParseTheme(data)
			if err != nil {
				warnings = append(warnings, fmt.Sprintf("theme %s: %v", path, err))
				continue
			}
			if previous, ok := seen[theme.Name]; ok {
				warnings = append(warnings, fmt.Sprintf("theme %q at %s ignored: the name is already used by %s", theme.Name, path, previous))
				continue
			}
			seen[theme.Name] = path
			themes = append(themes, ThemeInfo{Name: theme.Name, Path: path, Scope: entry.Scope})
		}
	}
	sort.SliceStable(themes, func(i, j int) bool { return themes[i].Name < themes[j].Name })
	return themes, warnings
}
