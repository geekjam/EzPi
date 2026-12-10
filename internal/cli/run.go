package cli

import (
	"context"
	"crypto/rand"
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

	"github.com/cnjam/ezpi/internal/agent"
	"github.com/cnjam/ezpi/internal/config"
	"github.com/cnjam/ezpi/internal/headless"
	"github.com/cnjam/ezpi/internal/pi"
	"github.com/cnjam/ezpi/internal/prompt"
	"github.com/cnjam/ezpi/internal/provider"
	"github.com/cnjam/ezpi/internal/provider/anthropic"
	"github.com/cnjam/ezpi/internal/provider/openai"
	"github.com/cnjam/ezpi/internal/tool"
	"github.com/cnjam/ezpi/internal/tool/bash"
)

const runUsageText = `Usage: ezpi -p [flags] TEXT
       cat task.md | ezpi -p -

Runs one headless agent turn. Process output goes to stderr; the final
assistant summary goes to stdout.

Flags:
  -p, --print             run without the TUI
      --json              emit schema-1 JSON events on stdout
      --model MODEL       model id, or provider/model
      --provider NAME     provider from models.json
      --thinking LEVEL    off, minimal, low, medium, high, xhigh, max
  -h, --help              show this help
`

// runFlags are the headless flags accepted by the default command.
type runFlags struct {
	Print    bool
	JSON     bool
	Model    string
	Provider string
	Thinking string
	Help     bool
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
		case "model", "provider", "thinking":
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
			}
		case "help", "h":
			flags.Help = true
		default:
			return flags, nil, fmt.Errorf("%w: unknown flag %q; run ezpi help", ErrUsage, arg)
		}
	}
	return flags, positional, nil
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
	if !flags.Print {
		// The interactive TUI arrives with task 005.
		return fmt.Errorf("%w: the TUI arrives with milestone M3; use -p TEXT for a headless run", ErrNotImplemented)
	}
	text := strings.TrimSpace(strings.Join(positional, " "))
	if text == "-" {
		data, err := io.ReadAll(streams.In)
		if err != nil {
			return fmt.Errorf("read task from stdin: %w", err)
		}
		text = strings.TrimSpace(string(data))
	}
	if text == "" {
		return fmt.Errorf("%w: no task given; use -p TEXT or -p -", ErrUsage)
	}

	ag, err := buildAgent(ctx, g, flags, streams)
	if err != nil {
		return err
	}
	if flags.JSON {
		return headless.JSON(ctx, ag, text, streams.Out)
	}
	return headless.Print(ctx, ag, text, streams.Out, streams.Err)
}

