package pi

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseThemeValid(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "themes", "custom.json"))
	if err != nil {
		t.Fatal(err)
	}
	theme, err := ParseTheme(data)
	if err != nil {
		t.Fatal(err)
	}
	if theme.Name != "custom" || theme.Appearance != "dark" {
		t.Errorf("theme = %+v", theme)
	}
	if theme.Colors["accent"] != "soft" || theme.Export["pageBg"] != "bg" {
		t.Errorf("colors = %v export = %v", theme.Colors, theme.Export)
	}
}

func TestParseThemeBuiltins(t *testing.T) {
	for _, name := range []string{"dark", "light"} {
		data, err := os.ReadFile(filepath.Join("..", "..", "internal", "tui", "themes", name+".json"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ParseTheme(data); err != nil {
			t.Errorf("built-in %s theme rejected: %v", name, err)
		}
	}
}

func TestParseThemeInvalid(t *testing.T) {
	tests := map[string]string{
		"unknown-field.json":  "unknown theme field",
		"reserved-name.json":  "reserved",
		"slash-name.json":     "cannot contain",
		"missing-colors.json": "colors",
		"bad-appearance.json": "appearance",
		"bad-index.json":      "256-color",
		"unknown-color.json":  "unknown color",
		"circular.json":       "circular",
	}
	for file, want := range tests {
		data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "themes", file))
		if err != nil {
			t.Fatal(err)
		}
		_, err = ParseTheme(data)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v; want %q", file, err, want)
		}
	}
}

func TestDiscoverThemes(t *testing.T) {
	user := filepath.Join("..", "..", "testdata", "themes")
	dirs := []ThemeDir{{Dir: user, Scope: "user"}}
	themes, warnings := DiscoverThemes(dirs)
	if len(themes) != 1 || themes[0].Name != "custom" || themes[0].Scope != "user" {
		t.Fatalf("themes = %+v", themes)
	}
	if len(warnings) != 8 {
		t.Fatalf("warnings = %d: %v", len(warnings), warnings)
	}
	for _, want := range []string{"unknown theme field", "reserved", "circular", "256-color"} {
		if !strings.Contains(strings.Join(warnings, "\n"), want) {
			t.Errorf("missing warning %q: %v", want, warnings)
		}
	}

	// The first directory wins a duplicate name.
	first := t.TempDir()
	second := t.TempDir()
	body := `{"name":"mine","colors":{"accent":"#fff"}}`
	for _, dir := range []string{first, second} {
		if err := os.WriteFile(filepath.Join(dir, "mine.json"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	themes, warnings = DiscoverThemes([]ThemeDir{{Dir: first}, {Dir: second}})
	if len(themes) != 1 || themes[0].Path != filepath.Join(first, "mine.json") {
		t.Fatalf("themes = %+v", themes)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "already used") {
		t.Fatalf("warnings = %v", warnings)
	}
}
