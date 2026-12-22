package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/geekjam/ezpi/internal/agent"
	"github.com/geekjam/ezpi/internal/attach"
	"github.com/geekjam/ezpi/internal/config"
	ctxstore "github.com/geekjam/ezpi/internal/context"
	"github.com/geekjam/ezpi/internal/ext"
	"github.com/geekjam/ezpi/internal/headless"
	"github.com/geekjam/ezpi/internal/image"
	"github.com/geekjam/ezpi/internal/log"
	"github.com/geekjam/ezpi/internal/mcp"
	"github.com/geekjam/ezpi/internal/meter"
	"github.com/geekjam/ezpi/internal/pi"
	"github.com/geekjam/ezpi/internal/prompt"
	"github.com/geekjam/ezpi/internal/provider"
	"github.com/geekjam/ezpi/internal/provider/anthropic"
	"github.com/geekjam/ezpi/internal/provider/openai"
	"github.com/geekjam/ezpi/internal/tool"
	"github.com/geekjam/ezpi/internal/tool/bash"
)

// Environment variables ezpi injects into bash (task 042): EZPI_AGENT_DIR
// points nested runs at the same configuration root, and EZPI_NESTED marks
// the process as a child of another ezpi (the prompt drops the image hint
// there so a model cannot recurse into another ezpi forever).
const (
	envAgentDir = "EZPI_AGENT_DIR"
	envNested   = "EZPI_NESTED"
)

const runUsageText = `Usage: ezpi -p [flags] TEXT
       cat task.md | ezpi -p -

Runs one headless agent turn. Process output goes to stderr; the final
assistant summary goes to stdout.

TEXT may reference files with @path: an image becomes an image attachment
(plus a <file> block with its resize hints), a text file is inlined in a
<file name="abs"> block. Quote paths with spaces as @"my file.png".
-i PATH attaches an image without the @ syntax; it may be repeated.

Flags:
  -p, --print             run without the TUI
      --json              emit schema-1 JSON events on stdout
  -i, --image PATH        attach an image to the prompt (repeatable; -p only)
      --no-session        run in a temporary session directory removed on exit
      --no-mcp            do not connect to any MCP server
      --model MODEL       model id, or provider/model
      --provider NAME     provider from models.json
      --thinking LEVEL    off, minimal, low, medium, high, xhigh, max
      --use-theme NAME  theme for this run (system, dark, light, or a custom name)
  -c, --continue          continue the most recent session for this directory
  -r, --resume [ID]       resume a session by id or path (default: most recent)
      --fork              fork the selected session into a new session
  -h, --help              show this help
`

// runFlags are the headless flags accepted by the default command.
type runFlags struct {
	Print     bool
	JSON      bool
	Model     string
	Provider  string
	Thinking  string
	UseTheme  string
	Continue  bool
	Resume    string
	ResumeSet bool
	Fork      bool
	Images    []string
	NoSession bool
	NoMCP     bool
	Help      bool
}

func parseRunFlags(args []string) (runFlags, []string, error) {
	var flags runFlags
	var positional []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			positional = append(positional, args[i+1:]...)
			break
		}
		if arg == "-" || !strings.HasPrefix(arg, "-") {
			positional = append(positional, arg)
			continue
		}
		name, value, hasValue := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		switch name {
		case "p", "print":
			flags.Print = true
		case "json":
			flags.JSON = true
		case "c", "continue":
			flags.Continue = true
		case "fork":
			flags.Fork = true
		case "no-session":
			flags.NoSession = true
		case "no-mcp":
			flags.NoMCP = true
		case "i", "image":
			if !hasValue {
				if i+1 >= len(args) {
					return flags, nil, fmt.Errorf("%w: flag --%s needs a value", ErrUsage, name)
				}
				i++
				value = args[i]
			}
			flags.Images = append(flags.Images, value)
		case "r", "resume":
			flags.ResumeSet = true
			if !hasValue && i+1 < len(args) && looksLikeSessionRef(args[i+1]) {
				i++
				value = args[i]
				hasValue = true
			}
			if hasValue {
				flags.Resume = value
			}
		case "model", "provider", "thinking", "use-theme":
			if !hasValue {
				if i+1 >= len(args) {
					return flags, nil, fmt.Errorf("%w: flag --%s needs a value", ErrUsage, name)
				}
				i++
				value = args[i]
			}
			switch name {
			case "model":
				flags.Model = value
			case "provider":
				flags.Provider = value
			case "thinking":
				flags.Thinking = value
			case "use-theme":
				flags.UseTheme = value
			}
		case "help", "h":
			flags.Help = true
		default:
			return flags, nil, fmt.Errorf("%w: unknown flag %q; run ezpi help", ErrUsage, arg)
		}
	}
	if flags.Continue && flags.ResumeSet {
		return flags, nil, fmt.Errorf("%w: --continue and --resume are mutually exclusive", ErrUsage)
	}
	if flags.NoSession && (flags.Continue || flags.ResumeSet || flags.Fork) {
		return flags, nil, fmt.Errorf("%w: --no-session cannot be combined with -c/--resume/--fork", ErrUsage)
	}
	return flags, positional, nil
}

