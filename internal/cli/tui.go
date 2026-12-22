package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/geekjam/ezpi/internal/agent"
	"github.com/geekjam/ezpi/internal/attach"
	"github.com/geekjam/ezpi/internal/config"
	"github.com/geekjam/ezpi/internal/keymap"
	"github.com/geekjam/ezpi/internal/log"
	"github.com/geekjam/ezpi/internal/mcp"
	"github.com/geekjam/ezpi/internal/pi"
	"github.com/geekjam/ezpi/internal/prompt"
	"github.com/geekjam/ezpi/internal/provider"
	"github.com/geekjam/ezpi/internal/tool/bash"
	"github.com/geekjam/ezpi/internal/tui"
	"github.com/geekjam/ezpi/internal/tui/picker"
	"github.com/geekjam/ezpi/internal/version"
)

// runInteractive starts the alt-screen TUI (README.md §3.2). It shares --resume
// and --fork with the headless path.
func runInteractive(ctx context.Context, g globalFlags, flags runFlags, streams Streams) error {
	if !streamsAreTerminal(streams) {
		return fmt.Errorf("%w: interactive mode needs a terminal; use -p TEXT for a headless run", ErrUsage)
	}
	host, err := newTUIHost(ctx, g, flags, streams)
	if err != nil {
		return err
	}
	defer host.Close()

	resources, err := host.Resources()
	if err != nil {
		return err
	}
	askTrust := false
	if host.resources != nil {
		askTrust = config.HasProjectResources(host.resources.ProjectRoot) && !host.resources.TrustKnown
	}
	opts := tui.Options{
		Host:       host,
		Meta:       resources.Meta,
		Theme:      resources.Theme,
		Keys:       resources.Keys,
		Startup:    resources.Startup,
		AskTrust:   askTrust,
		Components: host.components,
	}
	return tui.Run(ctx, opts)
}

// streamsAreTerminal guards the TUI against piped stdin/stdout, which cannot
// render an alt-screen interface.
func streamsAreTerminal(streams Streams) bool {
	in, ok := streams.In.(*os.File)
	if !ok || !isTerminal(in) {
		return false
	}
	if out, ok := streams.Out.(*os.File); ok && !isTerminal(out) {
		return false
	}
	return true
}

// tuiHost implements tui.Host on top of the cli's agent wiring.
type tuiHost struct {
	ctx     context.Context
	g       globalFlags
	streams Streams
	quiet   Streams

	agentDir      string
	cwd           string
	sessionRoot   string
	themeOverride string

	settings    *config.Settings
	models      *config.Models
	ezpi        *config.EzpiConfig
	ag          *agent.Agent
	resources   *resourceSet
	mcpServers  []tui.MCPServerInfo
	mcpWarnings []string
	extWarnings []string
	// theme and keys are the theme and keymap the running interface uses; the
	// extension host reads them through pi.ui (README.md §7.2).
	theme *tui.Theme
	keys  *keymap.Map
	// components presents extension components as an overlay (pi.ui.custom).
	components *tui.Components
}

func newTUIHost(ctx context.Context, g globalFlags, flags runFlags, streams Streams) (*tuiHost, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return nil, fmt.Errorf("%w: cannot determine the working directory: %v", ErrConfig, err)
	}
	agentDir, err := resolveAgentDir(g)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrConfig, err)
	}
	host := &tuiHost{
		ctx:           ctx,
		g:             g,
		streams:       streams,
		quiet:         Streams{Out: io.Discard, Err: io.Discard, In: streams.In},
		agentDir:      agentDir,
		cwd:           cwd,
		themeOverride: flags.UseTheme,
		components:    tui.NewComponents(),
	}
	if err := host.loadConfig(); err != nil {
		return nil, err
	}
	if err := host.loadResources(); err != nil {
		return nil, err
	}
	// Theme and keys arrive with Resources(); extensions read them lazily, so
	// the host starts with the plain-text fallback (no terminal queries here).
	host.keys = keymap.New(keymap.Defaults(runtime.GOOS), nil)
	ag, warnings, err := buildAgent(ctx, g, flags, host.quiet, host.extEnv())
	if err != nil {
		return nil, err
	}
	host.mcpWarnings = append(host.mcpWarnings, warnings...)
	host.ag = ag
	host.cwd = ag.Cwd()
	if root, err := resolveSessionDir(g, agentDir, host.settings); err == nil {
		host.sessionRoot = root
	}
	return host, nil
}

