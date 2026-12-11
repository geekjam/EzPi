package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOKHSLMatchesPi(t *testing.T) {
	// Expected values come from pi 1.5.2's own color pipeline
	// (@earendil-works/pi-tui parseColor), so theme files render identically.
	tests := []struct{ spec, want string }{
		{"okhsl(234 3% 89%)", "#dee0e1"},
		{"okhsl(229 6% 67%)", "#9da5a9"},
		{"okhsl(295 50% 67%)", "#a798d7"},
		{"okhsl(20 72% 67%)", "#ea7f81"},
		{"okhsl(83 88% 67%)", "#cd9a22"},
		{"okhsl(231 57% 65%)", "#5fa8cc"},
		{"okhsl(262 14% 16%)", "#21252c"},
	}
	for _, test := range tests {
		got, ok := parseOKHSL(test.spec)
		if !ok {
			t.Errorf("parseOKHSL(%q) failed", test.spec)
			continue
		}
		if got != test.want {
			t.Errorf("parseOKHSL(%q) = %s; want %s", test.spec, got, test.want)
		}
	}
}

func TestOKLCHMatchesPi(t *testing.T) {
	tests := []struct{ spec, want string }{
		{"oklch(62% 0.1 200)", "#1c989e"},
		{"oklch(1 0 0)", "#ffffff"},
		{"oklch(0 0 0)", "#000000"},
		{"oklch(50% 0 0)", "#636363"},
	}
	for _, test := range tests {
		got, ok := parseOKLCH(test.spec)
		if !ok {
			t.Errorf("parseOKLCH(%q) failed", test.spec)
			continue
		}
		if got != test.want {
			t.Errorf("parseOKLCH(%q) = %s; want %s", test.spec, got, test.want)
		}
	}
}

func TestParseThemeColor(t *testing.T) {
	tests := []struct {
		value any
		want  string
		ok    bool
	}{
		{"#0af", "#00aaff", true},
		{"#00AAFF", "#00aaff", true},
		{"#abc", "#aabbcc", true},
		{"", "", true},
		{float64(39), "39", true},
		{float64(255), "255", true},
		{float64(256), "", false},
		{float64(1.5), "", false},
		{"#abcd", "", false},
		{"not-a-color", "", false},
		{"okhsl(234 3% 89%)", "#dee0e1", true},
		{"okhsl(234 3 89)", "", false}, // saturation out of range without %
	}
	for _, test := range tests {
		got, err := parseThemeColor(test.value)
		if (err == nil) != test.ok {
			t.Errorf("parseThemeColor(%v) error = %v; want ok=%v", test.value, err, test.ok)
			continue
		}
		if test.ok && got != test.want {
			t.Errorf("parseThemeColor(%v) = %q; want %q", test.value, got, test.want)
		}
	}
}

func TestParseBuiltinThemes(t *testing.T) {
	dark, err := ParseTheme(mustReadTheme(t, "dark"))
	if err != nil {
		t.Fatal(err)
	}
	if dark.Spec("accent") != "#a798d7" {
		t.Errorf("dark accent = %s; want #a798d7", dark.Spec("accent"))
	}
	if dark.Spec("text") != "#dee0e1" {
		t.Errorf("dark text = %s; want #dee0e1", dark.Spec("text"))
	}
	if dark.Spec("thinkingMax") != "#fe5462" {
		t.Errorf("dark thinkingMax = %s; want #fe5462", dark.Spec("thinkingMax"))
	}
	light, err := ParseTheme(mustReadTheme(t, "light"))
	if err != nil {
		t.Fatal(err)
	}
	if light.Spec("accent") != "#7459b4" {
		t.Errorf("light accent = %s; want #7459b4", light.Spec("accent"))
	}
	if light.Appearance != "light" {
		t.Errorf("light appearance = %s", light.Appearance)
	}
}