// looksLikeSessionRef keeps `--resume` from swallowing a prompt that follows
// the flag. Session references are paths, .jsonl files, or hex/UUID ids.
func looksLikeSessionRef(value string) bool {
	if value == "" || strings.HasPrefix(value, "-") {
		return false
	}
	if strings.HasSuffix(strings.ToLower(value), ".jsonl") || strings.ContainsAny(value, `/\\`) {
		return true
	}
	if len(value) < 8 {
		return false
	}
	for _, r := range value {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') && (r < 'A' || r > 'F') && r != '-' {
			return false
		}
	}
	return true
}

func cmdRun(ctx context.Context, g globalFlags, args []string, streams Streams) error {
	flags, positional, err := parseRunFlags(args)
	if err != nil {
		return err
	}
	if flags.Help {
		fmt.Fprint(streams.Out, runUsageText)
		return nil
	}
	if flags.JSON && !flags.Print {
		return fmt.Errorf("%w: --json requires -p/--print", ErrUsage)
	}
	// -i, --no-session and --no-mcp exist for headless runs (typically a
	// subprocess started by the model through bash); the TUI has @path and
	// clipboard paste instead.
	if !flags.Print && len(flags.Images) > 0 && !flags.Help {
		return fmt.Errorf("%w: --image requires -p/--print", ErrUsage)
	}
	if !flags.Print && flags.NoSession && !flags.Help {
		return fmt.Errorf("%w: --no-session requires -p/--print", ErrUsage)
	}
	if !flags.Print && flags.NoMCP && !flags.Help {
		return fmt.Errorf("%w: --no-mcp requires -p/--print", ErrUsage)
	}
	if !flags.Print {
		return runInteractive(ctx, g, flags, streams)
	}
	text := strings.TrimSpace(strings.Join(positional, " "))
	if text == "-" {
		data, err := io.ReadAll(streams.In)
		if err != nil {
			return fmt.Errorf("read task from stdin: %w", err)
		}
		text = strings.TrimSpace(string(data))
	}
	if text == "" && len(flags.Images) == 0 {
		return fmt.Errorf("%w: no task given; use -p TEXT or -p -", ErrUsage)
	}

	// @path tokens expand into file content and image attachments before the
	// prompt reaches the agent (task 041). A missing path is an error (exit 1)
	// and the prompt is not sent.
	attachOpts := attach.Options{Image: image.DefaultOptions()}
	if cwd, cwdErr := os.Getwd(); cwdErr == nil {
		attachOpts.Cwd = cwd
	}
	if agentDir, dirErr := resolveAgentDir(g); dirErr == nil {
		if settings, settingsErr := loadSettings(agentDir); settingsErr == nil {
			attachOpts.Image = imageOptions(settings)
		}
	}
	attached, err := attach.Parse(text, attachOpts)
	if err != nil {
		return err
	}
	if len(flags.Images) > 0 {
		// -i images are explicit attachments: their <file> blocks lead the
		// prompt and their image blocks come before any @path image (task 042).
		picked, pickErr := attach.Images(flags.Images, attachOpts)
		if pickErr != nil {
			return pickErr
		}
		if picked.Text != "" {
			if attached.Text != "" {
				attached.Text = picked.Text + "\n" + attached.Text
			} else {
				attached.Text = picked.Text
			}
		}
		attached.Images = append(picked.Images, attached.Images...)
	}
	text = attached.Text

	ag, warnings, err := buildAgent(ctx, g, flags, streams, nil)
	if err != nil {
		return err
	}
	for _, warning := range warnings {
		fmt.Fprintf(streams.Err, "warning: %s\n", warning)
	}
	defer ag.Close()
	if flags.JSON {
		return headless.JSONWithImages(ctx, ag, text, attached.Images, streams.Out)
	}
	return headless.PrintWithImages(ctx, ag, text, attached.Images, streams.Out, streams.Err)
}