func (h *tuiHost) loadResources() error {
	resources, err := loadResources(h.agentDir, h.cwd, h.settings)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrConfig, err)
	}
	h.resources = resources
	if err := h.loadMCPConfig(); err != nil {
		h.mcpWarnings = append(h.mcpWarnings, err.Error())
	}
	return nil
}

func (h *tuiHost) loadMCPConfig() error {
	servers, err := config.LoadMCP(filepath.Join(h.agentDir, "mcp.json"))
	if err != nil {
		return err
	}
	h.mcpServers = nil
	for _, name := range servers.ServerNames() {
		server := servers.Servers[name]
		enabled := server.Enabled == nil || *server.Enabled
		kind := server.Type
		if kind == "" {
			if server.Command != "" {
				kind = "stdio"
			} else {
				kind = "http"
			}
		}
		h.mcpServers = append(h.mcpServers, tui.MCPServerInfo{
			Name:        name,
			Description: server.Description,
			Type:        kind,
			Enabled:     enabled,
			Source:      filepath.Join(h.agentDir, "mcp.json"),
		})
	}
	return nil
}

func (h *tuiHost) loadConfig() error {
	settings, err := loadSettings(h.agentDir)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrConfig, err)
	}
	models, err := config.LoadModels(filepath.Join(h.agentDir, "models.json"))
	if err != nil {
		return fmt.Errorf("%w: %v", ErrConfig, err)
	}
	ezpiConfig, err := config.LoadEzpi(filepath.Join(h.agentDir, "ezpi.json"))
	if err != nil {
		return fmt.Errorf("%w: %v", ErrConfig, err)
	}
	h.settings, h.models, h.ezpi = settings, models, ezpiConfig
	return nil
}

// Close releases the active agent.
func (h *tuiHost) Close() {
	if h.ag != nil {
		_ = h.ag.Close()
	}
}

// Runner implements tui.Host.
func (h *tuiHost) Runner() tui.Runner { return h.ag }

// Models implements tui.Host.
func (h *tuiHost) Models() []picker.ModelEntry {
	var entries []picker.ModelEntry
	for _, providerID := range h.models.ProviderList() {
		for _, model := range providerID.Models {
			// The picker shows the values the agent would use.
			model = providerID.EffectiveModel(model)
			api := providerID.APIFor(model)
			if !config.IsSupportedAPI(api) {
				continue
			}
			levels := []string{"off"}
			if model.Reasoning {
				levels = providerThinkingNames()
			}
			entries = append(entries, picker.ModelEntry{
				Provider: providerID.ID,
				Model:    model.ID,
				Name:     firstNonEmpty(model.Name, model.ID),
				Thinking: levels,
			})
		}
	}
	return entries
}

func providerThinkingNames() []string {
	levels := provider.ThinkingLevels()
	names := make([]string, len(levels))
	for i, level := range levels {
		names[i] = string(level)
	}
	return names
}

// Meta implements tui.Host.
func (h *tuiHost) Meta() tui.Meta { return h.meta() }

func (h *tuiHost) meta() tui.Meta { return h.metaFor(h.ag) }

