package cli

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/cnjam/ezpi/internal/config"
)

// protocolPreset is one protocol the setup wizard and ezpi models add offer.
// Path is the request path the provider adapter appends to baseUrl, which is
// what normalizeBaseURL and ezpi doctor reason about.
type protocolPreset struct {
	Name       string
	API        string
	DefaultURL string
	Path       string
	KeyEnv     string
}

var protocolPresets = []protocolPreset{
	{
		Name:       "Anthropic messages",
		API:        "anthropic-messages",
		DefaultURL: "https://api.anthropic.com",
		Path:       "/v1/messages",
		KeyEnv:     "ANTHROPIC_API_KEY",
	},
	{
		Name:       "OpenAI Chat Completions",
		API:        "openai-completions",
		DefaultURL: "https://api.openai.com",
		Path:       "/v1/chat/completions",
		KeyEnv:     "OPENAI_API_KEY",
	},
	{
		Name:       "OpenAI Responses",
		API:        "openai-responses",
		DefaultURL: "https://api.openai.com",
		Path:       "/v1/responses",
		KeyEnv:     "OPENAI_API_KEY",
	},
}

// resolveProtocol maps a user-facing protocol name or a models.json api value
// to its preset.
func resolveProtocol(name string) (protocolPreset, error) {
	key := strings.ToLower(strings.TrimSpace(name))
	for _, preset := range protocolPresets {
		if key == preset.API || key == protocolKey(preset) {
			return preset, nil
		}
	}
	return protocolPreset{}, fmt.Errorf("%w: unknown protocol %q (use %s)", ErrUsage, name, protocolKeys())
}

// protocolKey is the short menu name of a preset (anthropic, openai-chat,
// openai-responses).
func protocolKey(preset protocolPreset) string {
	switch preset.API {
	case "anthropic-messages":
		return "anthropic"
	case "openai-completions":
		return "openai-chat"
	case "openai-responses":
		return "openai-responses"
	}
	return preset.API
}

func protocolKeys() string {
	keys := make([]string, 0, len(protocolPresets))
	for _, preset := range protocolPresets {
		keys = append(keys, protocolKey(preset))
	}
	return strings.Join(keys, ", ")
}

// protocolPath returns the request path an adapter appends for api, or "" when
// the api is not one of the supported protocols.
func protocolPath(api string) string {
	for _, preset := range protocolPresets {
		if preset.API == api {
			return preset.Path
		}
	}
	return ""
}

// normalizeBaseURL cleans a user-supplied base URL for the preset's protocol.
// The adapters append preset.Path themselves, so a trailing "/v1" or a full
// endpoint path would produce "/v1/v1/...". It returns the stored URL and a
// note for every change.
func normalizeBaseURL(preset protocolPreset, raw string) (string, []string) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return preset.DefaultURL, nil
	}
	var notes []string
	for strings.HasSuffix(value, "/") {
		value = strings.TrimSuffix(value, "/")
	}
	switch {
	case preset.Path != "" && strings.HasSuffix(value, preset.Path):
		trimmed := strings.TrimSuffix(value, preset.Path)
		notes = append(notes, fmt.Sprintf("%s appends %s; dropped the trailing endpoint path -> %s", preset.API, preset.Path, trimmed))
		value = trimmed
	case strings.HasSuffix(value, "/v1"):
		trimmed := strings.TrimSuffix(value, "/v1")
		notes = append(notes, fmt.Sprintf("%s appends %s; dropped the trailing /v1 -> %s", preset.API, preset.Path, trimmed))
		value = trimmed
	}
	if value == "" {
		return preset.DefaultURL, notes
	}
	return value, notes
}

// deriveProviderID suggests a provider key from the base URL host: the first
// meaningful DNS label ("aihub.1zz.one" -> "aihub", "api.anthropic.com" ->
// "anthropic"), "local" for IP addresses and localhost, "custom" otherwise.
func deriveProviderID(rawURL string) string {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Host == "" {
		return "custom"
	}
	host := parsed.Hostname()
	if host == "" {
		return "custom"
	}
	if host == "localhost" || net.ParseIP(host) != nil {
		return "local"
	}
	labels := strings.Split(host, ".")
	if len(labels) > 1 && (labels[0] == "api" || labels[0] == "www") {
		labels = labels[1:]
	}
	id := sanitizeID(labels[0])
	if id == "" {
		return "custom"
	}
	return id
}

