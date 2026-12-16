package tui

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"charm.land/lipgloss/v2"

	"github.com/geekjam/ezpi/internal/pi"
)

//go:embed themes/*.json
var themeFS embed.FS

// Theme is one resolved color palette. Colors maps theme roles ("accent",
// "mdCode", …) to lipgloss colors; a nil color means the terminal default.
type Theme struct {
	Name       string
	Appearance string

	colors  map[string]color.Color
	specs   map[string]string
	warning []string
}

// Color returns one role's color, falling back to the built-in dark theme and
// finally to the terminal default.
func (t *Theme) Color(role string) color.Color {
	loadBuiltins()
	if t != nil {
		if c, ok := t.colors[role]; ok {
			return c
		}
	}
	if builtinDark != nil {
		if c, ok := builtinDark.colors[role]; ok {
			return c
		}
	}
	return nil
}

// Spec returns the canonical color spec for a role (tests and diagnostics).
func (t *Theme) Spec(role string) string {
	if t == nil {
		return ""
	}
	return t.specs[role]
}

// Warnings returns the parse warnings of a theme loaded from disk.
func (t *Theme) Warnings() []string {
	if t == nil {
		return nil
	}
	return append([]string(nil), t.warning...)
}

// Fg styles text with a role's foreground color. When the role has no color
// (the terminal default) the style is a no-op.
func (t *Theme) Fg(role, text string) string {
	c := t.Color(role)
	if c == nil {
		return text
	}
	return lipgloss.NewStyle().Foreground(c).Render(text)
}

// Bg styles text with a role's background color.
func (t *Theme) Bg(role, text string) string {
	c := t.Color(role)
	if c == nil {
		return text
	}
	return lipgloss.NewStyle().Background(c).Render(text)
}

// Style returns a lipgloss style with the role's foreground.
func (t *Theme) Style(role string) lipgloss.Style {
	style := lipgloss.NewStyle()
	if c := t.Color(role); c != nil {
		style = style.Foreground(c)
	}
	return style
}

// themesDir is where custom themes live inside the agent directory.
func themePath(agentDir, name string) string {
	return filepath.Join(agentDir, "themes", name+".json")
}

// LoadTheme resolves a theme name the way pi does: "system" adapts to the
// terminal, "dark" and "light" are built-ins, "light/dark" is an automatic
// pair, and anything else is read from <agent-dir>/themes/<name>.json.
// A missing or broken theme falls back to the built-in dark theme; the
// warnings explain why (Standards.md §9.1).
func LoadTheme(name, agentDir string) (*Theme, []string) {
	return LoadThemeFrom(name, []string{filepath.Join(agentDir, "themes")})
}

// LoadThemeFrom resolves a custom theme by searching dirs in order. Built-in
// names and the system theme are handled without touching the disk. Files are
// validated with pi.ParseTheme first so an unknown field or bad color token
// falls back with a warning instead of loading partially.
func LoadThemeFrom(name string, dirs []string) (*Theme, []string) {
	switch {
	case name == "", name == "system":
		return SystemTheme(), nil
	case name == "dark":
		return builtinTheme("dark"), nil
	case name == "light":
		return builtinTheme("light"), nil
	}
	if strings.Contains(name, "/") {
		parts := strings.SplitN(name, "/", 2)
		if systemIsDark() {
			return LoadThemeFrom(strings.TrimSpace(parts[1]), dirs)
		}
		return LoadThemeFrom(strings.TrimSpace(parts[0]), dirs)
	}
	var missing []string
	for _, dir := range dirs {
		if strings.TrimSpace(dir) == "" {
			continue
		}
		path := filepath.Join(dir, name+".json")
		data, err := os.ReadFile(path)
		if err != nil {
			missing = append(missing, path)
			continue
		}
		if _, err := pi.ParseTheme(data); err != nil {
			return fallbackTheme(fmt.Sprintf("theme %q: %v", name, err))
		}
		theme, err := ParseTheme(data)
		if err != nil {
			return fallbackTheme(fmt.Sprintf("theme %q: %v", name, err))
		}
		if theme.Name != name {
			theme.warning = append(theme.warning, fmt.Sprintf("theme file %s declares name %q", path, theme.Name))
		}
		return theme, theme.Warnings()
	}
	return fallbackTheme(fmt.Sprintf("theme %q: not found in %s", name, strings.Join(missing, ", ")))
}

func fallbackTheme(reason string) (*Theme, []string) {
	theme := builtinTheme("dark").clone()
	theme.warning = []string{reason + "; falling back to the built-in dark theme"}
	return theme, theme.warning
}

func (t *Theme) clone() *Theme {
	copied := &Theme{
		Name:       t.Name,
		Appearance: t.Appearance,
		colors:     make(map[string]color.Color, len(t.colors)),
		specs:      make(map[string]string, len(t.specs)),
		warning:    append([]string(nil), t.warning...),
	}
	for role, c := range t.colors {
		copied.colors[role] = c
	}
	for role, spec := range t.specs {
		copied.specs[role] = spec
	}
	return copied
}

// BuiltinNames lists the selectable built-in themes.
func BuiltinNames() []string { return []string{"system", "dark", "light"} }

var (
	builtinOnce  sync.Once
	builtinDark  *Theme
	builtinLight *Theme
)

func loadBuiltins() {
	builtinOnce.Do(func() {
		builtinDark = mustParseBuiltin("dark")
		builtinLight = mustParseBuiltin("light")
	})
}

func builtinTheme(name string) *Theme {
	loadBuiltins()
	if name == "light" {
		return builtinLight.clone()
	}
	return builtinDark.clone()
}