func (h *tuiHost) metaFor(ag *agent.Agent) tui.Meta {
	meta := tui.Meta{
		Cwd:               h.cwd,
		AgentDir:          h.agentDir,
		ThemeName:         h.settings.Theme,
		HideThinking:      h.settings.HideThinkingBlock,
		CopyOnSelect:      h.settings.FullscreenCopyOnSelect,
		Extensions:        h.ezpi.Extensions.Enabled,
		CompactionEnabled: h.settings.Compaction.Enabled,
		StatusLine:        true,
		TreeFilterMode:    h.settings.TreeFilterMode,
	}
	if h.resources != nil {
		meta.Trusted = h.resources.Trusted
		meta.ProjectRoot = h.resources.ProjectRoot
		meta.TrustPath = h.resources.TrustPath
		meta.Themes = h.resources.ThemeNames()
		for _, skill := range h.resources.Skills {
			meta.Skills = append(meta.Skills, tui.SkillInfo{
				Name: skill.Name, Description: skill.Description, Path: skill.Path, Scope: skill.Scope,
			})
		}
		for _, template := range h.resources.Templates {
			meta.Templates = append(meta.Templates, tui.TemplateInfo{
				Name: template.Name, Description: template.Description, Hint: template.ArgumentHint, Content: template.Content,
			})
		}
	}
	meta.MCPServers = append(meta.MCPServers, h.mcpServers...)
	if h.settings.Theme != "" {
		meta.ThemeName = h.settings.Theme
	}
	if h.themeOverride != "" {
		meta.ThemeName = h.themeOverride
	}
	if ag == nil {
		return meta
	}
	label := ag.ModelLabel()
	if slash := strings.Index(label, "/"); slash >= 0 {
		meta.Provider, meta.Model = label[:slash], label[slash+1:]
	} else {
		meta.Model = label
	}
	meta.Thinking = string(ag.ThinkingLevel())
	session := ag.Session()
	meta.SessionID = session.ID
	meta.SessionPath = session.Path
	meta.MemoryDir = ag.MemoryDir()
	meta.Cwd = ag.Cwd()
	return meta
}

// Reload implements tui.Host: it rebuilds the agent for a new model, thinking
// level, or session.
func (h *tuiHost) Reload(opts tui.ReloadOptions) (tui.Runner, []pi.Message, tui.Meta, error) {
	flags := runFlags{
		Provider: opts.Provider,
		Model:    opts.Model,
		Thinking: opts.Thinking,
	}
	sessionRef := h.sessionPath()
	switch {
	case opts.NewSession:
	case opts.ResumeID != "":
		flags.Resume = opts.ResumeID
		flags.ResumeSet = true
	case opts.Fork:
		flags.Resume = sessionRef
		flags.ResumeSet = true
		flags.Fork = true
	default:
		if sessionRef != "" {
			flags.Resume = sessionRef
			flags.ResumeSet = true
		}
	}
	ag, warnings, err := buildAgent(h.ctx, h.g, flags, h.quiet, h.extEnv())
	if err != nil {
		return nil, nil, tui.Meta{}, err
	}
	h.extWarnings = warnings
	h.mcpWarnings = append(h.mcpWarnings, warnings...)
	// Persist an explicit model/thinking choice so pi and ezpi agree.
	if opts.Provider != "" || opts.Model != "" || opts.Thinking != "" {
		meta := h.metaFor(ag)
		h.settings.Set("defaultProvider", meta.Provider)
		h.settings.Set("defaultModel", meta.Model)
		h.settings.Set("defaultThinkingLevel", meta.Thinking)
		if err := h.settings.Save(); err != nil {
			fmt.Fprintf(h.quiet.Err, "warning: saving settings: %v\n", err)
		}
		if ag.Session().Resumed {
			_ = ag.SetModel(meta.Provider, meta.Model)
			_ = ag.SetThinkingLevel(provider.ThinkingLevel(meta.Thinking))
		}
	}
	old := h.ag
	h.ag = ag
	if old != nil {
		_ = old.Close()
	}
	return ag, ag.DisplayHistory(), h.meta(), nil
}

func (h *tuiHost) sessionPath() string {
	if h.ag == nil {
		return ""
	}
	return h.ag.Session().Path
}