// imageOptions maps settings.json's images.* onto the image processing options.
func imageOptions(settings *config.Settings) image.Options {
	opts := image.DefaultOptions()
	if settings != nil {
		opts.AutoResize = settings.Images.AutoResize
	}
	return opts
}

// buildAgent wires the configuration, provider adapter, prompt, and bash tool
// for one headless run.
func buildAgent(ctx context.Context, g globalFlags, flags runFlags, streams Streams, env *extEnv) (*agent.Agent, []string, error) {
	var warnings []string
	cwd, err := os.Getwd()
	if err != nil {
		return nil, nil, fmt.Errorf("%w: cannot determine the working directory: %v", ErrConfig, err)
	}
	agentDir, err := resolveAgentDir(g)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrConfig, err)
	}
	settings, err := loadSettings(agentDir)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrConfig, err)
	}
	models, err := config.LoadModels(filepath.Join(agentDir, "models.json"))
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrConfig, err)
	}
	auth, err := config.LoadAuth(filepath.Join(agentDir, "auth.json"))
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrConfig, err)
	}
	ezpiConfig, err := config.LoadEzpi(filepath.Join(agentDir, "ezpi.json"))
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrConfig, err)
	}
	if warning := auth.PermWarning(); warning != "" {
		fmt.Fprintf(streams.Err, "warning: %s\n", warning)
	}

	providerID, model, err := selectModel(models, settings, flags.Provider, flags.Model)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrConfig, err)
	}
	providerConfig := models.Providers[providerID]
	// modelOverrides is the topmost user layer (README §4.2): resolve it once
	// here so the agent, compaction and the meter all see the same values.
	model = providerConfig.EffectiveModel(model)
	api := providerConfig.APIFor(model)
	if !config.IsSupportedAPI(api) {
		return nil, nil, fmt.Errorf("%w: provider %q model %q uses unsupported api %q (supported: %s)",
			ErrConfig, providerID, model.ID, api, strings.Join(config.SupportedAPIs, ", "))
	}
	apiKey, err := providerKey(ctx, auth, providerConfig, api)
	if err != nil {
		return nil, nil, err
	}
	thinking, err := selectThinking(settings, providerID, model.ID, flags.Thinking)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrConfig, err)
	}
	if thinking != provider.ThinkingOff && !model.Reasoning {
		// Sending no thinking parameter is legal, but it is usually a missing
		// "reasoning": true in models.json rather than intent, so report it as a
		// warning instead of silently dropping the level (README.md §4.2).
		warnings = append(warnings, fmt.Sprintf(
			"provider %q model %q does not set \"reasoning\": true in models.json; thinking level %q is not sent",
			providerID, model.ID, thinking))
	}
	shellPath, err := bash.ResolveShell(settings.ShellPath, runtime.GOOS, os.Getenv, exec.LookPath)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrConfig, err)
	}

	// --no-session puts every session artifact (session file, context.json,
	// memory, outputs, journal) under a throwaway root removed on Close, so a
	// subprocess leaves the user's session directory and -c history alone
	// (task 042).
	var ephemeralRoot string
	var sessionRoot string
	if flags.NoSession {
		ephemeralRoot, err = os.MkdirTemp("", "ezpi-ephemeral-*")
		if err != nil {
			return nil, nil, fmt.Errorf("%w: create temporary session directory: %v", ErrConfig, err)
		}
		sessionRoot = ephemeralRoot
	} else {
		sessionRoot, err = resolveSessionDir(g, agentDir, settings)
		if err != nil {
			if ephemeralRoot != "" {
				os.RemoveAll(ephemeralRoot)
			}
			return nil, nil, fmt.Errorf("%w: %v", ErrConfig, err)
		}
	}
	targetPath, err := resolveSessionTarget(sessionRoot, cwd, flags)
	if err != nil {
		if ephemeralRoot != "" {
			os.RemoveAll(ephemeralRoot)
		}
		return nil, nil, err
	}
	var session *pi.Session
	var sessionID, sessionPath string
	resumed := false
	switch {
	case targetPath != "" && flags.Fork:
		source, err := pi.ReadSession(targetPath)
		if err != nil {
			return nil, nil, fmt.Errorf("%w: read session %s: %v", ErrConfig, targetPath, err)
		}
		newID, err := pi.NewSessionID()
		if err != nil {
			return nil, nil, fmt.Errorf("generate session id: %w", err)
		}
		forkDir := config.SessionDirForCwd(sessionRoot, cwd)
		if err := os.MkdirAll(forkDir, 0o755); err != nil {
			return nil, nil, fmt.Errorf("%w: create session directory: %v", ErrConfig, err)
		}
		forkPath := filepath.Join(forkDir, pi.SessionFileName(time.Now(), newID))
		session, err = source.Fork(forkPath, "", pi.NewSessionHeader(newID, cwd, time.Now()))
		if err != nil {
			return nil, nil, fmt.Errorf("%w: fork session %s: %v", ErrConfig, targetPath, err)
		}
		sessionID, sessionPath = newID, forkPath
		// The forked branch inherits memory pointers to the source session's
		// pages, so copy the pages into the new session's own memory dir.
		// The copy happens after the fork succeeded: a failed fork leaves no
		// orphan state behind (task 035).
		sourceHeader := source.Header()
		sourceCwd := sourceHeader.Cwd
		if sourceCwd == "" {
			sourceCwd = cwd
		}
		sourceMemory := config.MemoryDir(sessionRoot, sourceCwd, sourceHeader.ID)
		targetMemory := config.MemoryDir(sessionRoot, cwd, newID)
		if _, err := ctxstore.CopyPages(sourceMemory, targetMemory); err != nil {
			warnings = append(warnings, fmt.Sprintf("fork memory pages: %v", err))
		}
	case targetPath != "":
		session, err = pi.OpenSession(targetPath)
		if err != nil {
			return nil, nil, fmt.Errorf("%w: open session %s: %v", ErrConfig, targetPath, err)
		}
		header := session.Header()
		sessionID, sessionPath = header.ID, targetPath
		resumed = true
		if header.Cwd != "" {
			cwd = header.Cwd
		}
	default:
		newID, err := pi.NewSessionID()
		if err != nil {
			return nil, nil, fmt.Errorf("generate session id: %w", err)
		}
		sessionDir := config.SessionDirForCwd(sessionRoot, cwd)
		if err := os.MkdirAll(sessionDir, 0o755); err != nil {
			return nil, nil, fmt.Errorf("%w: create session directory: %v", ErrConfig, err)
		}
		sessionID = newID
		sessionPath = filepath.Join(sessionDir, pi.SessionFileName(time.Now(), sessionID))
		session, err = pi.CreateSession(sessionPath, pi.NewSessionHeader(sessionID, cwd, time.Now()))
		if err != nil {
			return nil, nil, fmt.Errorf("%w: create session: %v", ErrConfig, err)
		}
	}
	// Close the session handle when wiring fails after this point.
	wired := false
	var mcpManager *mcp.Manager
	defer func() {
		if !wired {
			if mcpManager != nil {
				_ = mcpManager.Close()
			}
			session.Close()
			if ephemeralRoot != "" {
				os.RemoveAll(ephemeralRoot)
			}
		}
	}()

	initialHistory, err := pi.BuildRequestContext(session)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrConfig, err)
	}
	contextPath := config.ContextPath(sessionRoot, cwd, sessionID)
	contextBackupPath := config.ContextBackupPath(sessionRoot, cwd, sessionID)
	memoryDir := config.MemoryDir(sessionRoot, cwd, sessionID)
	// A memory palace whose INDEX.md lost or gained rows (an interrupted
	// append, a hand edit) heals at startup; a memory dir that already matches
	// is left byte-for-byte alone, and a missing one is not created (task 035).
	if err := ctxstore.EnsureIndex(memoryDir); err != nil {
		warnings = append(warnings, fmt.Sprintf("memory index: %v", err))
	}
	outputsDir := config.OutputsDir(sessionRoot, cwd, sessionID)
	journal, err := log.OpenJournal(config.JournalPath(sessionRoot, cwd, sessionID))
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrConfig, err)
	}

	resources, err := loadResources(agentDir, cwd, settings)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrConfig, err)
	}
	for _, warning := range resources.Warnings {
		fmt.Fprintf(streams.Err, "warning: %s\n", warning)
	}
	if !resources.Trusted && config.HasProjectResources(resources.ProjectRoot) {
		fmt.Fprintln(streams.Err, "note: project resources (instructions, skills, prompts, themes) are not loaded because the directory is not trusted")
	}
	// --no-mcp skips mcp.json entirely: no connection attempt, no handshake
	// warnings, and no server tools offered (task 042). A nil *mcp.Manager
	// answers Servers/Tools/Close safely.
	if !flags.NoMCP {
		var mcpServers map[string]*config.MCPServer
		mcpConfig, mcpErr := config.LoadMCP(filepath.Join(agentDir, "mcp.json"))
		if mcpErr != nil {
			warnings = append(warnings, fmt.Sprintf("mcp config: %v", mcpErr))
		} else {
			mcpServers = mcpConfig.Servers
		}
		var mcpWarnings []string
		mcpManager, mcpWarnings = mcp.Connect(ctx, mcpServers, cwd, ezpiConfig.ToolOutputMaxChars)
		warnings = append(warnings, mcpWarnings...)
	}

	// Extensions run only in the interactive interface: a headless run has no
	// component presenter and no session to hook into (README.md §7.2).
	var extHost *ext.Host
	var cleanup []func() error
	if env != nil && ezpiConfig.Extensions.Enabled {
		host, extWarnings, extErr := startExtensions(ezpiConfig, env, ext.Options{
			Cwd:          cwd,
			AgentDir:     agentDir,
			Session:      sessionPath,
			Mode:         "interactive",
			HasUI:        true,
			ExtensionDir: filepath.Join(agentDir, "extensions"),
		})
		switch {
		case extErr != nil:
			warnings = append(warnings, fmt.Sprintf("extensions: %v", extErr))
		default:
			extHost = host
			warnings = append(warnings, extWarnings...)
			cleanup = append(cleanup, extHost.Close)
		}
	}

	skillsDir, projectSkillsDir := resources.SkillDirs()
	sections, err := prompt.Build(prompt.Options{
		AgentDir:         agentDir,
		Cwd:              cwd,
		MemoryDir:        memoryDir,
		Trusted:          resources.Trusted,
		Skills:           resources.SkillLines(),
		MCP:              promptMCPInfo(mcpManager.Servers()),
		Extensions:       promptExtensionLines(extHost),
		Shell:            shellPath,
		Language:         prompt.DetectLanguage(),
		SkillsDir:        skillsDir,
		ProjectSkillsDir: projectSkillsDir,
		ExecPath:         executablePath(),
		Nested:           os.Getenv(envNested) != "",
	})
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrConfig, err)
	}

	httpClient, err := httpClientFor(settings.HTTPProxy)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrConfig, err)
	}
	registry := provider.NewRegistry()
	if err := registry.Register("anthropic-messages", anthropic.New); err != nil {
		return nil, nil, err
	}
	if err := registry.Register("openai-responses", openai.NewResponses); err != nil {
		return nil, nil, err
	}
	if err := registry.Register("openai-completions", openai.NewCompletions); err != nil {
		return nil, nil, err
	}
	adapter, err := registry.Build(provider.Options{
		ID:          providerID,
		API:         api,
		BaseURL:     firstNonEmpty(model.BaseURL, providerConfig.BaseURL),
		APIKey:      apiKey,
		Headers:     providerConfig.Headers,
		AuthHeader:  providerConfig.AuthHeader,
		IdleTimeout: time.Duration(settings.HTTPIdleTimeoutMs) * time.Millisecond,
		HTTPClient:  httpClient,
	})
	if err != nil {
		return nil, nil, err
	}

	providerModel := toProviderModel(model, providerConfig)
	bashTool, err := bash.New(bash.Config{
		ShellPath:      shellPath,
		CommandPrefix:  settings.ShellCommandPrefix,
		Dir:            cwd,
		DefaultTimeout: time.Duration(ezpiConfig.BashTimeoutS) * time.Second,
		MaxOutputChars: ezpiConfig.ToolOutputMaxChars,
		Env:            toEnvPolicy(ezpiConfig.ShellEnvironmentPolicy),
		Inject:         bashEnv(sessionID, sessionPath, contextPath, providerID, model.ID, thinking, agentDir),
		OutputsDir:     outputsDir,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrConfig, err)
	}

	// Tool order is stable: bash, then extension tools, then MCP tools (the
	// model reads the prompt in this order).
	registryTools := []tool.Tool{bashTool}
	if extHost != nil {
		registryTools = append(registryTools, extHost.Tools()...)
	}
	registryTools = append(registryTools, mcpManager.Tools()...)

	warn := func(message string) {
		if env != nil && env.Notify != nil {
			env.Notify(message)
			return
		}
		fmt.Fprintf(streams.Err, "warning: %s\n", message)
	}

	// Cleanup runs in reverse order: extension hosts, then MCP connections,
	// then the throwaway --no-session root (after the session file closed).
	cleanups := append([]func() error{mcpManager.Close}, cleanup...)
	if ephemeralRoot != "" {
		root := ephemeralRoot
		cleanups = append([]func() error{func() error { return os.RemoveAll(root) }}, cleanups...)
	}

	ag, err := agent.New(agent.Options{
		Provider:       adapter,
		Tools:          tool.NewRegistry(registryTools...),
		ExtensionHooks: extensionHooks(extHost),
		Warn:           warn,
		Model:          providerModel,
		ModelLabel:     providerID + "/" + model.ID,
		Thinking:       thinking,
		System:         sections.System(),
		Session: agent.SessionInfo{
			Schema: headless.JSONSchema, ID: sessionID, Path: sessionPath, Version: 3, Resumed: resumed,
		},
		SessionFile:       session,
		SessionSections:   sectionMap(sections),
		InitialHistory:    initialHistory,
		Journal:           journal,
		ContextPath:       contextPath,
		ContextBackupPath: contextBackupPath,
		ContextInput:      model.Input,
		Images:            agent.ImageSettings{AutoResize: settings.Images.AutoResize, BlockImages: settings.Images.BlockImages},
		ContextWindow:     model.ContextWindow,
		MeterPricing:      meterPricing(providerModel.Cost, ezpiConfig.PricingPerToken),
		Compaction:        compactionConfig(settings, providerID, model.ID, model.ContextWindow),
		ArchiveDir:        outputsDir,
		MemoryDir:         memoryDir,
		Cwd:               cwd,
		Cleanup:           cleanups,
		MaxTurns:          intOrZero(ezpiConfig.MaxTurns),
		MaxCostUSD:        ezpiConfig.MaxCostUSD,
		Cost:              providerModel.Cost,
		Retry: agent.RetryPolicy{
			Enabled:    settings.Retry.Enabled,
			MaxRetries: settings.Retry.MaxRetries,
			BaseDelay:  time.Duration(settings.Retry.BaseDelayMs) * time.Millisecond,
			MaxDelay:   time.Duration(settings.Retry.MaxAgentDelayMs) * time.Millisecond,
		},
	})
	if err != nil {
		return nil, nil, err
	}
	wired = true
	return ag, warnings, nil
}

