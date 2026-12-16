package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"github.com/geekjam/ezpi/internal/pi"
)

// SupportedAPIs lists the provider APIs ezpi implements (Standards.md §5.3).
var SupportedAPIs = []string{
	"anthropic-messages",
	"openai-responses",
	"openai-completions",
}

// IsSupportedAPI reports whether api is one of SupportedAPIs.
func IsSupportedAPI(api string) bool {
	for _, supported := range SupportedAPIs {
		if api == supported {
			return true
		}
	}
	return false
}

func supportedAPIList() string {
	return strings.Join(SupportedAPIs, ", ")
}

// Defaults for models.json entries that omit a value. The 385k window pairs
// with the compaction token defaults and the maxTokens output budget
// (README.md §4.2).
const (
	defaultContextWindow = 385000
	defaultMaxTokens     = 65536
)

// DefaultContextWindow is the window a models.json entry without contextWindow
// is read as. Callers that describe the fallback (ezpi setup's confirmation
// block) use it instead of repeating the number (README.md §4.2).
const DefaultContextWindow = defaultContextWindow

// DefaultMaxTokens is the output budget a models.json entry without maxTokens
// is read as. Callers that describe the fallback (ezpi setup's confirmation
// block) use it instead of repeating the number (README.md §4.2).
const DefaultMaxTokens = defaultMaxTokens

// Models is the parsed models.json. ezpi only writes this file from the
// explicit configuration commands (ezpi setup, ezpi models add); the agent and
// every other command treat it as read-only (Standards.md §3.3).
type Models struct {
	path      string
	raw       map[string]any
	Providers map[string]*Provider
	issues    []Issue
}

// Issue is one configuration problem found while parsing models.json. Errors
// block loading; warnings are reported by ezpi doctor and otherwise ignored.
type Issue struct {
	Provider string
	Model    string
	Warning  bool
	Message  string
	Err      error
}

// Error implements error.
func (i Issue) Error() string { return i.Message }

// Unwrap exposes the sentinel error wrapped by the issue, if any.
func (i Issue) Unwrap() error { return i.Err }

// Provider is one entry under "providers" in models.json.
type Provider struct {
	ID             string
	Name           string
	BaseURL        string
	API            string
	APIKey         string
	Headers        map[string]string
	AuthHeader     bool
	Compat         *Compat
	Models         []*Model
	ModelOverrides map[string]*ModelOverride
}

// Model is one entry under a provider's "models" array.
type Model struct {
	ID            string
	Name          string
	API           string
	BaseURL       string
	Reasoning     bool
	Input         []string
	ContextWindow int
	MaxTokens     int
	Cost          *Cost
	Compat        *Compat
}

// ModelOverride is one entry under a provider's "modelOverrides" object.
// Pointer fields distinguish "not set" from an explicit zero value.
type ModelOverride struct {
	Name          *string
	Reasoning     *bool
	Input         []string
	ContextWindow *int
	MaxTokens     *int
	Cost          *Cost
	Compat        *Compat
}

// Cost holds model pricing in USD per million tokens.
type Cost struct {
	Input      float64
	Output     float64
	CacheRead  float64
	CacheWrite float64
	Tiers      []CostTier
}

// CostTier is request-wide pricing above a token threshold.
type CostTier struct {
	InputTokensAbove float64
	Input            float64
	Output           float64
	CacheRead        float64
	CacheWrite       float64
}

// Compat holds the compatibility overrides ezpi implements (Standards.md §5.3).
type Compat struct {
	SupportsStore                               *bool
	SupportsDeveloperRole                       *bool
	SupportsReasoningEffort                     *bool
	SupportsUsageInStreaming                    *bool
	SupportsFinishReason                        *bool
	MaxTokensField                              *string
	RequiresToolResultName                      *bool
	RequiresAssistantAfterToolResult            *bool
	RequiresNonNullAssistantContent             *bool
	RequiresToolsWithToolHistory                *bool
	RequiresThinkingAsText                      *bool
	RequiresReasoningContentOnAssistantMessages *bool
	ThinkingFormat                              *string
	SupportsTemperature                         *bool
	ForceAdaptiveThinking                       *bool
	AllowEmptySignature                         *bool
	SupportsCacheControlOnTools                 *bool
	SupportsEagerToolInputStreaming             *bool
	SupportsLongCacheRetention                  *bool
	SupportsMaxOutputTokens                     *bool
	SupportsStrictMode                          *bool
	SupportsStrictTools                         *bool
	CacheControlFormat                          *string
	PromptCacheKeyMode                          *string
	SendSessionAffinityHeaders                  *bool
	SessionAffinityFormat                       *string
}

