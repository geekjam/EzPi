package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geekjam/ezpi/internal/pi"
)

func modelsTestdata(t *testing.T, name string) string {
	t.Helper()
	return filepath.Join("..", "..", "testdata", "models", name)
}

func TestLoadModels(t *testing.T) {
	models, err := LoadModels(modelsTestdata(t, "custom-provider.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(models.Providers) != 2 {
		t.Fatalf("providers = %d", len(models.Providers))
	}

	p := models.Providers["anthropic-proxy"]
	if p == nil {
		t.Fatal("anthropic-proxy missing")
	}
	if p.Name != "Anthropic proxy" || p.BaseURL != "https://example.invalid/anthropic" || p.API != "anthropic-messages" {
		t.Errorf("provider = %+v", p)
	}
	if len(p.Models) != 1 {
		t.Fatalf("models = %d", len(p.Models))
	}
	m := p.Models[0]
	if m.ID != "claude-sonnet-5" || !m.Reasoning {
		t.Errorf("model = %+v", m)
	}
	if m.ContextWindow != 380000 || m.MaxTokens != 65536 {
		t.Errorf("window = %d max = %d", m.ContextWindow, m.MaxTokens)
	}
	if len(m.Input) != 1 || m.Input[0] != "text" {
		t.Errorf("input = %v", m.Input)
	}
	if m.Cost == nil || m.Cost.Input != 3 || m.Cost.Output != 15 || m.Cost.CacheRead != 0.3 || m.Cost.CacheWrite != 3.75 {
		t.Errorf("cost = %+v", m.Cost)
	}
	if m.Compat != nil {
		t.Error("model compat should be absent, it is configured on the provider")
	}
	if p.Compat == nil || p.Compat.SupportsTemperature == nil || !*p.Compat.SupportsTemperature {
		t.Error("provider compat supportsTemperature should be true")
	}
	if p.Compat == nil || p.Compat.SupportsDeveloperRole == nil || *p.Compat.SupportsDeveloperRole {
		t.Error("provider compat supportsDeveloperRole should be false")
	}
	if p.Compat.RequiresReasoningContentOnAssistantMessages == nil || !*p.Compat.RequiresReasoningContentOnAssistantMessages {
		t.Error("requiresReasoningContentOnAssistantMessages should be true")
	}

	override := p.ModelOverrides["claude-sonnet-5"]
	if override == nil || override.ContextWindow == nil || *override.ContextWindow != 400000 {
		t.Errorf("modelOverrides = %+v", p.ModelOverrides)
	}
	if override.Compat == nil || override.Compat.SupportsStrictTools == nil || !*override.Compat.SupportsStrictTools {
		t.Error("override compat supportsStrictTools should be true")
	}

	local := models.Providers["local"]
	if local == nil || len(local.Models) != 1 {
		t.Fatal("local provider missing")
	}
	if local.Models[0].MaxTokens != 65536 {
		t.Errorf("default maxTokens = %d", local.Models[0].MaxTokens)
	}
	if got := local.APIFor(local.Models[0]); got != "openai-completions" {
		t.Errorf("api = %q", got)
	}
}

func TestLoadModelsUnsupportedAPI(t *testing.T) {
	_, err := LoadModels(modelsTestdata(t, "unsupported-api.json"))
	if err == nil {
		t.Fatal("expected an error")
	}
	if !errors.Is(err, pi.ErrUnsupportedAPI) {
		t.Fatalf("error should wrap ErrUnsupportedAPI: %v", err)
	}
	if !strings.Contains(err.Error(), `provider "google"`) {
		t.Fatalf("error should name the provider: %v", err)
	}

	models, issues, err := LoadModelsLenient(modelsTestdata(t, "unsupported-api.json"))
	if err != nil {
		t.Fatal(err)
	}
	if models == nil || len(issues) != 1 || issues[0].Warning {
		t.Fatalf("issues = %+v", issues)
	}
}

func TestLoadModelsMissingFile(t *testing.T) {
	_, err := LoadModels(filepath.Join(t.TempDir(), "models.json"))
	if err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("err = %v", err)
	}
}