// bashEnv is the variable set injected into every bash command, after
// shell_environment_policy filtering (so the policy cannot drop it). The PI_*
// variables describe the session; EZPI_AGENT_DIR and EZPI_NESTED let an ezpi
// started from bash reuse the same configuration root and know it is a nested
// run, which drops the image hint from its prompt (task 042).
func bashEnv(sessionID, sessionPath, contextPath, providerID, modelID string, thinking provider.ThinkingLevel, agentDir string) map[string]string {
	return map[string]string{
		"PI_SESSION_ID":      sessionID,
		"PI_SESSION_FILE":    sessionPath,
		"PI_CONTEXT_FILE":    contextPath,
		"PI_PROVIDER":        providerID,
		"PI_MODEL":           modelID,
		"PI_REASONING_LEVEL": string(thinking),
		"AI_AGENT":           "ezpi",
		"EZPI_CODING_AGENT":  "true",
		envAgentDir:          agentDir,
		envNested:            "1",
	}
}

// executablePath is the absolute path of the running ezpi binary for the
// environment block. Symlinks are deliberately left alone: the model may need
// the path the user actually invoked. A failure yields "", which omits the
// line.
func executablePath() string {
	path, err := os.Executable()
	if err != nil {
		return ""
	}
	return filepath.Clean(path)
}

