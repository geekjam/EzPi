package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Settings is the subset of pi's settings.json that ezpi understands
// (README.md §4.3). Unknown keys stay in raw and are written back untouched.
type Settings struct {
	path string
	raw  map[string]any

	DefaultProvider        string
	DefaultModel           string
	DefaultThinkingLevel   string
	ModelThinkingLevels    map[string]string
	EnabledModels          []string
	HideThinkingBlock      bool
	FullscreenCopyOnSelect bool
	Theme                  string
	TreeFilterMode         string
	Compaction             Compaction
	Retry                  Retry
	Images                 Images
	SessionDir             string
	ShellPath              string
	ShellCommandPrefix     string
	HTTPProxy              string
	HTTPIdleTimeoutMs      int
	QuietStartup           bool
	EditorPaddingX         int
	OutputPad              int
	AutocompleteMaxVisible int
	DefaultTools           []string
	Packages               []string
	Extensions             []string
}

// Compaction mirrors the pi compaction settings. Enabled defaults to true when
// settings.json does not say otherwise, matching pi (README.md §4.3). The token
// defaults assume the 385k fallback window: 17% reserved, 8.5% kept verbatim.
type Compaction struct {
	Enabled          bool
	ReserveTokens    int
	KeepRecentTokens int
	ModelOverrides   map[string]CompactionOverride
}

// CompactionOverride holds per-model compaction token settings.
type CompactionOverride struct {
	ReserveTokens    *int
	KeepRecentTokens *int
}

// Retry mirrors the pi retry settings.
type Retry struct {
	Enabled         bool
	MaxRetries      int
	BaseDelayMs     int
	MaxAgentDelayMs int
}

// Images mirrors pi's images.* settings (task 041): autoResize (default true)
// shrinks oversized images before they are sent inline, blockImages (default
// false) replaces every image with a "Image reading is disabled." notice at
// the request boundary. Images themselves stay in context.json.
type Images struct {
	AutoResize  bool
	BlockImages bool
}

// Defaults used when settings.json omits a key. The compaction values are
// sized for the 385k fallback window (README.md §4.2).
const (
	defaultThinkingLevel     = "high"
	defaultTheme             = "system"
	defaultTreeFilterMode    = "default"
	defaultReserveTokens     = 65536
	defaultKeepRecentTokens  = 32768
	defaultHTTPIdleTimeoutMs = 300000
	defaultOutputPad         = 1
	defaultAutocompleteMax   = 5
)

// LoadSettings reads a settings.json file. A missing file yields defaults with
// an empty raw map, which makes the first Save() create the file.
func LoadSettings(path string) (*Settings, error) {
	s := &Settings{path: path, raw: map[string]any{}}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			s.decode()
			return s, nil
		}
		return nil, err
	}
	var root map[string]any
	if err := UnmarshalJSONC(data, &root); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	s.raw = root
	s.decode()
	return s, nil
}

// Path returns the settings.json path this value was loaded from.
func (s *Settings) Path() string { return s.path }

// Raw returns the underlying decoded JSON object. Callers may read it; Save
// writes it back unchanged except for keys changed through Set.
func (s *Settings) Raw() map[string]any { return s.raw }

// Set updates one settings key, using dots for nested objects, and refreshes
// the decoded view. Only the touched key changes on the next Save.
func (s *Settings) Set(key string, value any) {
	setNested(s.raw, key, value)
	s.decode()
}

// Save backs up the existing file and writes the raw object atomically with
// two-space indentation and a trailing newline (Standards.md §3.3).
func (s *Settings) Save() error {
	if s.path == "" {
		return errors.New("settings: no path")
	}
	if _, err := backupFile(s.path, 0o644); err != nil {
		return err
	}
	data, err := marshalIndent(s.raw)
	if err != nil {
		return fmt.Errorf("settings: %w", err)
	}
	if err := writeFileAtomic(s.path, data, 0o644); err != nil {
		return fmt.Errorf("settings: %w", err)
	}
	return nil
}