// buildAgent wires the configuration, provider adapter, prompt, and bash tool
// for one headless run.
func buildAgent(ctx context.Context, g globalFlags, flags runFlags, streams Streams) (*agent.Agent, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return nil, fmt.Errorf("%w: cannot determine the working directory: %v", ErrConfig, err)
	}
	agentDir, err := resolveAgentDir(g)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrConfig, err)
	}
	settings, err := loadSettings(agentDir)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrConfig, err)
	}
	models, err := config.LoadModels(filepath.Join(agentDir, "models.json"))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrConfig, err)
	}
	auth, err := config.LoadAuth(filepath.Join(agentDir, "auth.json"))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrConfig, err)
	}
	ezpiConfig, err := config.LoadEzpi(filepath.Join(agentDir, "ezpi.json"))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrConfig, err)
	}
	if warning := auth.PermWarning(); warning != "" {
		fmt.Fprintf(streams.Err, "warning: %s\n", warning)
	}

	providerID, model, err := selectModel(models, settings, flags.Provider, flags.Model)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrConfig, err)
	}
	providerConfig := models.Providers[providerID]
	api := providerConfig.APIFor(model)
	if !config.IsSupportedAPI(api) {
		return nil, fmt.Errorf("%w: provider %q model %q uses unsupported api %q (supported: %s)",
			ErrConfig, providerID, model.ID, api, strings.Join(config.SupportedAPIs, ", "))
	}
	apiKey, err := providerKey(ctx, auth, providerConfig, api)
	if err != nil {
		return nil, err
	}
	thinking, err := selectThinking(settings, providerID, model.ID, flags.Thinking)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrConfig, err)
	}
	shellPath, err := bash.ResolveShell(settings.ShellPath, runtime.GOOS, os.Getenv, exec.LookPath)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrConfig, err)
	}

	sessionID, err := newSessionID()
	if err != nil {
		return nil, fmt.Errorf("generate session id: %w", err)
	}
	sessionRoot, err := resolveSessionDir(g, agentDir, settings)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrConfig, err)
	}
	sessionDir := config.SessionDirForCwd(sessionRoot, cwd)
	if err := os.MkdirAll(sessionDir, 0o755); err != nil {
		return nil, fmt.Errorf("%w: create session directory: %v", ErrConfig, err)
	}
	sessionPath := filepath.Join(sessionDir, sessionFileName(time.Now(), sessionID))
	contextPath := filepath.Join(agentDir, "ezpi", "sessions", sessionID, "context.json")

	sections, err := prompt.Build(prompt.Options{
		AgentDir:    agentDir,
		Cwd:         cwd,
		ContextPath: contextPath,
		Trusted:     false,
		Shell:       shellPath,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrConfig, err)
	}
	if len(prompt.InstructionFiles(agentDir, cwd, true)) > len(prompt.InstructionFiles(agentDir, cwd, false)) {
		fmt.Fprintln(streams.Err, "note: project instruction files are not loaded in non-interactive mode (directory is not trusted)")
	}

	httpClient, err := httpClientFor(settings.HTTPProxy)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrConfig, err)
	}
	registry := provider.NewRegistry()
	if err := registry.Register("anthropic-messages", anthropic.New); err != nil {
		return nil, err
	}
	if err := registry.Register("openai-responses", openai.NewResponses); err != nil {
		return nil, err
	}
	if err := registry.Register("openai-completions", openai.NewCompletions); err != nil {
		return nil, err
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
		return nil, err
	}

	providerModel := toProviderModel(model, providerConfig)
	bashTool, err := bash.New(bash.Config{
		ShellPath:      shellPath,
		CommandPrefix:  settings.ShellCommandPrefix,
		Dir:            cwd,
		DefaultTimeout: time.Duration(ezpiConfig.BashTimeoutS) * time.Second,
		MaxOutputChars: ezpiConfig.ToolOutputMaxChars,
		Env:            toEnvPolicy(ezpiConfig.ShellEnvironmentPolicy),
		Inject: map[string]string{
			"PI_SESSION_ID":      sessionID,
			"PI_SESSION_FILE":    sessionPath,
			"PI_PROVIDER":        providerID,
			"PI_MODEL":           model.ID,
			"PI_REASONING_LEVEL": string(thinking),
			"AI_AGENT":           "ezpi",
			"EZPI_CODING_AGENT":  "true",
		},
		OutputsDir: filepath.Join(agentDir, "ezpi", "sessions", sessionID, "outputs"),
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrConfig, err)
	}

	return agent.New(agent.Options{
		Provider:   adapter,
		Tools:      tool.NewRegistry(bashTool),
		Model:      providerModel,
		ModelLabel: providerID + "/" + model.ID,
		Thinking:   thinking,
		System:     sections.System(),
		Session: agent.SessionInfo{
			Schema: headless.JSONSchema, ID: sessionID, Path: sessionPath, Version: 3,
		},
		Cwd:        cwd,
		MaxTurns:   intOrZero(ezpiConfig.MaxTurns),
		MaxCostUSD: ezpiConfig.MaxCostUSD,
		Cost:       providerModel.Cost,
		Retry: agent.RetryPolicy{
			Enabled:    settings.Retry.Enabled,
			MaxRetries: settings.Retry.MaxRetries,
			BaseDelay:  time.Duration(settings.Retry.BaseDelayMs) * time.Millisecond,
			MaxDelay:   time.Duration(settings.Retry.MaxAgentDelayMs) * time.Millisecond,
		},
	})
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

func convertCompat(providerCompat, modelCompat *config.Compat) provider.Compat {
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
	apply(providerCompat)
	apply(modelCompat)
	return out
}

func newSessionID() (string, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	// UUIDv7: 48-bit millisecond timestamp, then random. Time-ordered ids keep
	// pi's session listings readable.
	millis := uint64(time.Now().UnixMilli())
	id[0] = byte(millis >> 40)
	id[1] = byte(millis >> 32)
	id[2] = byte(millis >> 24)
	id[3] = byte(millis >> 16)
	id[4] = byte(millis >> 8)
	id[5] = byte(millis)
	id[6] = (id[6] & 0x0f) | 0x70
	id[8] = (id[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[0:4], id[4:6], id[6:8], id[8:10], id[10:16]), nil
}

func sessionFileName(now time.Time, sessionID string) string {
	timestamp := now.UTC().Format("2006-01-02T15-04-05-000Z")
	return timestamp + "_" + sessionID + ".jsonl"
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