// promptMCPInfo maps connected MCP servers onto the prompt's tool note.
func promptMCPInfo(servers []mcp.ServerInfo) []prompt.MCPServerInfo {
	info := make([]prompt.MCPServerInfo, 0, len(servers))
	for _, server := range servers {
		info = append(info, prompt.MCPServerInfo{
			Name:   server.Name,
			Prefix: server.Prefix,
			Tools:  server.Tools,
		})
	}
	return info
}

// sectionMap names the prompt sections pi stores in the leading system
// message (session-format.md).
func sectionMap(sections *prompt.Sections) map[string]string {
	m := map[string]string{}
	if sections.Preamble != "" {
		m["preamble"] = sections.Preamble
	}
	if sections.Environment != "" {
		m["environment"] = sections.Environment
	}
	if sections.Instructions != "" {
		m["instructions"] = sections.Instructions
	}
	if sections.Skills != "" {
		m["skills"] = sections.Skills
	}
	return m
}

func selectModel(models *config.Models, settings *config.Settings, providerFlag, modelFlag string) (string, *config.Model, error) {
	providerID := providerFlag
	modelID := modelFlag
	if providerID == "" && strings.Contains(modelID, "/") {
		parts := strings.SplitN(modelID, "/", 2)
		providerID, modelID = parts[0], parts[1]
	}
	if providerID == "" {
		providerID = settings.DefaultProvider
	}
	if modelID == "" {
		modelID = settings.DefaultModel
	}
	if providerID != "" {
		configured, ok := models.Providers[providerID]
		if !ok {
			return "", nil, fmt.Errorf("provider %q is not in models.json", providerID)
		}
		if model := findModel(configured, modelID); model != nil {
			return providerID, model, nil
		}
		if modelID != "" {
			return "", nil, fmt.Errorf("model %q is not configured for provider %q", modelID, providerID)
		}
		if len(configured.Models) > 0 {
			return providerID, configured.Models[0], nil
		}
		return "", nil, fmt.Errorf("provider %q has no models", providerID)
	}
	for _, configured := range models.ProviderList() {
		if len(configured.Models) == 0 {
			continue
		}
		if modelID == "" {
			return configured.ID, configured.Models[0], nil
		}
		if model := findModel(configured, modelID); model != nil {
			return configured.ID, model, nil
		}
	}
	if modelID != "" {
		return "", nil, fmt.Errorf("model %q is not in models.json", modelID)
	}
	return "", nil, errors.New("models.json has no providers with models")
}

