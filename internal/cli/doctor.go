package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/geekjam/ezpi/internal/config"
	"github.com/geekjam/ezpi/internal/ext"
	"github.com/geekjam/ezpi/internal/pi"
	"github.com/geekjam/ezpi/internal/provider"
	"github.com/geekjam/ezpi/internal/version"
)

func printDoctorUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: ezpi doctor

Run offline self-checks: agent directory, settings/models/auth parsing, shell
detection, session directory writability, unsupported APIs and pi extensions.
`)
}

// cmdDoctor implements ezpi doctor.
func cmdDoctor(g globalFlags, args []string, s Streams) error {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	var help bool
	addHelpFlags(fs, &help)
	g.register(fs)
	ok, err := parseCommand(fs, args, &help, printDoctorUsage, s.Out)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("%w: unexpected argument %q", ErrUsage, fs.Arg(0))
	}

	rep := newDoctorReport(s.Out)
	fmt.Fprintf(rep.w, "ezpi doctor %s\n\n", version.Version)

	agentDir, err := resolveAgentDir(g)
	if err != nil {
		rep.line("agent dir", err.Error(), "error")
		return rep.finish()
	}
	agentExists := false
	if info, statErr := os.Stat(agentDir); statErr == nil {
		if info.IsDir() {
			agentExists = true
			rep.line("agent dir", agentDir, "ok")
		} else {
			rep.line("agent dir", agentDir+" (not a directory)", "error")
		}
	} else if errors.Is(statErr, os.ErrNotExist) {
		rep.line("agent dir", agentDir+" (missing; run ezpi init or pass --agent-dir)", "error")
	} else {
		rep.line("agent dir", statErr.Error(), "error")
	}

	settings, settingsErr := loadSettings(agentDir)
	settingsPath := filepath.Join(agentDir, "settings.json")
	switch {
	case settingsErr != nil:
		rep.line("settings.json", settingsErr.Error(), "error")
	case !fileExists(settingsPath):
		rep.line("settings.json", "not found (using defaults)", "warn")
	default:
		rep.line("settings.json", fmt.Sprintf("provider=%s model=%s thinking=%s",
			orDash(settings.DefaultProvider), orDash(settings.DefaultModel), settings.DefaultThinkingLevel), "ok")
	}
	if settingsErr == nil && settings != nil {
		if unknown := nonBashTools(settings.DefaultTools); len(unknown) > 0 {
			rep.line("defaultTools", "only bash, extension, and MCP tools are available: "+strings.Join(unknown, ", "), "warn")
		}
	}
	if !fileExists(settingsPath) {
		if legacy := legacyPiAgentDir(agentDir); legacy != "" {
			rep.line("pi agent dir", legacy+" (legacy; run ezpi init --from-pi to copy the configuration)", "warn")
		}
	}

	models, issues, modelsErr := config.LoadModelsLenient(filepath.Join(agentDir, "models.json"))
	if modelsErr != nil {
		rep.line("models.json", modelsErr.Error(), "error")
	} else {
		modelCount := 0
		for _, provider := range models.ProviderList() {
			modelCount += len(provider.Models)
		}
		rep.line("models.json", fmt.Sprintf("%d provider(s), %d model(s)", len(models.Providers), modelCount), "ok")
		for _, issue := range issues {
			level := "error"
			if issue.Warning {
				level = "warn"
			}
			rep.line("models.json", issue.Message, level)
		}
		for _, provider := range models.ProviderList() {
			for _, msg := range baseURLIssues(provider, nil) {
				rep.line("models.json", msg, "warn")
			}
			for _, model := range provider.Models {
				for _, msg := range baseURLIssues(provider, model) {
					rep.line("models.json", msg, "warn")
				}
			}
		}
		if settingsErr == nil && settings != nil {
			if msg := thinkingIssue(models, settings); msg != "" {
				rep.line("models.json", msg, "warn")
			}
		}
	}

	authPath := filepath.Join(agentDir, "auth.json")
	auth, authErr := config.LoadAuth(authPath)
	switch {
	case authErr != nil:
		rep.line("auth.json", authErr.Error(), "error")
	case !fileExists(authPath):
		rep.line("auth.json", "not found (no credentials)", "warn")
	default:
		rep.line("auth.json", fmt.Sprintf("%d credential(s)", len(auth.Providers())), "ok")
		if warning := auth.PermWarning(); warning != "" {
			rep.line("auth.json", warning, "warn")
		}
		for _, provider := range auth.Providers() {
			if cred, ok := auth.Credential(provider); ok && cred.Type != "api_key" {
				rep.line("auth.json", fmt.Sprintf("provider %q uses %s (ezpi supports api keys only)", provider, cred.Type), "warn")
			}
		}
	}

	shellPath, shellSource := detectShell(settings)
	if shellPath == "" {
		rep.line("shell", "no bash found (set shellPath in settings.json)", "error")
	} else {
		rep.line("shell", fmt.Sprintf("%s (%s)", shellPath, shellSource), "ok")
	}

	if sessionDir, sessionErr := resolveSessionDir(g, agentDir, settings); sessionErr != nil {
		rep.line("session dir", sessionErr.Error(), "error")
	} else if !agentExists {
		rep.line("session dir", "skipped (agent directory missing)", "warn")
	} else if writeErr := probeWritable(sessionDir); writeErr != nil {
		rep.line("session dir", fmt.Sprintf("%s (%v)", sessionDir, writeErr), "error")
	} else {
		rep.line("session dir", sessionDir+" (writable)", "ok")
		stateDir := config.SessionDirForCwd(sessionDir, cwdOrEmpty())
		if writeErr := probeWritable(stateDir); writeErr != nil {
			rep.line("state dir", fmt.Sprintf("%s (%v)", stateDir, writeErr), "error")
		} else {
			rep.line("state dir", stateDir+" (writable, context.json, memory/ and journal.jsonl)", "ok")
		}
	}

	if settingsErr == nil && settings != nil {
		cwd, cwdErr := os.Getwd()
		if cwdErr != nil {
			cwd = ""
		}
		resources, resErr := loadResources(agentDir, cwd, settings)
		if resErr != nil {
			rep.line("resources", resErr.Error(), "error")
		} else {
			trustDetail := "no project resources"
			if config.HasProjectResources(resources.ProjectRoot) {
				if resources.Trusted {
					trustDetail = resources.ProjectRoot + " (trusted)"
				} else if resources.TrustKnown {
					trustDetail = resources.ProjectRoot + " (not trusted)"
				} else {
					trustDetail = resources.ProjectRoot + " (not decided; the TUI asks on first start)"
				}
			}
			level := "ok"
			if config.HasProjectResources(resources.ProjectRoot) && !resources.Trusted {
				level = "warn"
			}
			rep.line("trust", trustDetail, level)

			projectSkills, userSkills := 0, 0
			for _, skill := range resources.Skills {
				if skill.Scope == "project" {
					projectSkills++
				} else {
					userSkills++
				}
			}
			rep.line("skills", fmt.Sprintf("%d user, %d project", userSkills, projectSkills), "ok")
			rep.line("prompts", fmt.Sprintf("%d template(s)", len(resources.Templates)), "ok")
			rep.line("themes", fmt.Sprintf("%d built-in, %d custom", len([]string{"system", "dark", "light"}), len(resources.Themes)), "ok")
			for _, warning := range resources.Warnings {
				rep.line("resources", warning, "warn")
			}
		}
		rep.line("extensions", extensionsReport(agentDir), extensionsLevel(agentDir))

		mcp, mcpErr := config.LoadMCP(filepath.Join(agentDir, "mcp.json"))
		switch {
		case mcpErr != nil:
			rep.line("mcp.json", mcpErr.Error(), "error")
		case len(mcp.Servers) == 0:
			rep.line("mcp.json", "no servers configured", "ok")
		default:
			disabled := 0
			for _, server := range mcp.Servers {
				if server.Enabled != nil && !*server.Enabled {
					disabled++
				}
			}
			rep.line("mcp.json", fmt.Sprintf("%d server(s), %d disabled", len(mcp.Servers), disabled), "ok")
		}

		compat := pi.ProbeCompat(agentDir, settings.Packages)
		if !compat.Empty() {
			if len(compat.Packages) > 0 {
				rep.line("[Compat]", fmt.Sprintf("packages: %d not loaded (pi TypeScript extensions are not supported; ask_user_question is built in): %s",
					len(compat.Packages), strings.Join(compat.Packages, ", ")), "warn")
			}
			if len(compat.Extensions) > 0 {
				rep.line("[Compat]", fmt.Sprintf("extensions: %d entries not loaded (only .js extension files are loaded): %s",
					len(compat.Extensions), strings.Join(compat.Extensions, ", ")), "warn")
			}
		}
	}

	return rep.finish()
}

// doctorReport renders the aligned doctor report and counts findings. It uses
// fixed column widths rather than tabwriter so that absolute paths do not
// change the layout and golden tests stay stable.
type doctorReport struct {
	w        io.Writer
	problems int
	warnings int
}

func newDoctorReport(w io.Writer) *doctorReport {
	return &doctorReport{w: w}
}

// thinkingIssue reports the default model when its thinking level would be
// dropped because the model entry does not declare "reasoning": true. A missing
// field is legal but is almost always an oversight, and the level silently
// doing nothing is hard to spot (README.md §4.2).
func thinkingIssue(models *config.Models, settings *config.Settings) string {
	providerID, model, err := selectModel(models, settings, "", "")
	if err != nil || model == nil {
		return ""
	}
	if provider := models.Providers[providerID]; provider != nil {
		model = provider.EffectiveModel(model)
	}
	level, err := selectThinking(settings, providerID, model.ID, "")
	if err != nil || level == provider.ThinkingOff || model.Reasoning {
		return ""
	}
	return fmt.Sprintf("provider %q model %q does not set \"reasoning\": true, so thinking level %q is not sent (use --thinking off to silence this)",
		providerID, model.ID, level)
}

// baseURLIssues reports base URLs that would make the adapter request a
// doubled "/v1/v1/..." path. model is nil for the provider-level URL; with a
// model only its own baseUrl is checked.
func baseURLIssues(provider *config.Provider, model *config.Model) []string {
	api := provider.APIFor(model)
	path := protocolPath(api)
	if path == "" {
		return nil
	}
	baseURL := provider.BaseURL
	where := fmt.Sprintf("provider %q", provider.ID)
	if model != nil {
		// Only an explicit model-level baseUrl adds a second check; an
		// inherited one is already covered by the provider line.
		baseURL = model.BaseURL
		where = fmt.Sprintf("provider %q model %q", provider.ID, model.ID)
	}
	baseURL = strings.TrimRight(baseURL, "/")
	if !strings.HasSuffix(baseURL, "/v1") {
		return nil
	}
	return []string{fmt.Sprintf(
		"%s baseUrl ends with /v1 but api %s appends %s (request path /v1%s); pi's models.json often includes /v1",
		where, api, path, path)}
}

func (r *doctorReport) line(label, detail, level string) {
	fmt.Fprintf(r.w, "%-14s %-5s %s\n", label, level, detail)
	switch level {
	case "error":
		r.problems++
	case "warn":
		r.warnings++
	}
}

func (r *doctorReport) finish() error {
	fmt.Fprintf(r.w, "\n%d problem(s), %d warning(s)\n", r.problems, r.warnings)
	if r.problems > 0 {
		return fmt.Errorf("%d problem(s) found", r.problems)
	}
	return nil
}

// detectShell resolves bash the same way the bash tool will (Standards.md
// §3.2): settings.shellPath, then Git for Windows locations, then PATH.
func detectShell(settings *config.Settings) (path, source string) {
	if settings != nil && settings.ShellPath != "" {
		return settings.ShellPath, "settings.shellPath"
	}
	if runtime.GOOS == "windows" {
		for _, envName := range []string{"ProgramFiles", "ProgramFiles(x86)"} {
			if root := os.Getenv(envName); root != "" {
				candidate := filepath.Join(root, "Git", "bin", "bash.exe")
				if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
					return candidate, "Git for Windows"
				}
			}
		}
		if candidate, err := exec.LookPath("bash.exe"); err == nil {
			return candidate, "PATH"
		}
		return "", ""
	}
	if candidate, err := exec.LookPath("bash"); err == nil {
		return candidate, "PATH"
	}
	return "", ""
}

// probeWritable verifies that dir can be created and written to.
func cwdOrEmpty() string {
	cwd, err := os.Getwd()
	if err != nil {
		return ""
	}
	return cwd
}

// legacyPiAgentDir returns ~/.pi/agent when agentDir is the default ~/.ezpi
// directory and the legacy pi directory still has a settings.json. It points
// migrating users at `ezpi init --from-pi` without ever reading pi's files.
func legacyPiAgentDir(agentDir string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	defaultDir := filepath.Join(home, ".ezpi")
	if !samePath(agentDir, defaultDir) {
		return ""
	}
	legacy := filepath.Join(home, ".pi", "agent")
	if !fileExists(filepath.Join(legacy, "settings.json")) {
		return ""
	}
	return legacy
}

func samePath(a, b string) bool {
	a, aErr := filepath.Abs(a)
	b, bErr := filepath.Abs(b)
	if aErr != nil || bErr != nil {
		return false
	}
	if runtime.GOOS == "windows" {
		return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

func probeWritable(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".ezpi-doctor-*")
	if err != nil {
		return err
	}
	name := f.Name()
	if err := f.Close(); err != nil {
		return err
	}
	return os.Remove(name)
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func orDash(value string) string {
	if value == "" {
		return "-"
	}
	return value
}

// nonBashTools returns the defaultTools entries that are not bash. The
// built-in tools are bash plus whatever mcp.json provides, so anything else is
// worth a warning (README.md §4.3).
func nonBashTools(tools []string) []string {
	var out []string
	for _, tool := range tools {
		name := strings.TrimPrefix(strings.TrimPrefix(tool, "+"), "-")
		name = strings.TrimSpace(name)
		if name == "" || name == "bash" {
			continue
		}
		out = append(out, name)
	}
	return out
}

// extensionsReport describes the JavaScript extension host: whether it is
// enabled, how many user extensions live under <agent-dir>/extensions, and
// which ones failed to load. The report loads the host for real so a broken
// user extension shows up here instead of at session start (README.md §6.5).
func extensionsReport(agentDir string) string {
	cfg, err := config.LoadEzpi(filepath.Join(agentDir, "ezpi.json"))
	if err != nil {
		return err.Error()
	}
	disabled := len(cfg.Extensions.Disabled)
	if !cfg.Extensions.Enabled {
		return fmt.Sprintf("disabled (ezpi.json extensions.enabled=false, %d listed as disabled)", disabled)
	}
	userFiles, _ := filepath.Glob(filepath.Join(agentDir, "extensions", "*.js"))
	parts := []string{fmt.Sprintf("enabled, %d user file(s), timeout %ds", len(userFiles), cfg.Extensions.TimeoutS)}
	if disabled > 0 {
		parts = append(parts, fmt.Sprintf("%d disabled", disabled))
	}
	host, err := ext.New(ext.Options{
		AgentDir:     agentDir,
		Mode:         "doctor",
		ExtensionDir: filepath.Join(agentDir, "extensions"),
		Disabled:     cfg.Extensions.Disabled,
		Config:       cfg.Extensions.Config,
	})
	if err != nil {
		parts = append(parts, "failed to start: "+err.Error())
		return strings.Join(parts, ", ")
	}
	defer host.Close()
	tools := host.ToolNames()
	if len(tools) == 0 {
		parts = append(parts, "no tools")
	} else {
		parts = append(parts, fmt.Sprintf("%d tool(s): %s", len(tools), strings.Join(tools, ", ")))
	}
	if warnings := host.Warnings(); len(warnings) > 0 {
		parts = append(parts, strings.Join(warnings, "; "))
	}
	return strings.Join(parts, ", ")
}

// extensionsLevel reports whether the extensions line is a warning.
func extensionsLevel(agentDir string) string {
	cfg, err := config.LoadEzpi(filepath.Join(agentDir, "ezpi.json"))
	if err != nil || !cfg.Extensions.Enabled {
		return "warn"
	}
	return "ok"
}