func TestLoadModelsDefaultsForMissingValues(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "models.json")
	data := `{"providers":{"p":{"api":"openai-completions","models":[{"id":"m"}]}}}`
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	models, err := LoadModels(path)
	if err != nil {
		t.Fatal(err)
	}
	m := models.Providers["p"].Models[0]
	if m.ContextWindow != 385000 {
		t.Errorf("default contextWindow = %d, want 385000", m.ContextWindow)
	}
	if m.MaxTokens != 65536 {
		t.Errorf("default maxTokens = %d, want 65536", m.MaxTokens)
	}
}

func TestLoadModelsUnknownCompatWarning(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "models.json")
	data := `{"providers":{"p":{"api":"openai-completions","models":[{"id":"m"}],"compat":{"futureCompat":true}}}}`
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	models, issues, err := LoadModelsLenient(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(models.Providers) != 1 {
		t.Fatalf("providers = %d", len(models.Providers))
	}
	if len(issues) != 1 || !issues[0].Warning || !strings.Contains(issues[0].Message, "futureCompat") {
		t.Fatalf("issues = %+v", issues)
	}
	if _, err := LoadModels(path); err != nil {
		t.Fatalf("warnings should not fail the strict loader: %v", err)
	}
}

func TestLoadModelsModelAPIRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "models.json")
	data := `{"providers":{"p":{"api":"openai-completions","models":[{"id":"m","api":"anthropic-messages"}]}}}`
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	models, err := LoadModels(path)
	if err != nil {
		t.Fatal(err)
	}
	p := models.Providers["p"]
	if got := p.APIFor(p.Models[0]); got != "anthropic-messages" {
		t.Fatalf("api = %q", got)
	}
}

func TestProviderEffectiveModel(t *testing.T) {
	temperature := true
	strict := true
	override := func(p *Provider) *Model {
		if len(p.Models) == 0 {
			return nil
		}
		return p.EffectiveModel(p.Models[0])
	}

	models, err := LoadModels(modelsTestdata(t, "custom-provider.json"))
	if err != nil {
		t.Fatal(err)
	}
	effective := override(models.Providers["anthropic-proxy"])
	if effective == nil {
		t.Fatal("model missing")
	}
	// Scalars come from the override, everything else from the model.
	if effective.ContextWindow != 400000 || effective.MaxTokens != 65536 || !effective.Reasoning {
		t.Errorf("effective = %+v", effective)
	}
	if effective.Cost == nil || effective.Cost.Input != 3 || effective.Cost.CacheWrite != 3.75 {
		t.Errorf("cost = %+v", effective.Cost)
	}
	if effective.Compat == nil || !boolValue(effective.Compat.SupportsStrictTools, false) {
		t.Errorf("compat = %+v", effective.Compat)
	}
	// The source model must not change.
	if models.Providers["anthropic-proxy"].Models[0].ContextWindow != 380000 {
		t.Error("EffectiveModel modified the parsed model")
	}
	// A provider without overrides returns the model itself.
	local := models.Providers["local"]
	if got := local.EffectiveModel(local.Models[0]); got.ContextWindow != 131072 || got.Compat != nil {
		t.Errorf("unexpected effective model %+v", got)
	}

	provider := &Provider{
		Models: []*Model{{
			ID:            "m",
			Name:          "old",
			Reasoning:     false,
			Input:         []string{"text"},
			ContextWindow: 1000,
			MaxTokens:     100,
			Cost:          &Cost{Input: 1, Output: 2, CacheRead: 3, CacheWrite: 4},
			Compat:        &Compat{SupportsStore: boolPtr(true), SupportsTemperature: &temperature},
		}},
		ModelOverrides: map[string]*ModelOverride{
			"m": {
				Name:          stringPtr("new"),
				Reasoning:     boolPtr(true),
				Input:         []string{"text", "image"},
				ContextWindow: intPtr(2000),
				MaxTokens:     intPtr(200),
				Cost:          &Cost{Input: 9},
				Compat:        &Compat{SupportsStrictTools: &strict},
			},
			"unknown": {},
		},
	}
	got := provider.EffectiveModel(provider.Models[0])
	if got.Name != "new" || !got.Reasoning || got.ContextWindow != 2000 || got.MaxTokens != 200 {
		t.Errorf("got = %+v", got)
	}
	if len(got.Input) != 2 || got.Input[1] != "image" {
		t.Errorf("input = %v", got.Input)
	}
	if got.Cost == nil || got.Cost.Input != 9 || got.Cost.Output != 2 || got.Cost.CacheWrite != 4 {
		t.Errorf("cost = %+v", got.Cost)
	}
	if got.Compat == nil || !boolValue(got.Compat.SupportsStrictTools, false) || !boolValue(got.Compat.SupportsTemperature, false) ||
		!boolValue(got.Compat.SupportsStore, false) {
		t.Errorf("compat = %+v", got.Compat)
	}
	// nil model and nil provider are safe.
	if provider.EffectiveModel(nil) != nil {
		t.Error("nil model should return nil")
	}
	var none *Provider
	if none.EffectiveModel(provider.Models[0]) == nil {
		t.Error("nil provider should return the model")
	}
}