func findModel(provider *config.Provider, modelID string) *config.Model {
	for _, model := range provider.Models {
		if modelID == "" || model.ID == modelID {
			return model
		}
	}
	return nil
}

func selectThinking(settings *config.Settings, providerID, modelID, flag string) (provider.ThinkingLevel, error) {
	level := flag
	if level == "" {
		level = settings.ModelThinkingLevels[providerID+"/"+modelID]
	}
	if level == "" {
		level = settings.DefaultThinkingLevel
	}
	return provider.ParseThinkingLevel(level)
}

func providerKey(ctx context.Context, auth *config.Auth, p *config.Provider, api string) (string, error) {
	key, err := auth.Resolve(ctx, p.ID)
	if err == nil {
		return key, nil
	}
	if !errors.Is(err, pi.ErrNoCredentials) {
		return "", err
	}
	if p.APIKey != "" {
		if strings.HasPrefix(p.APIKey, "$") {
			if value := os.Getenv(strings.TrimPrefix(p.APIKey, "$")); value != "" {
				return value, nil
			}
		} else {
			return p.APIKey, nil
		}
	}
	for _, name := range defaultKeyEnv(api) {
		if value := os.Getenv(name); value != "" {
			return value, nil
		}
	}
	return "", fmt.Errorf("%w: provider %q has no API key; run ezpi auth set %s", pi.ErrNoCredentials, p.ID, p.ID)
}