func mustReadTheme(t *testing.T, name string) []byte {
	t.Helper()
	data, err := themeFS.ReadFile("themes/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestThemeVariableChain(t *testing.T) {
	theme, err := ParseTheme([]byte(`{
		"name": "chain",
		"vars": {"primary": "secondary", "secondary": "#123456"},
		"colors": {"accent": "primary"}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if theme.Spec("accent") != "#123456" {
		t.Errorf("accent = %s; want #123456", theme.Spec("accent"))
	}
}

func TestThemeVariableErrors(t *testing.T) {
	if _, err := ParseTheme([]byte(`{
		"name": "cycle",
		"vars": {"a": "b", "b": "a"},
		"colors": {"accent": "a"}
	}`)); err == nil || !strings.Contains(err.Error(), "circular") {
		t.Errorf("cycle: got %v", err)
	}
	if _, err := ParseTheme([]byte(`{
		"name": "missing",
		"colors": {"accent": "nope"}
	}`)); err == nil || !strings.Contains(err.Error(), "unknown color variable") {
		t.Errorf("missing var: got %v", err)
	}
}

func TestThemeRequiresNameAndColors(t *testing.T) {
	if _, err := ParseTheme([]byte(`{"colors": {"accent": "#000"}}`)); err == nil {
		t.Error("missing name must fail")
	}
	if _, err := ParseTheme([]byte(`{"name": "x"}`)); err == nil {
		t.Error("missing colors must fail")
	}
	if _, err := ParseTheme([]byte(`{"name": "x", "colors": {}}`)); err != nil {
		t.Errorf("empty colors map is allowed: %v", err)
	}
}

func TestOptionalRoleFallbacks(t *testing.T) {
	theme, err := ParseTheme([]byte(`{
		"name": "partial",
		"colors": {"muted": "#111111", "text": "#222222", "selectedBg": "#333333", "thinkingXhigh": "#444444"}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if theme.Spec("scrollbarTrack") != "#111111" {
		t.Errorf("scrollbarTrack = %s; want muted", theme.Spec("scrollbarTrack"))
	}
	if theme.Spec("scrollbarThumb") != "#222222" {
		t.Errorf("scrollbarThumb = %s; want text", theme.Spec("scrollbarThumb"))
	}
	if theme.Spec("searchMatchBg") != "#333333" {
		t.Errorf("searchMatchBg = %s; want selectedBg", theme.Spec("searchMatchBg"))
	}
	if theme.Spec("thinkingMax") != "#444444" {
		t.Errorf("thinkingMax = %s; want thinkingXhigh", theme.Spec("thinkingMax"))
	}
}

func TestMissingRoleFallsBackToBuiltin(t *testing.T) {
	theme, err := ParseTheme([]byte(`{"name": "sparse", "colors": {"accent": "#010203"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if theme.Color("accent") == nil {
		t.Fatal("accent color missing")
	}
	if theme.Color("toolOutput") == nil {
		t.Error("missing role must fall back to the built-in palette")
	}
}

func TestLoadThemeFallback(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "themes"), 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "themes", "broken.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	theme, warnings := LoadTheme("broken", dir)
	if theme == nil || theme.Name != "dark" {
		t.Fatalf("broken theme must fall back to dark, got %+v", theme)
	}
	if len(warnings) == 0 || !strings.Contains(strings.Join(warnings, " "), "falling back") {
		t.Errorf("expected a fallback warning, got %v", warnings)
	}
	if theme.Color("accent") == nil {
		t.Error("fallback theme must be usable")
	}
}

func TestLoadThemeCustom(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "themes"), 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "themes", "mine.json")
	if err := os.WriteFile(path, []byte(`{"name": "mine", "colors": {"accent": "#abcdef"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	theme, warnings := LoadTheme("mine", dir)
	if len(warnings) != 0 {
		t.Errorf("unexpected warnings: %v", warnings)
	}
	if theme.Spec("accent") != "#abcdef" {
		t.Errorf("accent = %s", theme.Spec("accent"))
	}
}

func TestLoadThemeSystem(t *testing.T) {
	t.Setenv("COLORFGBG", "15;0")
	if theme, _ := LoadTheme("system", t.TempDir()); theme.Name != "system" || theme.Appearance != "dark" {
		t.Errorf("dark terminal: got name=%s appearance=%s", theme.Name, theme.Appearance)
	}
	t.Setenv("COLORFGBG", "0;15")
	if theme, _ := LoadTheme("system", t.TempDir()); theme.Appearance != "light" {
		t.Errorf("light terminal: got appearance=%s", theme.Appearance)
	}
}

func TestAutoThemePair(t *testing.T) {
	t.Setenv("COLORFGBG", "15;0")
	theme, _ := LoadTheme("light/dark", t.TempDir())
	if theme.Appearance != "dark" {
		t.Errorf("auto pair on a dark terminal picked %s", theme.Appearance)
	}
}

func TestLoadThemeFromProjectDirAndValidation(t *testing.T) {
	agentDir := t.TempDir()
	projectDir := t.TempDir()
	valid := `{"name":"mine","colors":{"accent":"#fff"}}`
	if err := os.WriteFile(filepath.Join(projectDir, "mine.json"), []byte(valid), 0o644); err != nil {
		t.Fatal(err)
	}
	theme, warnings := LoadThemeFrom("mine", []string{filepath.Join(agentDir, "themes"), projectDir})
	if len(warnings) != 0 || theme.Name != "mine" || theme.Spec("accent") == "" {
		t.Fatalf("theme=%+v warnings=%v", theme, warnings)
	}

	broken := `{"name":"mine","colors":{"accent":"#fff"},"unknown":true}`
	if err := os.WriteFile(filepath.Join(projectDir, "mine.json"), []byte(broken), 0o644); err != nil {
		t.Fatal(err)
	}
	theme, warnings = LoadThemeFrom("mine", []string{projectDir})
	if len(warnings) == 0 || theme.Name != "dark" {
		t.Fatalf("invalid theme must fall back: theme=%s warnings=%v", theme.Name, warnings)
	}
}

func TestBuiltinThemesDistinguishBlockChrome(t *testing.T) {
	// The transcript tells blocks apart with fg colors and glyphs only, so the
	// tool header has to stand out from body text and chrome has to stay darker
	// than tool output (Standards.md §9.1).
	for _, name := range []string{"dark", "light"} {
		theme := builtinTheme(name)
		if got, want := theme.Spec("toolTitle"), theme.Spec("border"); got != want {
			t.Errorf("%s: toolTitle = %q; want the border color %q", name, got, want)
		}
		if theme.Spec("toolTitle") == theme.Spec("text") {
			t.Errorf("%s: toolTitle must not equal text", name)
		}
		if theme.Spec("dim") == theme.Spec("muted") {
			t.Errorf("%s: dim must differ from muted", name)
		}
	}
}