func mustParseBuiltin(name string) *Theme {
	data, err := themeFS.ReadFile("themes/" + name + ".json")
	if err != nil {
		// The files are embedded at build time; a missing one is a build bug.
		panic("tui: embedded theme " + name + " is missing: " + err.Error())
	}
	theme, err := ParseTheme(data)
	if err != nil {
		panic("tui: embedded theme " + name + " is invalid: " + err.Error())
	}
	return theme
}

// SystemTheme picks the built-in theme that matches the terminal's background.
func SystemTheme() *Theme {
	if systemIsDark() {
		theme := builtinTheme("dark").clone()
		theme.Name = "system"
		return theme
	}
	theme := builtinTheme("light").clone()
	theme.Name = "system"
	theme.Appearance = "light"
	return theme
}

func systemIsDark() bool {
	if scheme := os.Getenv("COLORFGBG"); scheme != "" {
		parts := strings.Split(scheme, ";")
		last := strings.TrimSpace(parts[len(parts)-1])
		if index, err := parseDecimal(last); err == nil && index <= 15 {
			return index <= 6 || index == 8
		}
	}
	if os.Getenv("TERM") == "dumb" {
		return true
	}
	return lipgloss.HasDarkBackground(os.Stdin, os.Stdout)
}

func parseDecimal(s string) (int, error) {
	var value int
	if s == "" {
		return 0, errors.New("empty")
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, errors.New("not a number")
		}
		value = value*10 + int(r-'0')
	}
	return value, nil
}

// roleFallbacks mirror pi's optional theme tokens.
var roleFallbacks = map[string]string{
	"scrollbarTrack":  "muted",
	"scrollbarThumb":  "text",
	"searchMatchBg":   "selectedBg",
	"searchMatchText": "text",
	"thinkingMax":     "thinkingXhigh",
}

// ParseTheme parses a pi theme JSON document. Unknown top-level fields are
// ignored for now; task 006 turns this into strict validation.
func ParseTheme(data []byte) (*Theme, error) {
	var root map[string]any
	if err := json.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("parse theme JSON: %w", err)
	}
	name, _ := root["name"].(string)
	if name == "" {
		return nil, errors.New("theme is missing the required \"name\" field")
	}
	appearance, _ := root["appearance"].(string)
	switch appearance {
	case "", "dark", "light":
	default:
		return nil, fmt.Errorf("invalid theme appearance %q", appearance)
	}
	vars, err := themeVars(root["vars"])
	if err != nil {
		return nil, err
	}
	rawColors, ok := root["colors"].(map[string]any)
	if !ok {
		return nil, errors.New("theme is missing the required \"colors\" map")
	}
	theme := &Theme{
		Name:       name,
		Appearance: appearance,
		colors:     map[string]color.Color{},
		specs:      map[string]string{},
	}
	for role, value := range rawColors {
		resolved, err := resolveThemeValue(value, vars, map[string]bool{})
		if err != nil {
			return nil, fmt.Errorf("color %q: %w", role, err)
		}
		spec, err := parseThemeColor(resolved)
		if err != nil {
			return nil, fmt.Errorf("color %q: %w", role, err)
		}
		theme.specs[role] = spec
		if spec != "" {
			theme.colors[role] = lipgloss.Color(spec)
		}
	}
	for role, fallback := range roleFallbacks {
		if _, ok := theme.specs[role]; ok {
			continue
		}
		if spec, ok := theme.specs[fallback]; ok {
			theme.specs[role] = spec
			if spec != "" {
				theme.colors[role] = lipgloss.Color(spec)
			}
		}
	}
	if theme.Appearance == "" {
		theme.Appearance = guessAppearance(theme)
	}
	return theme, nil
}

func themeVars(value any) (map[string]any, error) {
	vars := map[string]any{}
	if value == nil {
		return vars, nil
	}
	root, ok := value.(map[string]any)
	if !ok {
		return nil, errors.New("theme \"vars\" must be an object")
	}
	for name, raw := range root {
		switch raw.(type) {
		case string, float64:
			vars[name] = raw
		default:
			return nil, fmt.Errorf("variable %q must be a string or number", name)
		}
	}
	return vars, nil
}

// resolveThemeValue follows variable references until a literal color remains.
func resolveThemeValue(value any, vars map[string]any, visited map[string]bool) (any, error) {
	text, ok := value.(string)
	if !ok {
		return value, nil
	}
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") ||
		strings.HasPrefix(strings.ToLower(trimmed), "okhsl(") ||
		strings.HasPrefix(strings.ToLower(trimmed), "oklch(") {
		return value, nil
	}
	if visited[trimmed] {
		return nil, fmt.Errorf("circular variable reference %q", trimmed)
	}
	next, ok := vars[trimmed]
	if !ok {
		return nil, fmt.Errorf("unknown color variable %q", trimmed)
	}
	visited[trimmed] = true
	return resolveThemeValue(next, vars, visited)
}

func guessAppearance(theme *Theme) string {
	var sum float64
	var count int
	for role, spec := range theme.specs {
		if spec == "" || strings.HasPrefix(role, "border") {
			continue
		}
		if c, ok := theme.colors[role]; ok {
			if rgbColor, ok := colorToRGB(c); ok {
				sum += 0.2126*float64(rgbColor.r) + 0.7152*float64(rgbColor.g) + 0.0722*float64(rgbColor.b)
				count++
			}
		}
	}
	if count == 0 {
		return "dark"
	}
	if sum/float64(count) < 128 {
		return "dark"
	}
	return "light"
}

func colorToRGB(c color.Color) (rgb, bool) {
	if c == nil {
		return rgb{}, false
	}
	r, g, b, _ := c.RGBA()
	switch {
	case r == 0 && g == 0 && b == 0:
		// Indexed colors lose their channel values; report unavailable.
		return rgb{}, false
	default:
		return rgb{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8)}, true
	}
}