func defaultKeyEnv(api string) []string {
	if api == "anthropic-messages" {
		return []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN"}
	}
	return []string{"OPENAI_API_KEY"}
}

func httpClientFor(proxy string) (*http.Client, error) {
	if proxy == "" {
		return nil, nil
	}
	parsed, err := url.Parse(proxy)
	if err != nil {
		return nil, fmt.Errorf("invalid httpProxy %q: %v", proxy, err)
	}
	return &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(parsed)}}, nil
}

func toEnvPolicy(policy *config.ShellEnvPolicy) bash.EnvPolicy {
	if policy == nil {
		return bash.EnvPolicy{}
	}
	return bash.EnvPolicy{
		Inherit:               policy.Inherit,
		Exclude:               policy.Exclude,
		IncludeOnly:           policy.IncludeOnly,
		Set:                   policy.Set,
		IgnoreDefaultExcludes: policy.IgnoreDefaultExcludes,
	}
}

// toProviderModel converts a resolved model for the provider adapter. The
// caller passes a model already run through Provider.EffectiveModel, so
// modelOverrides is included in model.Compat and the metadata fields.
func toProviderModel(model *config.Model, providerConfig *config.Provider) provider.Model {
	converted := provider.Model{
		ID:            model.ID,
		Name:          model.Name,
		API:           providerConfig.APIFor(model),
		BaseURL:       firstNonEmpty(model.BaseURL, providerConfig.BaseURL),
		Reasoning:     model.Reasoning,
		Input:         model.Input,
		ContextWindow: model.ContextWindow,
		MaxTokens:     model.MaxTokens,
		Compat:        convertCompat(providerConfig.Compat, model.Compat),
	}
	if model.Cost != nil {
		converted.Cost = &pi.Cost{
			Input:      model.Cost.Input,
			Output:     model.Cost.Output,
			CacheRead:  model.Cost.CacheRead,
			CacheWrite: model.Cost.CacheWrite,
		}
	}
	return converted
}

