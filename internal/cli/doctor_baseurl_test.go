package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geekjam/ezpi/internal/config"
)

func TestBaseURLIssues(t *testing.T) {
	cases := []struct {
		name     string
		provider *config.Provider
		model    *config.Model
		want     string
	}{
		{
			name:     "anthropic provider with /v1",
			provider: &config.Provider{ID: "p", API: "anthropic-messages", BaseURL: "https://api.anthropic.com/v1"},
			want:     "request path /v1/v1/messages",
		},
		{
			name:     "openai provider with /v1 slash",
			provider: &config.Provider{ID: "p", API: "openai-completions", BaseURL: "https://api.openai.com/v1/"},
			want:     "request path /v1/v1/chat/completions",
		},
		{
			name:     "responses model baseUrl with /v1",
			provider: &config.Provider{ID: "p", API: "openai-responses", BaseURL: "https://api.openai.com"},
			model:    &config.Model{ID: "m", BaseURL: "https://proxy.invalid/v1"},
			want:     `model "m"`,
		},
		{
			name:     "clean provider",
			provider: &config.Provider{ID: "p", API: "openai-completions", BaseURL: "https://api.openai.com"},
		},
		{
			name:     "inherited model baseUrl checked once",
			provider: &config.Provider{ID: "p", API: "openai-completions", BaseURL: "https://api.openai.com/v1"},
			model:    &config.Model{ID: "m"},
			want:     "",
		},
		{
			name:     "unsupported api ignored",
			provider: &config.Provider{ID: "p", API: "grpc", BaseURL: "https://api.openai.com/v1"},
		},
	}
	for _, tc := range cases {
		issues := baseURLIssues(tc.provider, tc.model)
		if tc.want == "" {
			if len(issues) != 0 {
				t.Errorf("%s: unexpected issues %v", tc.name, issues)
			}
			continue
		}
		if len(issues) != 1 || !strings.Contains(issues[0], tc.want) {
			t.Errorf("%s: issues = %v, want %q", tc.name, issues, tc.want)
		}
	}
	if len(baseURLIssues(&config.Provider{ID: "p", API: "openai-completions", BaseURL: "https://api.openai.com/v1"}, &config.Model{ID: "m"})) != 0 {
		t.Error("inherited model baseUrl should not duplicate the provider warning")
	}
}

func TestDoctorWarnsOnDoubledV1(t *testing.T) {
	dir := t.TempDir()
	models := `{"providers":{"p":{"api":"anthropic-messages","baseUrl":"https://api.anthropic.com/v1",
		"models":[{"id":"claude-sonnet-5"}]}}}`
	if err := os.WriteFile(filepath.Join(dir, "models.json"), []byte(models), 0o644); err != nil {
		t.Fatal(err)
	}
	err, out, _ := runCommand(t, []string{"doctor", "--agent-dir", dir}, nil)
	// doctor may still report other problems in an empty agent dir; only the
	// baseUrl warning matters here.
	_ = err
	if !strings.Contains(out.String(), "request path /v1/v1/messages") {
		t.Fatalf("doctor output missing the warning:\n%s", out.String())
	}
}

func TestDoctorWarnsWhenThinkingModelLacksReasoning(t *testing.T) {
	dir := t.TempDir()
	models := `{"providers":{"p":{"api":"anthropic-messages","baseUrl":"https://api.anthropic.com",
		"models":[{"id":"claude-sonnet-5"}]}}}`
	if err := os.WriteFile(filepath.Join(dir, "models.json"), []byte(models), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "settings.json"),
		[]byte(`{"defaultProvider":"p","defaultModel":"claude-sonnet-5"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	_, out, _ := runCommand(t, []string{"doctor", "--agent-dir", dir}, nil)
	if !strings.Contains(out.String(), `does not set "reasoning": true`) {
		t.Fatalf("doctor output missing the reasoning warning:\n%s", out.String())
	}

	// reasoning: true (or --thinking off in settings) silences it.
	models = strings.Replace(models, `{"id":"claude-sonnet-5"}`, `{"id":"claude-sonnet-5","reasoning":true}`, 1)
	if err := os.WriteFile(filepath.Join(dir, "models.json"), []byte(models), 0o644); err != nil {
		t.Fatal(err)
	}
	_, out, _ = runCommand(t, []string{"doctor", "--agent-dir", dir}, nil)
	if strings.Contains(out.String(), `does not set "reasoning": true`) {
		t.Fatalf("doctor warned despite reasoning: true:\n%s", out.String())
	}

	settings := `{"defaultProvider":"p","defaultModel":"claude-sonnet-5","defaultThinkingLevel":"off"}`
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(settings), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "models.json"),
		[]byte(strings.Replace(models, `,"reasoning":true`, "", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	_, out, _ = runCommand(t, []string{"doctor", "--agent-dir", dir}, nil)
	if strings.Contains(out.String(), `does not set "reasoning": true`) {
		t.Fatalf("doctor warned despite defaultThinkingLevel=off:\n%s", out.String())
	}
}