func boolValue(value *bool, fallback bool) bool {
	if value == nil {
		return fallback
	}
	return *value
}

func boolPtr(value bool) *bool { return &value }

func intPtr(value int) *int { return &value }

func stringPtr(value string) *string { return &value }

func TestModelsSaveRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "models.json")
	original := `{
  // keep this comment out of the way
  "$schema": "https://example.invalid/schema.json",
  "providers": {
    "keep": { "api": "anthropic-messages", "baseUrl": "https://keep.invalid", "models": [{"id": "k"}] }
  },
  "other": { "untouched": true }
}
`
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	models, err := LoadModelsForWrite(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := models.UpsertProvider("new", "openai-completions", "https://new.invalid", []string{"m1", "m2"}, false, false,
		false, 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := models.Save(); err != nil {
		t.Fatal(err)
	}

	raw := readJSONFile(t, path)
	if raw["$schema"] != "https://example.invalid/schema.json" {
		t.Error("unknown top-level key was dropped")
	}
	if other, _ := raw["other"].(map[string]any); other == nil || other["untouched"] != true {
		t.Errorf("other = %#v", raw["other"])
	}
	providers, _ := raw["providers"].(map[string]any)
	if len(providers) != 2 || providers["keep"] == nil {
		t.Fatalf("providers = %#v", providers)
	}
	entry, _ := providers["new"].(map[string]any)
	if entry["api"] != "openai-completions" || entry["baseUrl"] != "https://new.invalid" {
		t.Errorf("entry = %#v", entry)
	}
	items, _ := entry["models"].([]any)
	if len(items) != 2 {
		t.Fatalf("models = %#v", entry["models"])
	}
	if first, _ := items[0].(map[string]any); first["id"] != "m1" {
		t.Errorf("model = %#v", items[0])
	}
	// A backup of the previous file exists and reloading keeps the same view.
	if matches, _ := filepath.Glob(path + ".bak-*"); len(matches) == 0 {
		t.Error("no backup written")
	}
	reloaded, err := LoadModels(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := reloaded.Providers["new"]; got == nil || got.API != "openai-completions" || len(got.Models) != 2 {
		t.Fatalf("reloaded = %+v", got)
	}
}

func TestModelsUpsertProviderMerge(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "models.json")
	original := `{"providers":{"p":{"name":"Pretty","api":"anthropic-messages","baseUrl":"https://p.invalid",
		"headers":{"x":"y"},"models":[{"id":"a","contextWindow":100},{"id":"b"}],
		"modelOverrides":{"a":{"maxTokens":7}}}}}`
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	models, err := LoadModels(path)
	if err != nil {
		t.Fatal(err)
	}
	// Appending keeps existing entries and their settings and ignores the
	// blank api/baseUrl.
	if _, err := models.UpsertProvider("p", "", "", []string{"b", "c"}, false, false,
		false, 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := models.Save(); err != nil {
		t.Fatal(err)
	}
	raw := readJSONFile(t, path)
	entry, _ := raw["providers"].(map[string]any)["p"].(map[string]any)
	if entry["name"] != "Pretty" || entry["api"] != "anthropic-messages" || entry["baseUrl"] != "https://p.invalid" {
		t.Errorf("entry = %#v", entry)
	}
	if headers, _ := entry["headers"].(map[string]any); headers["x"] != "y" {
		t.Errorf("headers = %#v", entry["headers"])
	}
	items, _ := entry["models"].([]any)
	if len(items) != 3 {
		t.Fatalf("models = %#v", entry["models"])
	}
	if first, _ := items[0].(map[string]any); asInt(first["contextWindow"]) != 100 {
		t.Errorf("existing model entry was rewritten: %#v", items[0])
	}
	// Replacing rewrites the list but keeps the other provider keys.
	if _, err := models.UpsertProvider("p", "openai-completions", "https://p2.invalid", []string{"z"}, true, false,
		false, 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := models.Save(); err != nil {
		t.Fatal(err)
	}
	raw = readJSONFile(t, path)
	entry, _ = raw["providers"].(map[string]any)["p"].(map[string]any)
	items, _ = entry["models"].([]any)
	if len(items) != 1 {
		t.Fatalf("models = %#v", entry["models"])
	}
	if entry["api"] != "openai-completions" || entry["baseUrl"] != "https://p2.invalid" || entry["name"] != "Pretty" {
		t.Errorf("entry = %#v", entry)
	}
	if _, ok := entry["modelOverrides"]; !ok {
		t.Error("modelOverrides was dropped")
	}
	// The typed view matches what a reload would produce.
	if got := models.Providers["p"]; got.API != "openai-completions" || len(got.Models) != 1 || got.Models[0].ID != "z" {
		t.Errorf("typed view = %+v", got)
	}
}

func TestModelsUpsertProviderNewFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "models.json")
	models, err := LoadModelsForWrite(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := models.UpsertProvider("p", "anthropic-messages", "https://p.invalid", []string{"m"}, false, false,
		false, 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := models.Save(); err != nil {
		t.Fatal(err)
	}
	reloaded, err := LoadModels(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := reloaded.Providers["p"]; got == nil || len(got.Models) != 1 {
		t.Fatalf("reloaded = %+v", got)
	}
	if _, err := models.UpsertProvider("", "anthropic-messages", "", []string{"m"}, false, false,
		false, 0, 0); err == nil {
		t.Error("empty provider id should fail")
	}
}

// readJSONFile decodes a written JSON file for assertions.
func readJSONFile(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var object map[string]any
	if err := UnmarshalJSONC(data, &object); err != nil {
		t.Fatal(err)
	}
	if object == nil {
		t.Fatalf("%s is not an object", path)
	}
	return object
}

func TestModelsUpsertProviderReasoning(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "models.json")
	original := `{"providers":{"p":{"api":"anthropic-messages","models":[{"id":"old","reasoning":false}]}}}`
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	models, err := LoadModels(path)
	if err != nil {
		t.Fatal(err)
	}
	// New entries get reasoning: true; the existing entry keeps its value.
	if _, err := models.UpsertProvider("p", "", "", []string{"new", "old"}, false, true,
		false, 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := models.Save(); err != nil {
		t.Fatal(err)
	}
	raw := readJSONFile(t, path)
	items, _ := raw["providers"].(map[string]any)["p"].(map[string]any)["models"].([]any)
	if len(items) != 2 {
		t.Fatalf("models = %#v", items)
	}
	added, _ := items[1].(map[string]any)
	if added["id"] != "new" || added["reasoning"] != true {
		t.Errorf("added = %#v", added)
	}
	kept, _ := items[0].(map[string]any)
	if kept["id"] != "old" || kept["reasoning"] != false {
		t.Errorf("existing entry rewritten: %#v", kept)
	}
	if typed := models.Providers["p"].Models; typed[0].Reasoning || !typed[1].Reasoning {
		t.Errorf("typed view = %+v", typed)
	}
}

func TestModelsUpsertProviderAddsMissingReasoning(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "models.json")
	original := `{"providers":{"p":{"api":"anthropic-messages","models":[{"id":"old","maxTokens":2048},{"id":"explicit","reasoning":false}]}}}`
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	models, err := LoadModels(path)
	if err != nil {
		t.Fatal(err)
	}
	notes, err := models.UpsertProvider("p", "", "", []string{"old", "explicit"}, false, true,
		false, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := models.Save(); err != nil {
		t.Fatal(err)
	}
	raw := readJSONFile(t, path)
	items, _ := raw["providers"].(map[string]any)["p"].(map[string]any)["models"].([]any)
	old, _ := items[0].(map[string]any)
	if old["reasoning"] != true {
		t.Errorf("existing entry without reasoning did not gain it: %#v", old)
	}
	if asInt(old["maxTokens"]) != 2048 {
		t.Errorf("existing entry lost its settings: %#v", old)
	}
	explicit, _ := items[1].(map[string]any)
	if explicit["reasoning"] != false {
		t.Errorf("explicit reasoning:false was overridden: %#v", explicit)
	}
	if len(notes) != 1 || !strings.Contains(notes[0], `model "old"`) {
		t.Errorf("notes = %v", notes)
	}

	// A model that was not requested is left alone, and --no-reasoning adds
	// nothing.
	models2, err := LoadModels(path)
	if err != nil {
		t.Fatal(err)
	}
	if notes, err := models2.UpsertProvider("p", "", "", []string{"explicit"}, false, false,
		false, 0, 0); err != nil || len(notes) != 0 {
		t.Errorf("notes = %v err = %v", notes, err)
	}
}

func TestModelsUpsertProviderMaxTokens(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "models.json")
	// has an explicit budget, missing has none, untouched is not requested;
	// the contextWindow gap-fill uses the same entry to check both keys.
	original := `{"providers":{"p":{"api":"anthropic-messages","models":[{"id":"has","maxTokens":2048},{"id":"missing","contextWindow":100},{"id":"untouched"}]}}}`
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	models, err := LoadModels(path)
	if err != nil {
		t.Fatal(err)
	}
	notes, err := models.UpsertProvider("p", "", "", []string{"has", "missing", "new"}, false, false,
		false, 0, 32768)
	if err != nil {
		t.Fatal(err)
	}
	if err := models.Save(); err != nil {
		t.Fatal(err)
	}
	items, _ := readJSONFile(t, path)["providers"].(map[string]any)["p"].(map[string]any)["models"].([]any)
	if len(items) != 4 {
		t.Fatalf("models = %#v", items)
	}
	has, _ := items[0].(map[string]any)
	if asInt(has["maxTokens"]) != 2048 {
		t.Errorf("explicit maxTokens was overwritten: %#v", has)
	}
	missing, _ := items[1].(map[string]any)
	if asInt(missing["maxTokens"]) != 32768 || asInt(missing["contextWindow"]) != 100 {
		t.Errorf("entry without maxTokens did not gain it: %#v", missing)
	}
	untouched, _ := items[2].(map[string]any)
	if _, ok := untouched["maxTokens"]; ok {
		t.Errorf("unrequested entry was edited: %#v", untouched)
	}
	added, _ := items[3].(map[string]any)
	if added["id"] != "new" || asInt(added["maxTokens"]) != 32768 {
		t.Errorf("added = %#v", added)
	}
	found := false
	for _, note := range notes {
		if strings.Contains(note, `model "missing"`) && strings.Contains(note, `"maxTokens": 32768`) {
			found = true
		}
	}
	if !found {
		t.Errorf("notes = %v", notes)
	}
	if typed := models.Providers["p"].Models; typed[0].MaxTokens != 2048 || typed[1].MaxTokens != 32768 || typed[3].MaxTokens != 32768 {
		t.Errorf("typed view = %+v", typed)
	}

	// Zero leaves the budget alone; the read-time default applies instead.
	models2, err := LoadModels(path)
	if err != nil {
		t.Fatal(err)
	}
	if notes, err := models2.UpsertProvider("p", "", "", []string{"untouched"}, false, false,
		false, 0, 0); err != nil || len(notes) != 0 {
		t.Errorf("notes = %v err = %v", notes, err)
	} else if _, ok := readJSONFile(t, path)["providers"].(map[string]any)["p"].(map[string]any)["models"].([]any)[2].(map[string]any)["maxTokens"]; ok {
		t.Error("zero maxTokens wrote a value")
	}
}

func TestModelsUpsertProviderContextWindow(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "models.json")
	original := `{"providers":{"p":{"api":"anthropic-messages","models":[{"id":"has","contextWindow":200000},{"id":"missing","maxTokens":2048},{"id":"untouched"}]}}}`
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	models, err := LoadModels(path)
	if err != nil {
		t.Fatal(err)
	}
	// New entries get the chosen window, entries without one gain it, and an
	// explicit value is never overwritten.
	notes, err := models.UpsertProvider("p", "", "", []string{"has", "missing", "new"}, false, true,
		false, 285000, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := models.Save(); err != nil {
		t.Fatal(err)
	}
	raw := readJSONFile(t, path)
	items, _ := raw["providers"].(map[string]any)["p"].(map[string]any)["models"].([]any)
	if len(items) != 4 {
		t.Fatalf("models = %#v", items)
	}
	has, _ := items[0].(map[string]any)
	if asInt(has["contextWindow"]) != 200000 {
		t.Errorf("explicit contextWindow was overwritten: %#v", has)
	}
	missing, _ := items[1].(map[string]any)
	if asInt(missing["contextWindow"]) != 285000 {
		t.Errorf("entry without contextWindow did not gain it: %#v", missing)
	}
	if asInt(missing["maxTokens"]) != 2048 {
		t.Errorf("existing entry lost its settings: %#v", missing)
	}
	untouched, _ := items[2].(map[string]any)
	if _, ok := untouched["contextWindow"]; ok {
		t.Errorf("unrequested entry was edited: %#v", untouched)
	}
	added, _ := items[3].(map[string]any)
	if added["id"] != "new" || asInt(added["contextWindow"]) != 285000 || added["reasoning"] != true {
		t.Errorf("added = %#v", added)
	}
	found := false
	for _, note := range notes {
		if strings.Contains(note, `model "missing"`) && strings.Contains(note, `"contextWindow": 285000`) {
			found = true
		}
	}
	if !found {
		t.Errorf("notes = %v", notes)
	}
	if typed := models.Providers["p"].Models; typed[1].ContextWindow != 285000 || typed[3].ContextWindow != 285000 || typed[0].ContextWindow != 200000 {
		t.Errorf("typed view = %+v", typed)
	}

	// Zero leaves every entry alone (the default 385000 fallback applies at
	// read time instead).
	models2, err := LoadModels(path)
	if err != nil {
		t.Fatal(err)
	}
	if notes, err := models2.UpsertProvider("p", "", "", []string{"untouched"}, false, false,
		false, 0, 0); err != nil || len(notes) != 0 {
		t.Errorf("notes = %v err = %v", notes, err)
	} else if _, ok := readJSONFile(t, path)["providers"].(map[string]any)["p"].(map[string]any)["models"].([]any)[2].(map[string]any)["contextWindow"]; ok {
		t.Error("zero contextWindow wrote a value")
	}

	// Replacing rebuilds the list with the chosen window.
	models3, err := LoadModels(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := models3.UpsertProvider("p", "", "", []string{"z"}, true, true,
		false, 385000, 0); err != nil {
		t.Fatal(err)
	}
	if err := models3.Save(); err != nil {
		t.Fatal(err)
	}
	items, _ = readJSONFile(t, path)["providers"].(map[string]any)["p"].(map[string]any)["models"].([]any)
	if len(items) != 1 {
		t.Fatalf("models = %#v", items)
	}
	if z, _ := items[0].(map[string]any); asInt(z["contextWindow"]) != 385000 {
		t.Errorf("replaced entry = %#v", z)
	}
}

func TestModelsUpsertProviderVision(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "models.json")
	original := `{"providers":{"p":{"api":"anthropic-messages","models":[{"id":"plain"},{"id":"explicit","input":["text"]}]}}}`
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	models, err := LoadModels(path)
	if err != nil {
		t.Fatal(err)
	}
	notes, err := models.UpsertProvider("p", "", "", []string{"plain", "explicit", "new"}, false, false, true, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := models.Save(); err != nil {
		t.Fatal(err)
	}
	items, _ := readJSONFile(t, path)["providers"].(map[string]any)["p"].(map[string]any)["models"].([]any)
	if len(items) != 3 {
		t.Fatalf("models = %#v", items)
	}
	plain, _ := items[0].(map[string]any)
	if got := asStringSlice(plain["input"]); len(got) != 2 || got[0] != "text" || got[1] != "image" {
		t.Errorf("entry without input did not gain it: %#v", plain)
	}
	explicit, _ := items[1].(map[string]any)
	if got := asStringSlice(explicit["input"]); len(got) != 1 || got[0] != "text" {
		t.Errorf("explicit input was overwritten: %#v", explicit)
	}
	added, _ := items[2].(map[string]any)
	if got := asStringSlice(added["input"]); len(got) != 2 || added["id"] != "new" {
		t.Errorf("new entry = %#v", added)
	}
	if len(notes) != 1 || !strings.Contains(notes[0], `model "plain"`) ||
		!strings.Contains(notes[0], `added "input": ["text","image"]`) {
		t.Errorf("notes = %v", notes)
	}
	if typed := models.Providers["p"].Models; len(typed) != 3 || !containsString(typed[0].Input, "image") ||
		len(typed[1].Input) != 1 || !containsString(typed[2].Input, "image") {
		t.Errorf("typed view = %+v", typed)
	}

	// vision false writes no input and touches no existing entry.
	models2, err := LoadModels(path)
	if err != nil {
		t.Fatal(err)
	}
	if notes, err := models2.UpsertProvider("p", "", "", []string{"plain"}, false, false, false, 0, 0); err != nil || len(notes) != 0 {
		t.Errorf("notes = %v err = %v", notes, err)
	}
	// A brand new provider entry with vision false has no input key at all.
	models3, err := LoadModels(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := models3.UpsertProvider("q", "anthropic-messages", "https://q.invalid", []string{"m"}, false, false, false, 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := models3.Save(); err != nil {
		t.Fatal(err)
	}
	qItems, _ := readJSONFile(t, path)["providers"].(map[string]any)["q"].(map[string]any)["models"].([]any)
	if q, _ := qItems[0].(map[string]any); q["input"] != nil {
		t.Errorf("vision false wrote input: %#v", q)
	}
}

func containsString(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}