// convertCompat folds compat layers in order, later sources winning per field.
// Callers pass provider compat, then model compat (which already carries any
// modelOverrides entry).
func convertCompat(sources ...*config.Compat) provider.Compat {
	var out provider.Compat
	apply := func(source *config.Compat) {
		if source == nil {
			return
		}
		if source.SupportsStore != nil {
			out.SupportsStore = source.SupportsStore
		}
		if source.SupportsDeveloperRole != nil {
			out.SupportsDeveloperRole = source.SupportsDeveloperRole
		}
		if source.SupportsReasoningEffort != nil {
			out.SupportsReasoningEffort = source.SupportsReasoningEffort
		}
		if source.SupportsUsageInStreaming != nil {
			out.SupportsUsageInStreaming = source.SupportsUsageInStreaming
		}
		if source.SupportsFinishReason != nil {
			out.SupportsFinishReason = source.SupportsFinishReason
		}
		if source.MaxTokensField != nil {
			out.MaxTokensField = *source.MaxTokensField
		}
		if source.RequiresToolResultName != nil {
			out.RequiresToolResultName = source.RequiresToolResultName
		}
		if source.RequiresAssistantAfterToolResult != nil {
			out.RequiresAssistantAfterToolResult = source.RequiresAssistantAfterToolResult
		}
		if source.RequiresNonNullAssistantContent != nil {
			out.RequiresNonNullAssistantContent = source.RequiresNonNullAssistantContent
		}
		if source.RequiresThinkingAsText != nil {
			out.RequiresThinkingAsText = source.RequiresThinkingAsText
		}
		if source.RequiresReasoningContentOnAssistantMessages != nil {
			out.RequiresReasoningContentOnAssistantMessages = source.RequiresReasoningContentOnAssistantMessages
		}
		if source.ThinkingFormat != nil {
			out.ThinkingFormat = *source.ThinkingFormat
		}
		if source.SupportsTemperature != nil {
			out.SupportsTemperature = source.SupportsTemperature
		}
		if source.AllowEmptySignature != nil {
			out.AllowEmptySignature = source.AllowEmptySignature
		}
		if source.SupportsCacheControlOnTools != nil {
			out.SupportsCacheControlOnTools = source.SupportsCacheControlOnTools
		}
		if source.SupportsMaxOutputTokens != nil {
			out.SupportsMaxOutputTokens = source.SupportsMaxOutputTokens
		}
		if source.SupportsStrictTools != nil {
			out.SupportsStrictTools = source.SupportsStrictTools
		}
	}
	for _, source := range sources {
		apply(source)
	}
	return out
}

func newSessionID() (string, error) {
	return pi.NewSessionID()
}

func meterPricing(modelCost *pi.Cost, override *config.Pricing) meter.Pricing {
	pricing := meter.Pricing{Model: modelCost}
	if override != nil {
		const million = 1_000_000.0
		pricing.Override = &pi.Cost{
			Input:      override.Input * million,
			Output:     override.Output * million,
			CacheRead:  override.CacheRead * million,
			CacheWrite: override.CacheWrite * million,
		}
	}
	return pricing
}

func compactionConfig(settings *config.Settings, providerID, modelID string, window int) ctxstore.CompactionConfig {
	reserve := settings.Compaction.ReserveTokens
	keep := settings.Compaction.KeepRecentTokens
	if override, ok := settings.Compaction.ModelOverrides[providerID+"/"+modelID]; ok {
		if override.ReserveTokens != nil {
			reserve = *override.ReserveTokens
		}
		if override.KeepRecentTokens != nil {
			keep = *override.KeepRecentTokens
		}
	}
	return ctxstore.CompactionConfig{
		Enabled:          settings.Compaction.Enabled,
		ReserveTokens:    reserve,
		KeepRecentTokens: keep,
		ContextWindow:    window,
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func intOrZero(value *int) int {
	if value == nil {
		return 0
	}
	return *value
}