// implementedCompatFields are the compat keys ezpi parses today. Anything else
// is reported as a warning so users know it is ignored.
var implementedCompatFields = map[string]bool{
	"supportsStore":                               true,
	"supportsDeveloperRole":                       true,
	"supportsReasoningEffort":                     true,
	"supportsUsageInStreaming":                    true,
	"supportsFinishReason":                        true,
	"maxTokensField":                              true,
	"requiresToolResultName":                      true,
	"requiresAssistantAfterToolResult":            true,
	"requiresNonNullAssistantContent":             true,
	"requiresToolsWithToolHistory":                true,
	"requiresThinkingAsText":                      true,
	"requiresReasoningContentOnAssistantMessages": true,
	"thinkingFormat":                              true,
	"supportsTemperature":                         true,
	"forceAdaptiveThinking":                       true,
	"allowEmptySignature":                         true,
	"supportsCacheControlOnTools":                 true,
	"supportsEagerToolInputStreaming":             true,
	"supportsLongCacheRetention":                  true,
	"supportsMaxOutputTokens":                     true,
	"supportsStrictMode":                          true,
	"supportsStrictTools":                         true,
	"cacheControlFormat":                          true,
	"promptCacheKeyMode":                          true,
	"sendSessionAffinityHeaders":                  true,
	"sessionAffinityFormat":                       true,
}

// LoadModels reads models.json and fails on the first configuration error,
// which is what commands like ezpi models need. ezpi doctor uses
// LoadModelsLenient to report every issue at once.
func LoadModels(path string) (*Models, error) {
	models, issues, err := LoadModelsLenient(path)
	if err != nil {
		return nil, err
	}
	for _, issue := range issues {
		if !issue.Warning {
			return nil, issue
		}
	}
	return models, nil
}

// LoadModelsLenient parses models.json and returns all provider issues instead
// of failing on the first one. Only unreadable or syntactically invalid files
// are returned as errors.
func LoadModelsLenient(path string) (*Models, []Issue, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil, fmt.Errorf("models.json not found at %s", path)
		}
		return nil, nil, err
	}
	var root map[string]any
	if err := UnmarshalJSONC(data, &root); err != nil {
		return nil, nil, fmt.Errorf("%s: %w", path, err)
	}

	m := &Models{path: path, raw: root, Providers: map[string]*Provider{}}
	providers := asMap(root["providers"])
	for _, id := range sortedKeys(providers) {
		provider, issues := parseProvider(id, providers[id])
		m.issues = append(m.issues, issues...)
		if provider != nil {
			m.Providers[id] = provider
		}
	}
	return m, m.issues, nil
}

// Path returns the models.json path this value was loaded from.
func (m *Models) Path() string { return m.path }

// Raw returns the decoded models.json object.
func (m *Models) Raw() map[string]any { return m.raw }

// Issues returns the configuration issues found while parsing.
func (m *Models) Issues() []Issue { return m.issues }

// ProviderList returns providers sorted by ID.
func (m *Models) ProviderList() []*Provider {
	out := make([]*Provider, 0, len(m.Providers))
	for _, id := range sortedKeys(m.Providers) {
		out = append(out, m.Providers[id])
	}
	return out
}

// APIFor returns the API a model uses: its own override, else the provider's.
func (p *Provider) APIFor(model *Model) string {
	if model != nil && model.API != "" {
		return model.API
	}
	return p.API
}

// EffectiveModel returns a copy of model with the provider's modelOverrides
// entry applied, or the model itself when there is no override. It mirrors pi,
// where modelOverrides is the topmost user layer: scalar fields replace, cost
// and compat merge field by field, and unknown override IDs are ignored.
// The argument is never modified.
func (p *Provider) EffectiveModel(model *Model) *Model {
	if model == nil || p == nil || len(p.ModelOverrides) == 0 {
		return model
	}
	override, ok := p.ModelOverrides[model.ID]
	if !ok || override == nil {
		return model
	}
	effective := *model
	if override.Name != nil {
		effective.Name = *override.Name
	}
	if override.Reasoning != nil {
		effective.Reasoning = *override.Reasoning
	}
	if len(override.Input) > 0 {
		effective.Input = append([]string(nil), override.Input...)
	}
	if override.ContextWindow != nil {
		effective.ContextWindow = *override.ContextWindow
	}
	if override.MaxTokens != nil {
		effective.MaxTokens = *override.MaxTokens
	}
	if override.Cost != nil {
		effective.Cost = mergeCost(effective.Cost, override.Cost)
	}
	if override.Compat != nil {
		effective.Compat = mergeCompat(effective.Compat, override.Compat)
	}
	return &effective
}

