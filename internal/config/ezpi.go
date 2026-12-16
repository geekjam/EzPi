package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sort"
	"strings"
)

// Defaults for ezpi.json (README.md §4.4).
const (
	DefaultBashTimeoutS       = 120
	DefaultToolOutputMaxChars = 65536
	DefaultExtensionsTimeoutS = 5
)

// EzpiConfig is ezpi's own optional configuration file <agent-dir>/ezpi.json.
// pi ignores this file. Unknown keys are preserved on write-back.
type EzpiConfig struct {
	path string
	raw  map[string]any

	BashTimeoutS           int
	ToolOutputMaxChars     int
	MaxCostUSD             *float64
	MaxTurns               *int
	PricingPerToken        *Pricing
	ShellEnvironmentPolicy *ShellEnvPolicy
	Hooks                  *Hooks
	Extensions             Extensions
	// WindowsUTF8 switches the console code page to UTF-8 and sets PYTHONUTF8
	// and PYTHONIOENCODING for child processes on Windows at startup. It
	// defaults to true and has no effect on other platforms (README.md §4.4).
	WindowsUTF8 bool
}

// Extensions configures the JavaScript extension host (README.md §4.4).
type Extensions struct {
	Enabled  bool
	Disabled []string
	TimeoutS int
	// Config holds per-extension settings, keyed by extension id. Values are
	// passed to the extension as pi.config.
	Config map[string]map[string]any
}

// Pricing overrides the built-in price table, in USD per token.
type Pricing struct {
	Input      float64
	Output     float64
	CacheRead  float64
	CacheWrite float64
}

// ShellEnvPolicy controls which environment variables reach bash commands.
type ShellEnvPolicy struct {
	Inherit               string
	Exclude               []string
	IncludeOnly           []string
	Set                   map[string]string
	IgnoreDefaultExcludes bool
}

// Hooks are commands ezpi runs around bash calls and turns.
type Hooks struct {
	PreBash        []string
	PostBash       []string
	PostTurn       []string
	OnSessionStart []string
}

// LoadEzpi reads ezpi.json. A missing file yields defaults.
func LoadEzpi(path string) (*EzpiConfig, error) {
	c := &EzpiConfig{path: path, raw: map[string]any{}}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			c.decode()
			return c, nil
		}
		return nil, err
	}
	var root map[string]any
	if err := UnmarshalJSONC(data, &root); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	c.raw = root
	c.decode()
	return c, nil
}

// Path returns the ezpi.json path this value was loaded from.
func (c *EzpiConfig) Path() string { return c.path }

// Raw returns the underlying decoded JSON object.
func (c *EzpiConfig) Raw() map[string]any { return c.raw }

// Set updates one key, using dots for nested objects.
func (c *EzpiConfig) Set(key string, value any) {
	setNested(c.raw, key, value)
	c.decode()
}

// Save backs up and atomically writes ezpi.json.
func (c *EzpiConfig) Save() error {
	if c.path == "" {
		return errors.New("ezpi.json: no path")
	}
	if _, err := backupFile(c.path, 0o644); err != nil {
		return err
	}
	data, err := marshalIndent(c.raw)
	if err != nil {
		return fmt.Errorf("ezpi.json: %w", err)
	}
	if err := writeFileAtomic(c.path, data, 0o644); err != nil {
		return fmt.Errorf("ezpi.json: %w", err)
	}
	return nil
}

func (c *EzpiConfig) decode() {
	c.BashTimeoutS = DefaultBashTimeoutS
	if v := asInt(c.raw["bash_timeout_s"]); v > 0 {
		c.BashTimeoutS = v
	}
	c.ToolOutputMaxChars = DefaultToolOutputMaxChars
	if v := asInt(c.raw["tool_output_max_chars"]); v > 0 {
		c.ToolOutputMaxChars = v
	}

	c.MaxCostUSD = nil
	if v, ok := c.raw["max_cost_usd"]; ok && v != nil {
		f := asFloat(v)
		c.MaxCostUSD = &f
	}
	c.MaxTurns = nil
	if v := asInt(c.raw["max_turns"]); v > 0 {
		c.MaxTurns = &v
	}

	c.PricingPerToken = nil
	if m := asMap(c.raw["pricing_per_token"]); m != nil {
		c.PricingPerToken = &Pricing{
			Input:      asFloat(m["input"]),
			Output:     asFloat(m["output"]),
			CacheRead:  asFloat(m["cache_read"]),
			CacheWrite: asFloat(m["cache_write"]),
		}
	}

	c.ShellEnvironmentPolicy = nil
	if m := asMap(c.raw["shell_environment_policy"]); m != nil {
		policy := &ShellEnvPolicy{
			Inherit:               "all",
			Exclude:               asStringSlice(m["exclude"]),
			IncludeOnly:           asStringSlice(m["include_only"]),
			Set:                   asStringMap(m["set"]),
			IgnoreDefaultExcludes: asBool(m["ignore_default_excludes"]),
		}
		if v := asString(m["inherit"]); v != "" {
			policy.Inherit = v
		}
		c.ShellEnvironmentPolicy = policy
	}

	c.Hooks = nil
	if m := asMap(c.raw["hooks"]); m != nil {
		c.Hooks = &Hooks{
			PreBash:        asStringSlice(m["pre_bash"]),
			PostBash:       asStringSlice(m["post_bash"]),
			PostTurn:       asStringSlice(m["post_turn"]),
			OnSessionStart: asStringSlice(m["on_session_start"]),
		}
	}

	c.WindowsUTF8 = true
	if v := asBoolPtr(c.raw["windows_utf8"]); v != nil {
		c.WindowsUTF8 = *v
	}

	c.Extensions = Extensions{Enabled: true, TimeoutS: DefaultExtensionsTimeoutS, Config: map[string]map[string]any{}}
	if m := asMap(c.raw["extensions"]); m != nil {
		if v, ok := m["enabled"].(bool); ok {
			c.Extensions.Enabled = v
		}
		c.Extensions.Disabled = normalizeIDs(asStringSlice(m["disabled"]))
		if v := asInt(m["timeout_s"]); v > 0 {
			c.Extensions.TimeoutS = v
		}
		c.Extensions.Config = map[string]map[string]any{}
		for id, value := range asMap(m["config"]) {
			if section := asMap(value); section != nil {
				c.Extensions.Config[id] = section
			}
		}
	}
}

// normalizeIDs sorts extension ids and removes duplicates and empties, so the
// host sees a stable disabled set.
func normalizeIDs(ids []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}
