package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func settingsTestdata(t *testing.T, name string) string {
	t.Helper()
	return filepath.Join("..", "..", "testdata", "settings", name)
}

func TestLoadSettingsDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	s, err := LoadSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	if s.DefaultThinkingLevel != "high" {
		t.Errorf("thinking = %q, want high", s.DefaultThinkingLevel)
	}
	if s.Theme != "system" {
		t.Errorf("theme = %q, want system", s.Theme)
	}
	if !s.Compaction.Enabled {
		t.Error("compaction should default to enabled (same as pi)")
	}
	if s.Compaction.ReserveTokens != 65536 || s.Compaction.KeepRecentTokens != 32768 {
		t.Errorf("compaction tokens = %+v", s.Compaction)
	}
	if !s.Retry.Enabled || s.Retry.MaxRetries != 3 || s.Retry.BaseDelayMs != 2000 {
		t.Errorf("retry = %+v", s.Retry)
	}
	if s.HTTPIdleTimeoutMs != 300000 {
		t.Errorf("httpIdleTimeoutMs = %d", s.HTTPIdleTimeoutMs)
	}
	if !s.FullscreenCopyOnSelect {
		t.Error("fullscreenCopyOnSelect should default to true")
	}
	if len(s.raw) != 0 {
		t.Errorf("raw = %#v, want empty", s.raw)
	}
}

func TestLoadSettingsJSONC(t *testing.T) {
	data, err := os.ReadFile(settingsTestdata(t, "settings.jsonc"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}

	s, err := LoadSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	if s.DefaultProvider != "anthropic-proxy" || s.DefaultModel != "claude-sonnet-5" {
		t.Errorf("model = %s/%s", s.DefaultProvider, s.DefaultModel)
	}
	if s.DefaultThinkingLevel != "high" || s.Theme != "dark" {
		t.Errorf("thinking/theme = %s/%s", s.DefaultThinkingLevel, s.Theme)
	}
	if !s.Compaction.Enabled || s.Compaction.ReserveTokens != 65536 || s.Compaction.KeepRecentTokens != 32768 {
		t.Errorf("compaction = %+v", s.Compaction)
	}
	override, ok := s.Compaction.ModelOverrides["anthropic-proxy/claude-sonnet-5"]
	if !ok || override.ReserveTokens == nil || *override.ReserveTokens != 8192 {
		t.Errorf("compaction override = %+v", s.Compaction.ModelOverrides)
	}
	if !s.Retry.Enabled || s.Retry.MaxRetries != 5 || s.Retry.BaseDelayMs != 500 {
		t.Errorf("retry = %+v", s.Retry)
	}
	if s.SessionDir != "~/.ezpi/sessions-custom" || s.ShellPath != "/bin/bash" {
		t.Errorf("paths = %q %q", s.SessionDir, s.ShellPath)
	}
	if s.OutputPad != 0 || s.EditorPaddingX != 1 || s.AutocompleteMaxVisible != 8 {
		t.Errorf("padding = %d %d %d", s.OutputPad, s.EditorPaddingX, s.AutocompleteMaxVisible)
	}
	if got := strings.Join(s.DefaultTools, ","); got != "+codemode" {
		t.Errorf("defaultTools = %q", got)
	}
	if len(s.Packages) != 1 || s.Packages[0] != "npm:@juicesharp/rpiv-ask-user-question" {
		t.Errorf("packages = %v", s.Packages)
	}
	for _, key := range []string{"$schema", "lastChangelogVersion", "futureKey"} {
		if _, ok := s.raw[key]; !ok {
			t.Errorf("raw lost unknown key %q", key)
		}
	}
}

func TestSaveSettingsPreservesUnknownKeys(t *testing.T) {
	data, err := os.ReadFile(settingsTestdata(t, "settings.jsonc"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}

	before, err := LoadSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	original := cloneMap(before.raw)

	changed, err := LoadSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	changed.Set("defaultModel", "claude-opus-5")
	if err := changed.Save(); err != nil {
		t.Fatal(err)
	}

	// The backup must hold the original JSONC bytes.
	backups, err := filepath.Glob(path + ".bak-*")
	if err != nil {
		t.Fatal(err)
	}
	if len(backups) != 1 {
		t.Fatalf("backups = %v", backups)
	}
	backupData, err := os.ReadFile(backups[0])
	if err != nil {
		t.Fatal(err)
	}
	if string(backupData) != string(data) {
		t.Error("backup content differs from the original file")
	}

	// The written file is plain JSON with a trailing newline.
	written, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(string(written), "}\n") {
		t.Errorf("written file does not end with a newline: %q", string(written[len(written)-4:]))
	}

	after, err := LoadSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	if after.DefaultModel != "claude-opus-5" {
		t.Errorf("defaultModel = %q", after.DefaultModel)
	}

	// Only the target key differs.
	want := cloneMap(original)
	want["defaultModel"] = "claude-opus-5"
	if !reflect.DeepEqual(after.raw, want) {
		t.Errorf("write-back changed more than the target key:\n got %#v\nwant %#v", after.raw, want)
	}
}

func TestSaveSettingsNestedKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	s, err := LoadSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	s.Set("defaultProvider", "openai")
	s.Set("compaction.enabled", true)
	s.Set("compaction.reserveTokens", 4096)
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}

	reloaded, err := LoadSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.DefaultProvider != "openai" {
		t.Errorf("defaultProvider = %q", reloaded.DefaultProvider)
	}
	if !reloaded.Compaction.Enabled || reloaded.Compaction.ReserveTokens != 4096 {
		t.Errorf("compaction = %+v", reloaded.Compaction)
	}
	if _, ok := reloaded.raw["theme"]; ok {
		t.Error("Save invented a theme key that was never set")
	}
}