// mergeCost overlays the non-zero fields of override onto base. A zero field
// means "not set" in a partial override, which is how pi's PartialModelCost
// behaves; a provider that really charges nothing keeps its own entry.
func mergeCost(base, override *Cost) *Cost {
	if override == nil {
		return base
	}
	merged := Cost{}
	if base != nil {
		merged = *base
	}
	if override.Input != 0 {
		merged.Input = override.Input
	}
	if override.Output != 0 {
		merged.Output = override.Output
	}
	if override.CacheRead != 0 {
		merged.CacheRead = override.CacheRead
	}
	if override.CacheWrite != 0 {
		merged.CacheWrite = override.CacheWrite
	}
	if len(override.Tiers) > 0 {
		merged.Tiers = append([]CostTier(nil), override.Tiers...)
	}
	return &merged
}

// mergeCompat overlays every field override sets onto base, leaving the rest.
func mergeCompat(base, override *Compat) *Compat {
	if override == nil {
		return base
	}
	merged := Compat{}
	if base != nil {
		merged = *base
	}
	for _, field := range []struct{ dst, src **bool }{
		{&merged.SupportsStore, &override.SupportsStore},
		{&merged.SupportsDeveloperRole, &override.SupportsDeveloperRole},
		{&merged.SupportsReasoningEffort, &override.SupportsReasoningEffort},
		{&merged.SupportsUsageInStreaming, &override.SupportsUsageInStreaming},
		{&merged.SupportsFinishReason, &override.SupportsFinishReason},
		{&merged.RequiresToolResultName, &override.RequiresToolResultName},
		{&merged.RequiresAssistantAfterToolResult, &override.RequiresAssistantAfterToolResult},
		{&merged.RequiresNonNullAssistantContent, &override.RequiresNonNullAssistantContent},
		{&merged.RequiresToolsWithToolHistory, &override.RequiresToolsWithToolHistory},
		{&merged.RequiresThinkingAsText, &override.RequiresThinkingAsText},
		{&merged.RequiresReasoningContentOnAssistantMessages, &override.RequiresReasoningContentOnAssistantMessages},
		{&merged.SupportsTemperature, &override.SupportsTemperature},
		{&merged.ForceAdaptiveThinking, &override.ForceAdaptiveThinking},
		{&merged.AllowEmptySignature, &override.AllowEmptySignature},
		{&merged.SupportsCacheControlOnTools, &override.SupportsCacheControlOnTools},
		{&merged.SupportsEagerToolInputStreaming, &override.SupportsEagerToolInputStreaming},
		{&merged.SupportsLongCacheRetention, &override.SupportsLongCacheRetention},
		{&merged.SupportsMaxOutputTokens, &override.SupportsMaxOutputTokens},
		{&merged.SupportsStrictMode, &override.SupportsStrictMode},
		{&merged.SupportsStrictTools, &override.SupportsStrictTools},
		{&merged.SendSessionAffinityHeaders, &override.SendSessionAffinityHeaders},
	} {
		if *field.src != nil {
			*field.dst = *field.src
		}
	}
	for _, field := range []struct{ dst, src **string }{
		{&merged.MaxTokensField, &override.MaxTokensField},
		{&merged.ThinkingFormat, &override.ThinkingFormat},
		{&merged.CacheControlFormat, &override.CacheControlFormat},
		{&merged.PromptCacheKeyMode, &override.PromptCacheKeyMode},
		{&merged.SessionAffinityFormat, &override.SessionAffinityFormat},
	} {
		if *field.src != nil {
			*field.dst = *field.src
		}
	}
	return &merged
}