// SaveSetting implements tui.Host.
func (h *tuiHost) SaveSetting(key, value string) error {
	switch key {
	case "theme":
		h.settings.Set("theme", value)
	case "thinking":
		h.settings.Set("defaultThinkingLevel", value)
	case "compaction":
		h.settings.Set("compaction.enabled", value == "on")
	case "meter":
		h.ezpi.Set("meter", value == "on")
		return h.ezpi.Save()
	case "extensions":
		h.ezpi.Set("extensions.enabled", value == "on")
		return h.ezpi.Save()
	case "model":
		providerID, modelID := splitModelValue(value)
		h.settings.Set("defaultProvider", providerID)
		h.settings.Set("defaultModel", modelID)
	case "sessionName":
		return nil
	case "statusLine":
		return nil
	default:
		return nil
	}
	return h.settings.Save()
}

func splitModelValue(value string) (string, string) {
	providerID, modelID, ok := strings.Cut(value, "/")
	if !ok {
		return "", value
	}
	return providerID, modelID
}

// Sessions implements tui.Host.
func (h *tuiHost) Sessions() ([]picker.SessionItem, error) {
	records, err := listSessions(h.sessionRoot)
	if err != nil {
		return nil, err
	}
	items := make([]picker.SessionItem, 0, len(records))
	for _, record := range records {
		if record.Header.Cwd != "" && normalizePath(record.Header.Cwd) != normalizePath(h.cwd) {
			continue
		}
		items = append(items, picker.SessionItem{
			ID:       record.Header.ID,
			Name:     record.Name,
			Path:     record.Path,
			Modified: record.ModTime,
			Messages: record.Messages,
		})
	}
	sort.SliceStable(items, func(i, j int) bool {
		return items[i].Modified.After(items[j].Modified)
	})
	if len(items) > 50 {
		items = items[:50]
	}
	return items, nil
}

func normalizePath(path string) string {
	return strings.ToLower(filepath.ToSlash(filepath.Clean(path)))
}

// DeleteSession implements tui.Host: the session file and its state directory
// move to the trash directory, matching `ezpi sessions rm`.
func (h *tuiHost) DeleteSession(id string) error {
	path, err := findSessionRef(h.sessionRoot, id)
	if err != nil {
		return err
	}
	_, err = trashSession(h.sessionRoot, path)
	return err
}

// RenameSession implements tui.Host.
func (h *tuiHost) RenameSession(id, name string) error {
	path, err := findSessionRef(h.sessionRoot, id)
	if err != nil {
		return err
	}
	session, err := pi.OpenSession(path)
	if err != nil {
		return err
	}
	defer session.Close()
	return session.SetName(name)
}

// Export implements tui.Host.
func (h *tuiHost) Export(path string) (string, error) {
	sessionPath := h.sessionPath()
	if sessionPath == "" {
		return "", fmt.Errorf("%w: no session to export", ErrConfig)
	}
	session, err := pi.ReadSession(sessionPath)
	if err != nil {
		return "", err
	}
	entries, err := session.PathToLeaf()
	if err != nil {
		return "", err
	}
	content := log.RedactText(exportMarkdown(session.Header(), entries))
	if path == "" {
		path = filepath.Join(h.cwd, "ezpi-session-"+session.Header().ID+".md")
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return "", err
	}
	return path, nil
}

