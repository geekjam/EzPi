package cli

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/geekjam/ezpi/internal/config"
	"github.com/geekjam/ezpi/internal/log"
	"github.com/geekjam/ezpi/internal/version"
)

func printEnvUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: ezpi env [--json]

Print where ezpi looks for configuration and what it resolved: the agent and
session directories with the rule that selected them, the configuration files
and whether they exist, the effective settings.json / ezpi.json values, the
masked auth.json credentials, and the environment variables that affect ezpi.

Flags:
      --json        print the report as JSON
  -h, --help        show this help
`)
}

// envFile is one configuration file under the agent directory and its status:
// present, missing, or error when it exists but cannot be parsed.
type envFile struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

// envPaths is the resolved directory and configuration file layout.
type envPaths struct {
	AgentDir         string    `json:"agent_dir"`
	AgentDirSource   string    `json:"agent_dir_source"`
	SessionDir       string    `json:"session_dir"`
	SessionDirSource string    `json:"session_dir_source"`
	Error            string    `json:"error,omitempty"`
	Files            []envFile `json:"files"`
}

// envCredential is one masked auth.json entry.
type envCredential struct {
	Provider string `json:"provider"`
	Type     string `json:"type"`
	Source   string `json:"source"`
	Key      string `json:"key"`
}

// envVariable is one environment variable that affects ezpi. Secret variables
// only report whether they are set; Value is never filled for them.
type envVariable struct {
	Name   string `json:"name"`
	Set    bool   `json:"set"`
	Value  string `json:"value,omitempty"`
	Secret bool   `json:"secret,omitempty"`
}

// envReport is everything `ezpi env` prints; the same value backs the text
// and the --json output.
type envReport struct {
	Version     string          `json:"version"`
	Paths       envPaths        `json:"paths"`
	Settings    map[string]any  `json:"settings"`
	Ezpi        map[string]any  `json:"ezpi"`
	Auth        []envCredential `json:"auth"`
	Environment []envVariable   `json:"environment"`

	settingsRows []envRow
	ezpiRows     []envRow
	settingsErr  string
	ezpiErr      string
	authErr      string
}

// envRow is one effective configuration item: its key as it appears in the
// file (dotted for nested objects) and its effective value.
type envRow struct {
	Key   string
	Value any
}

// Environment variables `ezpi env` lists. Path and editor variables show their
// value; key and proxy variables only report set/unset (README.md §5.4).
var (
	envValueVars  = []string{"EZPI_AGENT_DIR", "PI_CODING_AGENT_DIR", "EZPI_SESSION_DIR", "PI_CODING_AGENT_SESSION_DIR", "VISUAL", "EDITOR"}
	envSecretVars = []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "OPENAI_API_KEY", "HTTP_PROXY", "HTTPS_PROXY"}
)

// envFileNames are the configuration files listed under the agent directory,
// in a fixed order.
var envFileNames = []string{
	"settings.json", "models.json", "auth.json", "mcp.json", "keybindings.json", "trust.json", "ezpi.json",
}

// cmdEnv implements ezpi env (task 037). It is read-only and always succeeds
// once the arguments parse: missing files and parse errors are reported in the
// output instead of failing the command.
func cmdEnv(g globalFlags, args []string, s Streams) error {
	fs := flag.NewFlagSet("env", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	var asJSON, help bool
	fs.BoolVar(&asJSON, "json", false, "print JSON")
	addHelpFlags(fs, &help)
	g.register(fs)
	ok, err := parseCommand(fs, args, &help, printEnvUsage, s.Out)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("%w: unexpected argument %q", ErrUsage, fs.Arg(0))
	}

	report := buildEnvReport(g)
	if asJSON {
		enc := json.NewEncoder(s.Out)
		enc.SetEscapeHTML(false)
		return enc.Encode(report)
	}
	report.writeText(s.Out)
	return nil
}

// buildEnvReport resolves the paths and loads the configuration files. Every
// failure is captured in the report rather than returned, so the command still
// exits 0.
func buildEnvReport(g globalFlags) *envReport {
	report := &envReport{
		Version:     version.Version,
		Paths:       envPaths{Files: []envFile{}},
		Environment: environmentVars(),
	}
	agentDir, agentSource, err := resolveAgentDirWithSource(g)
	if err != nil {
		report.Paths.Error = err.Error()
		return report
	}
	report.Paths.AgentDir = agentDir
	report.Paths.AgentDirSource = agentSource

	settings, settingsErr := config.LoadSettings(filepath.Join(agentDir, "settings.json"))
	auth, authErr := config.LoadAuth(filepath.Join(agentDir, "auth.json"))
	ezpiCfg, ezpiErr := config.LoadEzpi(filepath.Join(agentDir, "ezpi.json"))

	sessionDir, sessionSource, err := resolveSessionDirWithSource(g, agentDir, settings)
	if err != nil {
		report.Paths.Error = err.Error()
		return report
	}
	report.Paths.SessionDir = sessionDir
	report.Paths.SessionDirSource = sessionSource

	for _, name := range envFileNames {
		file := envFile{Name: name, Path: filepath.Join(agentDir, name)}
		switch {
		case name == "settings.json" && settingsErr != nil:
			file.Status, file.Error = "error", settingsErr.Error()
		case name == "auth.json" && authErr != nil:
			file.Status, file.Error = "error", authErr.Error()
		case name == "ezpi.json" && ezpiErr != nil:
			file.Status, file.Error = "error", ezpiErr.Error()
		default:
			if info, statErr := os.Stat(file.Path); statErr == nil && !info.IsDir() {
				file.Status = "present"
			} else {
				file.Status = "missing"
			}
		}
		report.Paths.Files = append(report.Paths.Files, file)
	}

	if settingsErr != nil {
		report.settingsErr = settingsErr.Error()
	} else {
		report.settingsRows = settingsRows(settings)
		report.Settings = rowsToMap(report.settingsRows)
	}
	if ezpiErr != nil {
		report.ezpiErr = ezpiErr.Error()
	} else {
		report.ezpiRows = ezpiRows(ezpiCfg)
		report.Ezpi = rowsToMap(report.ezpiRows)
	}
	if authErr != nil {
		report.authErr = authErr.Error()
	} else {
		report.Auth = credentialRows(auth)
	}
	return report
}

// settingsRows returns every parsed settings.json key with its effective value
// (defaults included), in the README §4.3 order.
func settingsRows(s *config.Settings) []envRow {
	overrides := map[string]any{}
	if len(s.Compaction.ModelOverrides) > 0 {
		for id, override := range s.Compaction.ModelOverrides {
			entry := map[string]any{}
			if override.ReserveTokens != nil {
				entry["reserveTokens"] = *override.ReserveTokens
			}
			if override.KeepRecentTokens != nil {
				entry["keepRecentTokens"] = *override.KeepRecentTokens
			}
			overrides[id] = entry
		}
	}
	rows := []envRow{
		{"defaultProvider", s.DefaultProvider},
		{"defaultModel", s.DefaultModel},
		{"defaultThinkingLevel", s.DefaultThinkingLevel},
		{"modelThinkingLevels", envStringMap(s.ModelThinkingLevels)},
		{"enabledModels", envStrings(s.EnabledModels)},
		{"hideThinkingBlock", s.HideThinkingBlock},
		{"fullscreenCopyOnSelect", s.FullscreenCopyOnSelect},
		{"theme", s.Theme},
		{"treeFilterMode", s.TreeFilterMode},
		{"images.autoResize", s.Images.AutoResize},
		{"images.blockImages", s.Images.BlockImages},
		{"compaction.enabled", s.Compaction.Enabled},
		{"compaction.reserveTokens", s.Compaction.ReserveTokens},
		{"compaction.keepRecentTokens", s.Compaction.KeepRecentTokens},
		{"compaction.modelOverrides", overrides},
		{"retry.enabled", s.Retry.Enabled},
		{"retry.maxRetries", s.Retry.MaxRetries},
		{"retry.baseDelayMs", s.Retry.BaseDelayMs},
		{"retry.maxAgentDelayMs", s.Retry.MaxAgentDelayMs},
		{"sessionDir", s.SessionDir},
		{"shellPath", s.ShellPath},
		{"shellCommandPrefix", s.ShellCommandPrefix},
		{"httpProxy", s.HTTPProxy},
		{"httpIdleTimeoutMs", s.HTTPIdleTimeoutMs},
		{"quietStartup", s.QuietStartup},
		{"editorPaddingX", s.EditorPaddingX},
		{"outputPad", s.OutputPad},
		{"autocompleteMaxVisible", s.AutocompleteMaxVisible},
		{"defaultTools", envStrings(s.DefaultTools)},
		{"packages", envStrings(s.Packages)},
		{"extensions", envStrings(s.Extensions)},
	}
	return redactRows(rows)
}

// ezpiRows returns every parsed ezpi.json key with its effective value
// (defaults included), in the README §4.4 order.
func ezpiRows(c *config.EzpiConfig) []envRow {
	var cost any
	if c.MaxCostUSD != nil {
		cost = *c.MaxCostUSD
	}
	var turns any
	if c.MaxTurns != nil {
		turns = *c.MaxTurns
	}
	var pricing any
	if c.PricingPerToken != nil {
		pricing = map[string]any{
			"input":       c.PricingPerToken.Input,
			"output":      c.PricingPerToken.Output,
			"cache_read":  c.PricingPerToken.CacheRead,
			"cache_write": c.PricingPerToken.CacheWrite,
		}
	}
	var policy any
	if c.ShellEnvironmentPolicy != nil {
		p := c.ShellEnvironmentPolicy
		policy = map[string]any{
			"inherit":                 p.Inherit,
			"exclude":                 envStrings(p.Exclude),
			"include_only":            envStrings(p.IncludeOnly),
			"set":                     envStringMap(p.Set),
			"ignore_default_excludes": p.IgnoreDefaultExcludes,
		}
	}
	var hooks any
	if c.Hooks != nil {
		hooks = map[string]any{
			"pre_bash":         envStrings(c.Hooks.PreBash),
			"post_bash":        envStrings(c.Hooks.PostBash),
			"post_turn":        envStrings(c.Hooks.PostTurn),
			"on_session_start": envStrings(c.Hooks.OnSessionStart),
		}
	}
	configs := map[string]any{}
	if len(c.Extensions.Config) > 0 {
		for id, section := range c.Extensions.Config {
			configs[id] = section
		}
	}
	rows := []envRow{
		{"bash_timeout_s", c.BashTimeoutS},
		{"tool_output_max_chars", c.ToolOutputMaxChars},
		{"max_cost_usd", cost},
		{"max_turns", turns},
		{"pricing_per_token", pricing},
		{"shell_environment_policy", policy},
		{"hooks", hooks},
		{"extensions.enabled", c.Extensions.Enabled},
		{"extensions.disabled", envStrings(c.Extensions.Disabled)},
		{"extensions.timeout_s", c.Extensions.TimeoutS},
		{"extensions.config", configs},
		{"windows_utf8", c.WindowsUTF8},
	}
	return redactRows(rows)
}

// credentialRows masks every auth.json credential; full keys never leave the
// process (Standards.md §3.4).
func credentialRows(auth *config.Auth) []envCredential {
	rows := []envCredential{}
	for _, provider := range auth.Providers() {
		cred, ok := auth.Credential(provider)
		if !ok {
			continue
		}
		source, masked := maskCredential(cred)
		rows = append(rows, envCredential{Provider: provider, Type: cred.Type, Source: source, Key: masked})
	}
	return rows
}

// environmentVars reads the variables listed in README §5.4.
func environmentVars() []envVariable {
	vars := make([]envVariable, 0, len(envValueVars)+len(envSecretVars))
	for _, name := range envValueVars {
		value := os.Getenv(name)
		entry := envVariable{Name: name, Set: value != ""}
		if entry.Set {
			entry.Value = log.RedactText(value)
		}
		vars = append(vars, entry)
	}
	for _, name := range envSecretVars {
		vars = append(vars, envVariable{Name: name, Set: os.Getenv(name) != "", Secret: true})
	}
	return vars
}

// redactRows runs log.RedactText over every string inside the row values.
// Field names are left alone: extensions.config keys such as "collapseKey"
// would otherwise be redacted by log.SensitiveKey.
func redactRows(rows []envRow) []envRow {
	for i := range rows {
		rows[i].Value = redactEnvValue(rows[i].Value)
	}
	return rows
}

func redactEnvValue(v any) any {
	switch value := v.(type) {
	case string:
		return log.RedactText(value)
	case []string:
		out := make([]string, len(value))
		for i, item := range value {
			out[i] = log.RedactText(item)
		}
		return out
	case map[string]string:
		out := make(map[string]string, len(value))
		for key, item := range value {
			out[key] = log.RedactText(item)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(value))
		for key, item := range value {
			out[key] = redactEnvValue(item)
		}
		return out
	default:
		return v
	}
}

// rowsToMap turns dotted keys into the nested object shape of the source file.
func rowsToMap(rows []envRow) map[string]any {
	out := map[string]any{}
	for _, row := range rows {
		parts := strings.Split(row.Key, ".")
		cur := out
		for _, part := range parts[:len(parts)-1] {
			next, ok := cur[part].(map[string]any)
			if !ok {
				next = map[string]any{}
				cur[part] = next
			}
			cur = next
		}
		cur[parts[len(parts)-1]] = row.Value
	}
	return out
}

// envStrings and envStringMap keep empty collections as empty containers so
// the text table shows "-" while --json shows [] / {} instead of null.
func envStrings(items []string) []string {
	if items == nil {
		return []string{}
	}
	return items
}

func envStringMap(items map[string]string) map[string]string {
	if items == nil {
		return map[string]string{}
	}
	return items
}

// formatEnvValue renders one effective value for the text table.
func formatEnvValue(v any) string {
	switch value := v.(type) {
	case nil:
		return "null"
	case string:
		if value == "" {
			return "-"
		}
		return value
	case bool:
		return strconv.FormatBool(value)
	case int:
		return strconv.Itoa(value)
	case float64:
		return strconv.FormatFloat(value, 'g', -1, 64)
	case []string:
		if len(value) == 0 {
			return "-"
		}
		return strings.Join(value, ", ")
	default:
		data, err := json.Marshal(value)
		if err != nil {
			return "?"
		}
		text := string(data)
		if text == "{}" || text == "[]" || text == "null" {
			return "-"
		}
		return text
	}
}

// writeText renders the human-readable report (task 037 design).
func (r *envReport) writeText(w io.Writer) {
	fmt.Fprintf(w, "ezpi env %s\n\n", r.Version)
	fmt.Fprintln(w, "paths")
	if r.Paths.Error != "" {
		fmt.Fprintf(w, "  error: %s\n", r.Paths.Error)
	}
	if r.Paths.AgentDir != "" {
		fmt.Fprintf(w, "  %-20s  %s  (%s)\n", "agent dir", r.Paths.AgentDir, r.Paths.AgentDirSource)
	}
	if r.Paths.SessionDir != "" {
		fmt.Fprintf(w, "  %-20s  %s  (%s)\n", "session dir", r.Paths.SessionDir, r.Paths.SessionDirSource)
	}
	for _, file := range r.Paths.Files {
		fmt.Fprintf(w, "  %-20s  %s  %s\n", file.Name, file.Path, file.Status)
	}
	if r.Paths.Error != "" {
		return
	}

	fmt.Fprintln(w)
	fmt.Fprintln(w, "settings.json (effective)")
	if r.settingsErr != "" {
		fmt.Fprintf(w, "  error: %s\n", r.settingsErr)
	} else {
		writeEnvRows(w, r.settingsRows)
	}

	fmt.Fprintln(w)
	fmt.Fprintln(w, "ezpi.json (effective)")
	if r.ezpiErr != "" {
		fmt.Fprintf(w, "  error: %s\n", r.ezpiErr)
	} else {
		writeEnvRows(w, r.ezpiRows)
	}

	fmt.Fprintln(w)
	fmt.Fprintln(w, "auth.json")
	switch {
	case r.authErr != "":
		fmt.Fprintf(w, "  error: %s\n", r.authErr)
	case len(r.Auth) == 0:
		fmt.Fprintln(w, "  no credentials")
	default:
		fmt.Fprintf(w, "  %-20s%-11s%-11s%s\n", "PROVIDER", "TYPE", "SOURCE", "KEY")
		for _, cred := range r.Auth {
			fmt.Fprintf(w, "  %-20s%-11s%-11s%s\n", cred.Provider, cred.Type, cred.Source, cred.Key)
		}
	}

	fmt.Fprintln(w)
	fmt.Fprintln(w, "environment")
	for _, variable := range r.Environment {
		value := "unset"
		switch {
		case variable.Set && variable.Secret:
			value = "set"
		case variable.Set:
			value = variable.Value
		case !variable.Secret:
			value = "(unset)"
		}
		fmt.Fprintf(w, "  %-34s  %s\n", variable.Name, value)
	}
}

func writeEnvRows(w io.Writer, rows []envRow) {
	for _, row := range rows {
		fmt.Fprintf(w, "  %-34s  %s\n", row.Key, formatEnvValue(row.Value))
	}
}