func parseProvider(id string, value any) (*Provider, []Issue) {
	raw := asMap(value)
	if raw == nil {
		return nil, []Issue{{
			Provider: id,
			Message:  fmt.Sprintf("provider %q: expected an object", id),
		}}
	}
	p := &Provider{
		ID:         id,
		Name:       asString(raw["name"]),
		BaseURL:    asString(raw["baseUrl"]),
		API:        asString(raw["api"]),
		APIKey:     asString(raw["apiKey"]),
		Headers:    asStringMap(raw["headers"]),
		AuthHeader: asBool(raw["authHeader"]),
	}

	var issues []Issue
	p.Compat, issues = parseCompat(id, "", raw["compat"])

	modelItems, _ := raw["models"].([]any)
	for idx, item := range modelItems {
		model, modelIssues := parseModel(id, item)
		issues = append(issues, modelIssues...)
		if model == nil {
			continue
		}
		if model.ID == "" {
			issues = append(issues, Issue{
				Provider: id,
				Message:  fmt.Sprintf("provider %q: model #%d has no id", id, idx+1),
			})
			continue
		}
		api := p.APIFor(model)
		switch {
		case api == "":
			issues = append(issues, Issue{
				Provider: id,
				Model:    model.ID,
				Message: fmt.Sprintf("provider %q model %q: no api configured (set provider.api or model.api)",
					id, model.ID),
			})
		case !IsSupportedAPI(api):
			issues = append(issues, Issue{
				Provider: id,
				Model:    model.ID,
				Message: fmt.Sprintf("provider %q model %q uses unsupported api %q (supported: %s)",
					id, model.ID, api, supportedAPIList()),
				Err: pi.ErrUnsupportedAPI,
			})
		}
		p.Models = append(p.Models, model)
	}

	if overridesRaw := asMap(raw["modelOverrides"]); overridesRaw != nil {
		p.ModelOverrides = map[string]*ModelOverride{}
		for _, modelID := range sortedKeys(overridesRaw) {
			override, overrideIssues := parseModelOverride(id, modelID, overridesRaw[modelID])
			issues = append(issues, overrideIssues...)
			if override != nil {
				p.ModelOverrides[modelID] = override
			}
		}
	}
	return p, issues
}

func parseModel(provider string, value any) (*Model, []Issue) {
	raw := asMap(value)
	if raw == nil {
		return nil, []Issue{{
			Provider: provider,
			Message:  fmt.Sprintf("provider %q: model entry is not an object", provider),
		}}
	}
	m := &Model{
		ID:            asString(raw["id"]),
		Name:          asString(raw["name"]),
		API:           asString(raw["api"]),
		BaseURL:       asString(raw["baseUrl"]),
		Reasoning:     asBool(raw["reasoning"]),
		Input:         asStringSlice(raw["input"]),
		ContextWindow: asInt(raw["contextWindow"]),
		MaxTokens:     asInt(raw["maxTokens"]),
	}
	if len(m.Input) == 0 {
		m.Input = []string{"text"}
	}
	if m.ContextWindow <= 0 {
		m.ContextWindow = defaultContextWindow
	}
	if m.MaxTokens <= 0 {
		m.MaxTokens = defaultMaxTokens
	}
	if costRaw := asMap(raw["cost"]); costRaw != nil {
		m.Cost = parseCost(costRaw)
	}
	var issues []Issue
	m.Compat, issues = parseCompat(provider, m.ID, raw["compat"])
	return m, issues
}

func parseModelOverride(provider, modelID string, value any) (*ModelOverride, []Issue) {
	raw := asMap(value)
	if raw == nil {
		return nil, []Issue{{
			Provider: provider,
			Model:    modelID,
			Message:  fmt.Sprintf("provider %q: modelOverride %q is not an object", provider, modelID),
		}}
	}
	o := &ModelOverride{
		Name:      asStringPtr(raw["name"]),
		Reasoning: asBoolPtr(raw["reasoning"]),
		Input:     asStringSlice(raw["input"]),
	}
	if v := asInt(raw["contextWindow"]); v > 0 {
		o.ContextWindow = &v
	}
	if v := asInt(raw["maxTokens"]); v > 0 {
		o.MaxTokens = &v
	}
	if costRaw := asMap(raw["cost"]); costRaw != nil {
		o.Cost = parseCost(costRaw)
	}
	var issues []Issue
	o.Compat, issues = parseCompat(provider, modelID, raw["compat"])
	return o, issues
}