// EditText implements tui.Host: the draft opens in $VISUAL/$EDITOR.
func (h *tuiHost) EditText(text string) (string, error) {
	file, err := os.CreateTemp("", "ezpi-draft-*.md")
	if err != nil {
		return "", err
	}
	path := file.Name()
	defer os.Remove(path)
	if _, err := file.WriteString(text); err != nil {
		file.Close()
		return "", err
	}
	file.Close()
	if err := h.editFile(path); err != nil {
		return "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return strings.TrimRight(string(data), "\n"), nil
}

// OpenPath implements tui.Host.
func (h *tuiHost) OpenPath(path string) error {
	if path == "" {
		return fmt.Errorf("%w: no context.json for this session", ErrConfig)
	}
	if _, err := os.Stat(path); err != nil {
		return err
	}
	return h.editFile(path)
}

func (h *tuiHost) editFile(path string) error {
	editor := editCommand()
	parts := strings.Fields(editor)
	if len(parts) == 0 {
		return fmt.Errorf("%w: no $VISUAL or $EDITOR configured", ErrConfig)
	}
	args := append(parts[1:], path)
	cmd := exec.CommandContext(h.ctx, parts[0], args...)
	cmd.Stdin = h.streams.In
	cmd.Stdout = h.streams.Out
	cmd.Stderr = h.streams.Err
	return cmd.Run()
}

// CopyText implements tui.Host with the platform clipboard.
func (h *tuiHost) CopyText(text string) error {
	return writeClipboard(text)
}

// Attach implements tui.Host: it expands the @path tokens of a prompt into
// <file> blocks and image attachments (task 041). The images.autoResize
// setting applies to the images it prepares.
func (h *tuiHost) Attach(text string) (tui.Attached, error) {
	parsed, err := attach.Parse(text, attach.Options{Cwd: h.cwd, Image: imageOptions(h.settings)})
	if err != nil {
		return tui.Attached{}, err
	}
	return tui.Attached{Text: parsed.Text, Images: parsed.Images}, nil
}

// ReadClipboardImage implements tui.Host: a clipboard image is written to a
// temporary PNG and its path returned; ("", nil) means the clipboard holds no
// image and the terminal's text paste handles the key instead.
func (h *tuiHost) ReadClipboardImage() (string, error) {
	return readClipboardImage()
}

// RunShell implements tui.Host for the !/!! editor modes.
func (h *tuiHost) RunShell(ctx context.Context, command string) (string, int, error) {
	shellPath, err := bash.ResolveShell(h.settings.ShellPath, runtime.GOOS, os.Getenv, exec.LookPath)
	if err != nil {
		return "", -1, err
	}
	args, scriptPath, err := bash.Invocation("", "", command)
	if err != nil {
		return "", -1, err
	}
	if scriptPath != "" {
		defer os.Remove(scriptPath)
	}
	cmd := exec.CommandContext(ctx, shellPath, args...)
	cmd.Dir = h.cwd
	out, err := cmd.CombinedOutput()
	code := 0
	if err != nil {
		var exitErr *exec.ExitError
		if ok := asExitError(err, &exitErr); ok {
			code = exitErr.ExitCode()
		} else {
			return string(out), -1, err
		}
	}
	return string(out), code, nil
}

// editCommand picks the external editor the way pi does.
func editCommand() string {
	if editor := strings.TrimSpace(os.Getenv("VISUAL")); editor != "" {
		return editor
	}
	if editor := strings.TrimSpace(os.Getenv("EDITOR")); editor != "" {
		return editor
	}
	if runtime.GOOS == "windows" {
		return "notepad"
	}
	return "nano"
}

func asExitError(err error, target **exec.ExitError) bool {
	exitErr, ok := err.(*exec.ExitError)
	if ok {
		*target = exitErr
	}
	return ok
}

// Compact implements tui.Host.
func (h *tuiHost) Compact(ctx context.Context) error {
	if h.ag == nil {
		return fmt.Errorf("%w: no active session", ErrConfig)
	}
	return h.ag.CompactNow(ctx)
}

// startup builds the resource list for the startup header.
func (h *tuiHost) startup() tui.StartupOptions {
	options := tui.StartupOptions{
		Version: version.Version,
		Cwd:     h.cwd,
	}
	if h.settings == nil {
		return options
	}
	if h.resources != nil {
		options.Trusted = h.resources.Trusted

		options.ContextFiles = prompt.InstructionFiles(h.agentDir, h.cwd, h.resources.Trusted)
		for _, skill := range h.resources.Skills {
			options.Skills = append(options.Skills, skill.Name)
		}
		for _, template := range h.resources.Templates {
			options.Prompts = append(options.Prompts, template.Name)
		}
		options.Themes = h.resources.ThemeNames()
		options.Compat = tui.CompatLine(h.resources.Compat.Extensions, h.resources.Compat.Packages)
	}
	return options
}

func customThemeNames(agentDir string) []string {
	entries, err := os.ReadDir(filepath.Join(agentDir, "themes"))
	if err != nil {
		return nil
	}
	var names []string
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		names = append(names, strings.TrimSuffix(entry.Name(), ".json"))
	}
	return names
}