// sanitizeID keeps only the characters a provider key can safely use.
func sanitizeID(value string) string {
	var b strings.Builder
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		}
	}
	return b.String()
}

// providerSpec is one provider configuration the setup flow writes.
type providerSpec struct {
	Protocol      protocolPreset
	ProviderID    string
	BaseURL       string
	APIKey        string
	ModelIDs      []string
	Reasoning     bool
	ReplaceModels bool
	SetDefault    bool
	DryRun        bool
}

// applyProviderSpec writes the provider into models.json, its API key into
// auth.json (0600) and, when requested, the default provider/model into
// settings.json. It returns the lines the caller prints.
func applyProviderSpec(agentDir string, spec providerSpec) ([]string, error) {
	if spec.ProviderID == "" {
		return nil, fmt.Errorf("%w: provider id must not be empty", ErrUsage)
	}
	if len(spec.ModelIDs) == 0 {
		return nil, fmt.Errorf("%w: at least one model id is required", ErrUsage)
	}
	modelsPath := filepath.Join(agentDir, "models.json")
	authPath := filepath.Join(agentDir, "auth.json")
	settingsPath := filepath.Join(agentDir, "settings.json")

	var report []string
	models, err := config.LoadModelsForWrite(modelsPath)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrConfig, err)
	}
	notes, err := models.UpsertProvider(spec.ProviderID, spec.Protocol.API, spec.BaseURL, spec.ModelIDs, spec.ReplaceModels, spec.Reasoning)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrConfig, err)
	}
	report = append(report, notes...)
	if spec.DryRun {
		report = append(report, fmt.Sprintf("would write %s (provider %q, api %s, models %s)",
			modelsPath, spec.ProviderID, spec.Protocol.API, strings.Join(spec.ModelIDs, ", ")))
	} else {
		if err := models.Save(); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrConfig, err)
		}
		report = append(report, "wrote "+modelsPath)
	}

	if spec.APIKey != "" {
		auth, err := config.LoadAuth(authPath)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrConfig, err)
		}
		if err := auth.Set(spec.ProviderID, spec.APIKey); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrConfig, err)
		}
		if spec.DryRun {
			report = append(report, "would write "+authPath)
		} else {
			if err := auth.Save(); err != nil {
				return nil, fmt.Errorf("%w: %v", ErrConfig, err)
			}
			report = append(report, "wrote "+authPath)
		}
	} else {
		report = append(report, fmt.Sprintf("note: no API key stored; set $%s or run ezpi auth set %s",
			spec.Protocol.KeyEnv, spec.ProviderID))
	}

	if spec.SetDefault {
		settings, err := config.LoadSettings(settingsPath)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrConfig, err)
		}
		settings.Set("defaultProvider", spec.ProviderID)
		settings.Set("defaultModel", spec.ModelIDs[0])
		if spec.DryRun {
			report = append(report, "would write "+settingsPath)
		} else {
			if err := settings.Save(); err != nil {
				return nil, fmt.Errorf("%w: %v", ErrConfig, err)
			}
			report = append(report, "wrote "+settingsPath)
		}
	}
	return report, nil
}

// stringListFlag collects a repeatable string flag; each value may also be a
// comma-separated list.
type stringListFlag []string

// String implements flag.Value.
func (f *stringListFlag) String() string { return strings.Join(*f, ",") }

// Set implements flag.Value.
func (f *stringListFlag) Set(value string) error {
	for _, item := range strings.Split(value, ",") {
		if item = strings.TrimSpace(item); item != "" {
			*f = append(*f, item)
		}
	}
	return nil
}

func printModelsAddUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: ezpi models add --protocol P [flags]