func parseCost(raw map[string]any) *Cost {
	cost := &Cost{
		Input:      asFloat(raw["input"]),
		Output:     asFloat(raw["output"]),
		CacheRead:  asFloat(raw["cacheRead"]),
		CacheWrite: asFloat(raw["cacheWrite"]),
	}
	tiers, _ := raw["tiers"].([]any)
	for _, item := range tiers {
		tierRaw := asMap(item)
		if tierRaw == nil {
			continue
		}
		cost.Tiers = append(cost.Tiers, CostTier{
			InputTokensAbove: asFloat(tierRaw["inputTokensAbove"]),
			Input:            asFloat(tierRaw["input"]),
			Output:           asFloat(tierRaw["output"]),
			CacheRead:        asFloat(tierRaw["cacheRead"]),
			CacheWrite:       asFloat(tierRaw["cacheWrite"]),
		})
	}
	return cost
}

func parseCompat(provider, model string, value any) (*Compat, []Issue) {
	raw := asMap(value)
	if raw == nil {
		return nil, nil
	}
	c := &Compat{}
	var issues []Issue
	for _, key := range sortedKeys(raw) {
		switch key {
		case "supportsStore":
			c.SupportsStore = asBoolPtr(raw[key])
		case "supportsDeveloperRole":
			c.SupportsDeveloperRole = asBoolPtr(raw[key])
		case "supportsReasoningEffort":
			c.SupportsReasoningEffort = asBoolPtr(raw[key])
		case "supportsUsageInStreaming":
			c.SupportsUsageInStreaming = asBoolPtr(raw[key])
		case "supportsFinishReason":
			c.SupportsFinishReason = asBoolPtr(raw[key])
		case "maxTokensField":
			c.MaxTokensField = asStringPtr(raw[key])
		case "requiresToolResultName":
			c.RequiresToolResultName = asBoolPtr(raw[key])
		case "requiresAssistantAfterToolResult":
			c.RequiresAssistantAfterToolResult = asBoolPtr(raw[key])
		case "requiresNonNullAssistantContent":
			c.RequiresNonNullAssistantContent = asBoolPtr(raw[key])
		case "requiresToolsWithToolHistory":
			c.RequiresToolsWithToolHistory = asBoolPtr(raw[key])
		case "requiresThinkingAsText":
			c.RequiresThinkingAsText = asBoolPtr(raw[key])
		case "requiresReasoningContentOnAssistantMessages":
			c.RequiresReasoningContentOnAssistantMessages = asBoolPtr(raw[key])
		case "thinkingFormat":
			c.ThinkingFormat = asStringPtr(raw[key])
		case "supportsTemperature":
			c.SupportsTemperature = asBoolPtr(raw[key])
		case "forceAdaptiveThinking":
			c.ForceAdaptiveThinking = asBoolPtr(raw[key])
		case "allowEmptySignature":
			c.AllowEmptySignature = asBoolPtr(raw[key])
		case "supportsCacheControlOnTools":
			c.SupportsCacheControlOnTools = asBoolPtr(raw[key])
		case "supportsEagerToolInputStreaming":
			c.SupportsEagerToolInputStreaming = asBoolPtr(raw[key])
		case "supportsLongCacheRetention":
			c.SupportsLongCacheRetention = asBoolPtr(raw[key])
		case "supportsMaxOutputTokens":
			c.SupportsMaxOutputTokens = asBoolPtr(raw[key])
		case "supportsStrictMode":
			c.SupportsStrictMode = asBoolPtr(raw[key])
		case "supportsStrictTools":
			c.SupportsStrictTools = asBoolPtr(raw[key])
		case "cacheControlFormat":
			c.CacheControlFormat = asStringPtr(raw[key])
		case "promptCacheKeyMode":
			c.PromptCacheKeyMode = asStringPtr(raw[key])
		case "sendSessionAffinityHeaders":
			c.SendSessionAffinityHeaders = asBoolPtr(raw[key])
		case "sessionAffinityFormat":
			c.SessionAffinityFormat = asStringPtr(raw[key])
		default:
			where := fmt.Sprintf("provider %q", provider)
			if model != "" {
				where = fmt.Sprintf("provider %q model %q", provider, model)
			}
			issues = append(issues, Issue{
				Provider: provider,
				Model:    model,
				Warning:  true,
				Message:  fmt.Sprintf("%s: compat field %q is not implemented and is ignored", where, key),
			})
		}
	}
	return c, issues
}
