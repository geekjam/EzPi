package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cnjam/ezpi/internal/pi"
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
	if local.Models[0].MaxTokens != 16384 {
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
	if m.ContextWindow != 262144 {
		t.Errorf("default contextWindow = %d, want 262144", m.ContextWindow)
	}
	if m.MaxTokens != 16384 {
		t.Errorf("default maxTokens = %d, want 16384", m.MaxTokens)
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