// Trust implements tui.Host: it stores the decision for the current
// directory (ancestor decisions apply to children, so cwd is enough).
func (h *tuiHost) Trust(trusted bool) error {
	trust, err := config.LoadTrust(filepath.Join(h.agentDir, "trust.json"))
	if err != nil {
		return err
	}
	trust.Set(h.cwd, trusted)
	return trust.Save()
}

// Resources implements tui.Host: it re-reads settings, discovery, keybindings,
// and the theme without rebuilding the agent or session (/reload).
func (h *tuiHost) Resources() (tui.Resources, error) {
	if err := h.loadConfig(); err != nil {
		return tui.Resources{}, err
	}
	if err := h.loadResources(); err != nil {
		return tui.Resources{}, err
	}
	themeName := h.settings.Theme
	if h.themeOverride != "" {
		themeName = h.themeOverride
	}
	theme, themeWarnings := tui.LoadThemeFrom(themeName, h.resources.ThemeDirs())
	keys, err := keymap.Load(filepath.Join(h.agentDir, "keybindings.json"), runtime.GOOS)
	var keyWarnings []string
	if err != nil {
		keyWarnings = append(keyWarnings, err.Error())
		keys = keymap.New(keymap.Defaults(runtime.GOOS), nil)
	} else {
		keyWarnings = append(keyWarnings, keys.Warnings()...)
	}
	h.theme = theme
	h.keys = keys
	startup := h.startup()
	startup.Warnings = append(startup.Warnings, h.resources.Warnings...)
	startup.Warnings = append(startup.Warnings, themeWarnings...)
	startup.Warnings = append(startup.Warnings, h.mcpWarnings...)
	startup.Warnings = append(startup.Warnings, keyWarnings...)
	return tui.Resources{
		Meta:    h.meta(),
		Startup: startup,
		Keys:    keys,
		Theme:   theme,
	}, nil
}

// SkillInstructions implements tui.Host: it reads the SKILL.md body on demand.
func (h *tuiHost) SkillInstructions(name string) (string, error) {
	if h.resources == nil {
		return "", fmt.Errorf("%w: no resources loaded", ErrConfig)
	}
	for _, skill := range h.resources.Skills {
		if strings.EqualFold(skill.Name, name) {
			return pi.ReadSkillInstructions(skill.Path)
		}
	}
	return "", fmt.Errorf("%w: unknown skill %q", ErrUsage, name)
}

// MCPTools implements tui.Host: it connects to one server and lists its tools.
func (h *tuiHost) MCPTools(ctx context.Context, name string) ([]string, error) {
	servers, err := config.LoadMCP(filepath.Join(h.agentDir, "mcp.json"))
	if err != nil {
		return nil, err
	}
	server, ok := servers.Servers[name]
	if !ok {
		return nil, fmt.Errorf("%w: unknown MCP server %q", ErrUsage, name)
	}
	client, err := mcp.Dial(server, h.cwd)
	if err != nil {
		return nil, err
	}
	defer client.Close()
	if err := client.Initialize(ctx); err != nil {
		return nil, err
	}
	tools := make([]string, 0, len(client.Tools))
	for _, tool := range client.Tools {
		line := tool.Name
		if description := strings.TrimSpace(tool.Description); description != "" {
			line += " — " + strings.Join(strings.Fields(description), " ")
		}
		tools = append(tools, line)
	}
	return tools, nil
}
