package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadEzpiDefaults(t *testing.T) {
	c, err := LoadEzpi(filepath.Join(t.TempDir(), "ezpi.json"))
	if err != nil {
		t.Fatal(err)
	}
	if c.BashTimeoutS != 120 || c.ToolOutputMaxChars != 65536 {
		t.Errorf("defaults = %d %d", c.BashTimeoutS, c.ToolOutputMaxChars)
	}
	if c.MaxCostUSD != nil || c.MaxTurns != nil || c.PricingPerToken != nil || c.Hooks != nil {
		t.Errorf("optional defaults = %+v", c)
	}
	if c.ShellEnvironmentPolicy != nil {
		t.Error("shell_environment_policy should default to nil")
	}
}

func TestLoadEzpiFull(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ezpi.json")
	content := `{
  // ezpi knobs
  "bash_timeout_s": 300,
  "tool_output_max_chars": 1024,
  "max_cost_usd": 2.5,
  "max_turns": 7,
  "meter": false,
  "pricing_per_token": { "input": 0.000003, "output": 0.000015, "cache_read": 0.0000003, "cache_write": 0.00000375 },
  "shell_environment_policy": {
    "inherit": "core",
    "exclude": ["*KEY*"],
    "include_only": [],
    "set": { "CI": "1" },
    "ignore_default_excludes": true
  },
  "hooks": {
    "pre_bash": ["test -z \"$SKIP\""],
    "post_bash": [],
    "post_turn": ["notify-send done"],
    "on_session_start": []
  },
  "future_knob": { "keep": true },
}`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := LoadEzpi(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.BashTimeoutS != 300 || c.ToolOutputMaxChars != 1024 {
		t.Errorf("limits = %d %d", c.BashTimeoutS, c.ToolOutputMaxChars)
	}
	if c.MaxCostUSD == nil || *c.MaxCostUSD != 2.5 {
		t.Errorf("max_cost_usd = %v", c.MaxCostUSD)
	}
	if c.MaxTurns == nil || *c.MaxTurns != 7 {
		t.Errorf("max_turns = %v", c.MaxTurns)
	}
	if c.PricingPerToken == nil || c.PricingPerToken.Input != 0.000003 || c.PricingPerToken.CacheWrite != 0.00000375 {
		t.Errorf("pricing = %+v", c.PricingPerToken)
	}
	policy := c.ShellEnvironmentPolicy
	if policy == nil || policy.Inherit != "core" || !policy.IgnoreDefaultExcludes {
		t.Fatalf("policy = %+v", policy)
	}
	if len(policy.Exclude) != 1 || policy.Exclude[0] != "*KEY*" || policy.Set["CI"] != "1" {
		t.Errorf("policy fields = %+v", policy)
	}
	if c.Hooks == nil || len(c.Hooks.PreBash) != 1 || len(c.Hooks.PostTurn) != 1 {
		t.Errorf("hooks = %+v", c.Hooks)
	}
}

func TestSaveEzpiPreservesUnknownKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ezpi.json")
	if err := os.WriteFile(path, []byte(`{"bash_timeout_s": 200, "future_knob": {"keep": true}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := LoadEzpi(path)
	if err != nil {
		t.Fatal(err)
	}
	c.Set("bash_timeout_s", 200)
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	reloaded, err := LoadEzpi(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := reloaded.raw["future_knob"]; !ok {
		t.Error("unknown key was dropped")
	}
	if reloaded.BashTimeoutS != 200 {
		t.Errorf("bash_timeout_s = %d", reloaded.BashTimeoutS)
	}
}

func TestEzpiExtensionsDefaults(t *testing.T) {
	c, err := LoadEzpi(filepath.Join(t.TempDir(), "ezpi.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !c.Extensions.Enabled {
		t.Error("extensions should default to enabled")
	}
	if c.Extensions.TimeoutS != DefaultExtensionsTimeoutS {
		t.Errorf("timeout = %d", c.Extensions.TimeoutS)
	}
	if len(c.Extensions.Disabled) != 0 || c.Extensions.Config == nil {
		t.Errorf("extensions = %+v", c.Extensions)
	}
}

func TestEzpiExtensionsFull(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ezpi.json")
	content := `{
  "extensions": {
    "enabled": true,
    "disabled": ["zzz", "ask-user-question", "zzz", ""],
    "timeout_s": 12,
    "config": { "ask-user-question": { "collapseKey": "ctrl+g" }, "other": {} }
  }
}`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := LoadEzpi(path)
	if err != nil {
		t.Fatal(err)
	}
	if !c.Extensions.Enabled || c.Extensions.TimeoutS != 12 {
		t.Fatalf("extensions = %+v", c.Extensions)
	}
	want := []string{"ask-user-question", "zzz"}
	if len(c.Extensions.Disabled) != len(want) {
		t.Fatalf("disabled = %v", c.Extensions.Disabled)
	}
	for i, id := range want {
		if c.Extensions.Disabled[i] != id {
			t.Fatalf("disabled = %v", c.Extensions.Disabled)
		}
	}
	if got := c.Extensions.Config["ask-user-question"]["collapseKey"]; got != "ctrl+g" {
		t.Fatalf("config = %v", c.Extensions.Config)
	}
}

func TestEzpiExtensionsDisabled(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ezpi.json")
	if err := os.WriteFile(path, []byte(`{"extensions": {"enabled": false}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := LoadEzpi(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.Extensions.Enabled {
		t.Fatal("enabled should be false")
	}
	c.Set("extensions.enabled", true)
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	reloaded, err := LoadEzpi(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reloaded.Extensions.Enabled {
		t.Fatal("enabled should be true after save")
	}
}

func TestEzpiWindowsUTF8(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    bool
	}{
		{"missing file", "", true},
		{"absent key", `{"bash_timeout_s": 300}`, true},
		{"explicit true", `{"windows_utf8": true}`, true},
		{"explicit false", `{"windows_utf8": false}`, false},
		{"non-bool string", `{"windows_utf8": "no"}`, true},
		{"non-bool number", `{"windows_utf8": 0}`, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "ezpi.json")
			if tc.content != "" {
				if err := os.WriteFile(path, []byte(tc.content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			c, err := LoadEzpi(path)
			if err != nil {
				t.Fatal(err)
			}
			if c.WindowsUTF8 != tc.want {
				t.Errorf("windows_utf8 = %v, want %v", c.WindowsUTF8, tc.want)
			}
		})
	}
}