Add or update one provider in models.json, store its API key in auth.json and
set it as the default model. Existing providers keep their other settings.

Flags:
      --protocol P       anthropic | openai-chat | openai-responses
                         (also anthropic-messages | openai-completions)
      --provider ID      provider key in models.json (default: from the base URL)
      --base-url URL     API base URL (default: the protocol's public endpoint)
      --model ID         model id, repeatable (comma-separated allowed)
      --api-key KEY      store KEY in auth.json (prefer --api-key-stdin)
      --api-key-stdin    read the API key from stdin instead
      --replace          replace the provider's models instead of appending
      --no-default       do not set the provider/model as the default
      --no-reasoning     do not mark new model entries reasoning: true
      --dry-run          print the change without writing anything
  -h, --help             show this help
`)
}

// cmdModelsAdd implements ezpi models add.
func cmdModelsAdd(g globalFlags, args []string, s Streams) error {
	fs := flag.NewFlagSet("models add", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	var (
		protocol   string
		provider   string
		baseURL    string
		apiKey     string
		apiKeyIn   bool
		replace    bool
		noDefault  bool
		dryRun     bool
		noReason   bool
		help       bool
		modelFlags stringListFlag
	)
	fs.StringVar(&protocol, "protocol", "", "anthropic | openai-chat | openai-responses")
	fs.StringVar(&provider, "provider", "", "provider key in models.json")
	fs.StringVar(&baseURL, "base-url", "", "API base URL")
	fs.Var(&modelFlags, "model", "model id (repeatable)")
	fs.StringVar(&apiKey, "api-key", "", "API key to store in auth.json")
	fs.BoolVar(&apiKeyIn, "api-key-stdin", false, "read the API key from stdin")
	fs.BoolVar(&replace, "replace", false, "replace the provider's models")
	fs.BoolVar(&noDefault, "no-default", false, "do not set the default model")
	fs.BoolVar(&noReason, "no-reasoning", false, "do not mark new model entries reasoning: true")
	fs.BoolVar(&dryRun, "dry-run", false, "print the change without writing")
	addHelpFlags(fs, &help)
	g.register(fs)
	ok, err := parseCommand(fs, args, &help, printModelsAddUsage, s.Out)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("%w: unexpected argument %q", ErrUsage, fs.Arg(0))
	}
	if protocol == "" {
		return fmt.Errorf("%w: --protocol is required (use %s)", ErrUsage, protocolKeys())
	}
	preset, err := resolveProtocol(protocol)
	if err != nil {
		return err
	}
	if len(modelFlags) == 0 {
		return fmt.Errorf("%w: at least one --model is required", ErrUsage)
	}
	if apiKey != "" && apiKeyIn {
		return fmt.Errorf("%w: use either --api-key or --api-key-stdin", ErrUsage)
	}
	if apiKey != "" {
		fmt.Fprintln(s.Err, "warning: --api-key is visible in the process list and shell history; prefer --api-key-stdin or ezpi auth set")
	}
	if apiKeyIn {
		line, readErr := bufio.NewReader(s.In).ReadString('\n')
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return readErr
		}
		apiKey = strings.TrimSpace(line)
		if apiKey == "" {
			return fmt.Errorf("%w: --api-key-stdin read an empty key", ErrUsage)
		}
	}
	normalized, notes := normalizeBaseURL(preset, baseURL)
	for _, note := range notes {
		fmt.Fprintln(s.Out, "note: "+note)
	}
	if provider == "" {
		provider = deriveProviderID(normalized)
	}
	agentDir, err := resolveAgentDir(g)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrConfig, err)
	}
	spec := providerSpec{
		Protocol:      preset,
		ProviderID:    provider,
		BaseURL:       normalized,
		APIKey:        apiKey,
		ModelIDs:      modelFlags,
		Reasoning:     !noReason,
		ReplaceModels: replace,
		SetDefault:    !noDefault,
		DryRun:        dryRun,
	}
	report, err := applyProviderSpec(agentDir, spec)
	if err != nil {
		return err
	}
	for _, line := range report {
		fmt.Fprintln(s.Out, line)
	}
	fmt.Fprintln(s.Out, "next: ezpi doctor")
	return nil
}

func printSetupUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: ezpi setup

Interactive one-step model setup: choose the protocol (Anthropic messages,
OpenAI Chat Completions, OpenAI Responses), the base URL, the provider id, the
model ids and the API key, then write models.json, auth.json and settings.json.

Needs an interactive terminal. Scripts and CI should use ezpi models add.
`)
}