// decode refreshes the typed view from raw. Values of the wrong type fall back
// to defaults; pi is similarly forgiving about malformed settings entries.
func (s *Settings) decode() {
	s.DefaultProvider = asString(s.raw["defaultProvider"])
	s.DefaultModel = asString(s.raw["defaultModel"])
	s.DefaultThinkingLevel = defaultThinkingLevel
	if v := asString(s.raw["defaultThinkingLevel"]); v != "" {
		s.DefaultThinkingLevel = v
	}
	s.ModelThinkingLevels = asStringMap(s.raw["modelThinkingLevels"])
	s.EnabledModels = asStringSlice(s.raw["enabledModels"])
	s.HideThinkingBlock = asBool(s.raw["hideThinkingBlock"])
	s.FullscreenCopyOnSelect = true
	if v := asBoolPtr(s.raw["fullscreenCopyOnSelect"]); v != nil {
		s.FullscreenCopyOnSelect = *v
	}
	s.Theme = defaultTheme
	if v := asString(s.raw["theme"]); v != "" {
		s.Theme = v
	}
	s.TreeFilterMode = defaultTreeFilterMode
	switch v := asString(s.raw["treeFilterMode"]); v {
	case "default", "no-tools", "user-only", "labeled-only", "all":
		s.TreeFilterMode = v
	}

	s.Compaction = Compaction{
		Enabled:          true,
		ReserveTokens:    defaultReserveTokens,
		KeepRecentTokens: defaultKeepRecentTokens,
	}
	if m := asMap(s.raw["compaction"]); m != nil {
		if v, ok := m["enabled"].(bool); ok {
			s.Compaction.Enabled = v
		}
		if v := asInt(m["reserveTokens"]); v > 0 {
			s.Compaction.ReserveTokens = v
		}
		if v := asInt(m["keepRecentTokens"]); v > 0 {
			s.Compaction.KeepRecentTokens = v
		}
		if overrides := asMap(m["modelOverrides"]); overrides != nil {
			s.Compaction.ModelOverrides = map[string]CompactionOverride{}
			for name, value := range overrides {
				om := asMap(value)
				if om == nil {
					continue
				}
				override := CompactionOverride{}
				if v := asInt(om["reserveTokens"]); v > 0 {
					override.ReserveTokens = &v
				}
				if v := asInt(om["keepRecentTokens"]); v > 0 {
					override.KeepRecentTokens = &v
				}
				s.Compaction.ModelOverrides[name] = override
			}
		}
	}

	s.Retry = Retry{
		Enabled:         true,
		MaxRetries:      3,
		BaseDelayMs:     2000,
		MaxAgentDelayMs: 60000,
	}
	if m := asMap(s.raw["retry"]); m != nil {
		if v, ok := m["enabled"].(bool); ok {
			s.Retry.Enabled = v
		}
		if v := asInt(m["maxRetries"]); v >= 0 {
			s.Retry.MaxRetries = v
		}
		if v := asInt(m["baseDelayMs"]); v > 0 {
			s.Retry.BaseDelayMs = v
		}
		if v := asInt(m["maxAgentDelayMs"]); v > 0 {
			s.Retry.MaxAgentDelayMs = v
		}
	}

	s.Images = Images{AutoResize: true}
	if m := asMap(s.raw["images"]); m != nil {
		if v, ok := m["autoResize"].(bool); ok {
			s.Images.AutoResize = v
		}
		if v, ok := m["blockImages"].(bool); ok {
			s.Images.BlockImages = v
		}
	}

	s.SessionDir = asString(s.raw["sessionDir"])
	s.ShellPath = asString(s.raw["shellPath"])
	s.ShellCommandPrefix = asString(s.raw["shellCommandPrefix"])
	s.HTTPProxy = asString(s.raw["httpProxy"])
	s.HTTPIdleTimeoutMs = defaultHTTPIdleTimeoutMs
	if v := asInt(s.raw["httpIdleTimeoutMs"]); v > 0 {
		s.HTTPIdleTimeoutMs = v
	}
	s.QuietStartup = asBool(s.raw["quietStartup"])
	s.EditorPaddingX = asInt(s.raw["editorPaddingX"])
	s.OutputPad = defaultOutputPad
	if _, ok := s.raw["outputPad"]; ok {
		s.OutputPad = asInt(s.raw["outputPad"])
	}
	s.AutocompleteMaxVisible = defaultAutocompleteMax
	if v := asInt(s.raw["autocompleteMaxVisible"]); v > 0 {
		s.AutocompleteMaxVisible = v
	}
	s.DefaultTools = asStringSlice(s.raw["defaultTools"])
	s.Packages = asStringSlice(s.raw["packages"])
	s.Extensions = asStringSlice(s.raw["extensions"])
}

// setNested sets a possibly dotted key inside raw, creating objects as needed.
func setNested(raw map[string]any, key string, value any) {
	parts := strings.Split(key, ".")
	cur := raw
	for _, part := range parts[:len(parts)-1] {
		next, ok := cur[part].(map[string]any)
		if !ok {
			next = map[string]any{}
			cur[part] = next
		}
		cur = next
	}
	cur[parts[len(parts)-1]] = value
}

// --- small JSON value helpers ------------------------------------------------

func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func asString(v any) string {
	s, _ := v.(string)
	return s
}

func asBool(v any) bool {
	b, _ := v.(bool)
	return b
}

func asInt(v any) int {
	switch n := v.(type) {
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return int(i)
		}
		if f, err := n.Float64(); err == nil {
			return int(f)
		}
	case float64:
		return int(n)
	case int:
		return n
	}
	return 0
}

func asFloat(v any) float64 {
	switch n := v.(type) {
	case json.Number:
		f, _ := n.Float64()
		return f
	case float64:
		return n
	case int:
		return float64(n)
	}
	return 0
}

func asStringSlice(v any) []string {
	items, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func asStringMap(v any) map[string]string {
	m, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	out := make(map[string]string, len(m))
	for key, value := range m {
		if s, ok := value.(string); ok {
			out[key] = s
		}
	}
	return out
}

func asBoolPtr(v any) *bool {
	b, ok := v.(bool)
	if !ok {
		return nil
	}
	return &b
}

func asStringPtr(v any) *string {
	s, ok := v.(string)
	if !ok {
		return nil
	}
	return &s
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// --- file writing -------------------------------------------------------------

// marshalIndent renders a JSON object in pi's write-back format: two-space
// indentation plus a trailing newline.
func marshalIndent(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// backupFile copies path to path.bak-YYYYMMDD-HHMMSS using the provided
// permission for the copy. A missing source is not an error.
func backupFile(path string, perm os.FileMode) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", nil
		}
		return "", err
	}
	if perm == 0 {
		perm = info.Mode().Perm()
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	target := path + ".bak-" + time.Now().Format("20060102-150405")
	if err := os.WriteFile(target, data, perm); err != nil {
		return "", fmt.Errorf("backup %s: %w", path, err)
	}
	return target, nil
}

// writeFileAtomic writes data through a temporary file in the same directory
// followed by a rename, so readers never observe a partially written file.
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() {
		_ = os.Remove(tmpName)
	}()
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}