func TestFullscreenCopyOnSelect(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	data := `{"fullscreenCopyOnSelect": false, "futureKey": true}`
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := LoadSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	if s.FullscreenCopyOnSelect {
		t.Error("explicit false must win over the default")
	}

	s.Set("theme", "dark")
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	reloaded, err := LoadSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.FullscreenCopyOnSelect {
		t.Error("fullscreenCopyOnSelect lost on save")
	}
	if _, ok := reloaded.raw["futureKey"]; !ok {
		t.Error("unknown key was dropped on save")
	}
}

func TestLoadSettingsInvalid(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"a": }`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSettings(path); err == nil {
		t.Fatal("expected an error")
	}
}

func cloneMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		switch n := v.(type) {
		case map[string]any:
			out[k] = cloneMap(n)
		case []any:
			items := make([]any, len(n))
			copy(items, n)
			out[k] = items
		default:
			out[k] = v
		}
	}
	return out
}

func TestTreeFilterMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	s, err := LoadSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	if s.TreeFilterMode != "default" {
		t.Errorf("default treeFilterMode = %q", s.TreeFilterMode)
	}
	for _, value := range []string{"default", "no-tools", "user-only", "labeled-only", "all"} {
		if err := os.WriteFile(path, []byte(`{"treeFilterMode": "`+value+`"}`), 0o644); err != nil {
			t.Fatal(err)
		}
		loaded, err := LoadSettings(path)
		if err != nil {
			t.Fatal(err)
		}
		if loaded.TreeFilterMode != value {
			t.Errorf("treeFilterMode %q = %q", value, loaded.TreeFilterMode)
		}
	}
	if err := os.WriteFile(path, []byte(`{"treeFilterMode": "banana"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.TreeFilterMode != "default" {
		t.Errorf("invalid treeFilterMode fell back to %q", loaded.TreeFilterMode)
	}
}

func TestLoadSettingsImages(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	s, err := LoadSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	if !s.Images.AutoResize || s.Images.BlockImages {
		t.Errorf("default images = %+v, want autoResize true, blockImages false", s.Images)
	}

	if err := os.WriteFile(path, []byte(`{"images": {"autoResize": false, "blockImages": true}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err = LoadSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	if s.Images.AutoResize || !s.Images.BlockImages {
		t.Errorf("explicit images = %+v, want both false/true", s.Images)
	}

	// A partial object keeps the other default.
	if err := os.WriteFile(path, []byte(`{"images": {"blockImages": true}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err = LoadSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	if !s.Images.AutoResize || !s.Images.BlockImages {
		t.Errorf("partial images = %+v", s.Images)
	}

	// Set through the dotted key path.
	s.Set("images.autoResize", false)
	if s.Images.AutoResize {
		t.Errorf("Set did not refresh images: %+v", s.Images)
	}
}