// cmdSetup implements ezpi setup.
func cmdSetup(g globalFlags, args []string, s Streams) error {
	fs := flag.NewFlagSet("setup", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	var help bool
	addHelpFlags(fs, &help)
	g.register(fs)
	ok, err := parseCommand(fs, args, &help, printSetupUsage, s.Out)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("%w: unexpected argument %q", ErrUsage, fs.Arg(0))
	}
	if f, ok := s.In.(*os.File); !ok || !isTerminal(f) {
		return fmt.Errorf("%w: ezpi setup needs an interactive terminal; use ezpi models add for scripts", ErrUsage)
	}
	agentDir, err := resolveAgentDir(g)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrConfig, err)
	}
	spec, confirmed, err := runSetupWizard(s.In, s.Out, agentDir)
	if err != nil {
		return err
	}
	if !confirmed {
		fmt.Fprintln(s.Out, "aborted; nothing written")
		return nil
	}
	report, err := applyProviderSpec(agentDir, spec)
	if err != nil {
		return err
	}
	for _, line := range report {
		fmt.Fprintln(s.Out, line)
	}
	fmt.Fprintln(s.Out, "next: ezpi doctor")
	return nil
}

// setupPrompter reads wizard answers from one shared buffered reader so piped
// input works, and hides secrets when the input is a terminal.
type setupPrompter struct {
	br   *bufio.Reader
	file *os.File
	out  io.Writer
}

func newSetupPrompter(in io.Reader, out io.Writer) *setupPrompter {
	p := &setupPrompter{br: bufio.NewReader(in), out: out}
	if f, ok := in.(*os.File); ok && isTerminal(f) {
		p.file = f
	}
	return p
}

// ask prints prompt and returns the trimmed answer, or def for an empty line.
func (p *setupPrompter) ask(prompt, def string) (string, error) {
	fmt.Fprint(p.out, prompt)
	line, err := p.br.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	if line == "" && err != nil {
		return "", errors.New("setup aborted: no input")
	}
	answer := strings.TrimSpace(line)
	if answer == "" {
		return def, nil
	}
	return answer, nil
}

// secret reads an API key; an empty answer is allowed (the key is skipped).
func (p *setupPrompter) secret(prompt string) (string, error) {
	fmt.Fprint(p.out, prompt)
	if p.file != nil {
		raw, err := readPassword(p.file)
		fmt.Fprintln(p.out)
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(raw)), nil
	}
	line, err := p.br.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

// confirm asks a yes/no question; an empty line takes def.
func (p *setupPrompter) confirm(prompt string, def bool) (bool, error) {
	answer, err := p.ask(prompt, "")
	if err != nil {
		return false, err
	}
	switch strings.ToLower(answer) {
	case "":
		return def, nil
	case "y", "yes":
		return true, nil
	case "n", "no":
		return false, nil
	}
	return false, fmt.Errorf("%w: expected y or n, got %q", ErrUsage, answer)
}

// runSetupWizard asks the setup questions and returns the spec plus whether
// the user confirmed writing it. It only depends on io.Reader and io.Writer so
// tests can drive it with scripted input.
func runSetupWizard(in io.Reader, out io.Writer, agentDir string) (providerSpec, bool, error) {
	p := newSetupPrompter(in, out)

	fmt.Fprintln(out, "Select the model protocol:")
	for i, preset := range protocolPresets {
		fmt.Fprintf(out, "  %d. %s (%s)\n", i+1, preset.Name, preset.API)
	}
	choice, err := p.ask("protocol [1]: ", "1")
	if err != nil {
		return providerSpec{}, false, err
	}
	preset, err := resolveProtocolChoice(choice)
	if err != nil {
		return providerSpec{}, false, err
	}

	baseAnswer, err := p.ask(fmt.Sprintf("base URL [%s]: ", preset.DefaultURL), "")
	if err != nil {
		return providerSpec{}, false, err
	}
	baseURL, notes := normalizeBaseURL(preset, baseAnswer)
	for _, note := range notes {
		fmt.Fprintln(out, "note: "+note)
	}

	defaultID := deriveProviderID(baseURL)
	providerID, err := p.ask(fmt.Sprintf("provider id [%s]: ", defaultID), defaultID)
	if err != nil {
		return providerSpec{}, false, err
	}

	replace := false
	existing := false
	if models, loadErr := config.LoadModelsForWrite(filepath.Join(agentDir, "models.json")); loadErr == nil {
		existing = models.Providers[providerID] != nil
	}
	if existing {
		fmt.Fprintf(out, "provider %q already exists in models.json\n", providerID)
		choice, err := p.ask("  (1) replace its models  (2) append model ids [2]: ", "2")
		if err != nil {
			return providerSpec{}, false, err
		}
		switch choice {
		case "1", "replace":
			replace = true
		case "2", "append":
		default:
			return providerSpec{}, false, fmt.Errorf("%w: expected 1 or 2, got %q", ErrUsage, choice)
		}
	}

	var modelIDs []string
	for {
		answer, err := p.ask("model id (empty to finish): ", "")
		if err != nil {
			return providerSpec{}, false, err
		}
		if answer == "" {
			break
		}
		for _, item := range strings.FieldsFunc(answer, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' }) {
			if item != "" {
				modelIDs = append(modelIDs, item)
			}
		}
	}
	if len(modelIDs) == 0 {
		return providerSpec{}, false, fmt.Errorf("%w: at least one model id is required", ErrUsage)
	}

	apiKey, err := p.secret(fmt.Sprintf("API key for %q (hidden, empty to skip): ", providerID))
	if err != nil {
		return providerSpec{}, false, err
	}

	setDefault, err := p.confirm("set as the default model? [Y/n]: ", true)
	if err != nil {
		return providerSpec{}, false, err
	}

	keyLine := "skipped (set $" + preset.KeyEnv + " or run ezpi auth set " + providerID + ")"
	if apiKey != "" {
		keyLine = "stored in auth.json"
	}
	defaultLine := "no"
	if setDefault {
		defaultLine = providerID + "/" + modelIDs[0]
	}
	fmt.Fprintln(out)
	fmt.Fprintf(out, "  provider  %s\n", providerID)
	fmt.Fprintf(out, "  protocol  %s\n", preset.API)
	fmt.Fprintf(out, "  base URL  %s\n", baseURL)
	fmt.Fprintf(out, "  models    %s (reasoning: true)\n", strings.Join(modelIDs, ", "))
	fmt.Fprintf(out, "  api key   %s\n", keyLine)
	fmt.Fprintf(out, "  default   %s\n", defaultLine)

	confirmed, err := p.confirm("write these files? [Y/n]: ", true)
	if err != nil {
		return providerSpec{}, false, err
	}
	spec := providerSpec{
		Protocol:      preset,
		ProviderID:    providerID,
		BaseURL:       baseURL,
		APIKey:        apiKey,
		ModelIDs:      modelIDs,
		Reasoning:     true,
		ReplaceModels: replace,
		SetDefault:    setDefault,
	}
	return spec, confirmed, nil
}

// resolveProtocolChoice accepts a menu number ("1") as well as a protocol key
// or api name.
func resolveProtocolChoice(choice string) (protocolPreset, error) {
	trimmed := strings.TrimSpace(choice)
	if len(trimmed) == 1 && trimmed[0] >= '1' && trimmed[0] <= '9' {
		index := int(trimmed[0] - '1')
		if index < len(protocolPresets) {
			return protocolPresets[index], nil
		}
	}
	return resolveProtocol(trimmed)
}
