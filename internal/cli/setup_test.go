package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestResolveProtocol(t *testing.T) {
	cases := map[string]string{
		"anthropic":          "anthropic-messages",
		"anthropic-messages": "anthropic-messages",
		"Anthropic":          "anthropic-messages",
		"openai-chat":        "openai-completions",
		"openai-completions": "openai-completions",
		"openai-responses":   "openai-responses",
		" openai-responses ": "openai-responses",
	}
	for input, want := range cases {
		preset, err := resolveProtocol(input)
		if err != nil {
			t.Fatalf("%q: %v", input, err)
		}
		if preset.API != want {
			t.Errorf("%q = %q, want %q", input, preset.API, want)
		}
	}
	if _, err := resolveProtocol("grpc"); err == nil || !strings.Contains(err.Error(), "unknown protocol") {
		t.Fatalf("err = %v", err)
	}
}

func TestNormalizeBaseURL(t *testing.T) {
	anthropic, _ := resolveProtocol("anthropic")
	openai, _ := resolveProtocol("openai-chat")
	responses, _ := resolveProtocol("openai-responses")

	cases := []struct {
		name      string
		preset    protocolPreset
		raw       string
		want      string
		wantNotes int
	}{
		{"empty uses default", openai, "", "https://api.openai.com", 0},
		{"blank uses default", anthropic, "   ", "https://api.anthropic.com", 0},
		{"trailing slash", openai, "https://proxy.invalid/", "https://proxy.invalid", 0},
		{"pi openai url", openai, "https://api.openai.com/v1", "https://api.openai.com", 1},
		{"pi openai url slash", openai, "https://api.openai.com/v1/", "https://api.openai.com", 1},
		{"openai endpoint path", openai, "https://proxy.invalid/v1/chat/completions", "https://proxy.invalid", 1},
		{"responses endpoint path", responses, "https://proxy.invalid/v1/responses", "https://proxy.invalid", 1},
		{"anthropic endpoint path", anthropic, "https://proxy.invalid/v1/messages", "https://proxy.invalid", 1},
		{"anthropic trailing v1", anthropic, "https://api.anthropic.com/v1", "https://api.anthropic.com", 1},
		{"plain path kept", anthropic, "https://proxy.invalid/anthropic", "https://proxy.invalid/anthropic", 0},
		{"v2 kept", openai, "https://proxy.invalid/v2", "https://proxy.invalid/v2", 0},
	}
	for _, tc := range cases {
		got, notes := normalizeBaseURL(tc.preset, tc.raw)
		if got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
		if len(notes) != tc.wantNotes {
			t.Errorf("%s: notes = %v, want %d", tc.name, notes, tc.wantNotes)
		}
	}
}

func TestDeriveProviderID(t *testing.T) {
	cases := map[string]string{
		"https://aihub.1zz.one":      "aihub",
		"https://api.anthropic.com":  "anthropic",
		"https://www.example.com/v1": "example",
		"http://127.0.0.1:8080":      "local",
		"http://localhost:11434":     "local",
		"https://my-proxy.invalid":   "my-proxy",
		"":                           "custom",
		"not a url":                  "custom",
		"https://[::1]:8080":         "local",
	}
	for input, want := range cases {
		if got := deriveProviderID(input); got != want {
			t.Errorf("%q = %q, want %q", input, got, want)
		}
	}
}

func readFileString(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestModelsAddWritesFiles(t *testing.T) {
	dir := t.TempDir()
	err, out, _ := runCommand(t, []string{
		"models", "add", "--agent-dir", dir,
		"--protocol", "openai-chat",
		"--base-url", "https://aihub.1zz.one/v1",
		"--model", "gpt-5", "--model", "gpt-5-mini",
		"--api-key", "sk-test",
	}, strings.NewReader(""))
	if err != nil {
		t.Fatalf("models add: %v", err)
	}
	if !strings.Contains(out.String(), "note:") {
		t.Errorf("expected a /v1 note, got:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "next: ezpi doctor") {
		t.Errorf("output = %q", out.String())
	}

	models := readFileString(t, filepath.Join(dir, "models.json"))
	for _, want := range []string{`"aihub"`, `"api": "openai-completions"`, `"baseUrl": "https://aihub.1zz.one"`, `"id": "gpt-5"`, `"id": "gpt-5-mini"`, `"reasoning": true`} {
		if !strings.Contains(models, want) {
			t.Errorf("models.json missing %s:\n%s", want, models)
		}
	}
	if strings.Contains(models, "sk-test") {
		t.Error("models.json must not contain the API key")
	}
	auth := readFileString(t, filepath.Join(dir, "auth.json"))
	if !strings.Contains(auth, `"sk-test"`) {
		t.Errorf("auth.json = %s", auth)
	}
	if runtime.GOOS != "windows" {
		info, statErr := os.Stat(filepath.Join(dir, "auth.json"))
		if statErr != nil {
			t.Fatal(statErr)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Errorf("auth.json mode = %04o, want 0600", perm)
		}
	}
	settings := readFileString(t, filepath.Join(dir, "settings.json"))
	if !strings.Contains(settings, `"defaultProvider": "aihub"`) || !strings.Contains(settings, `"defaultModel": "gpt-5"`) {
		t.Errorf("settings.json = %s", settings)
	}
}

func TestModelsAddAppendVsReplace(t *testing.T) {
	dir := t.TempDir()
	base := []string{"models", "add", "--agent-dir", dir, "--protocol", "anthropic", "--provider", "p", "--model", "a", "--no-default"}
	if err, _, _ := runCommand(t, base, strings.NewReader("")); err != nil {
		t.Fatal(err)
	}
	appendArgs := append(append([]string{}, base...), "--model", "b")
	if err, _, _ := runCommand(t, appendArgs, strings.NewReader("")); err != nil {
		t.Fatal(err)
	}
	models := readFileString(t, filepath.Join(dir, "models.json"))
	if !strings.Contains(models, `"id": "a"`) || !strings.Contains(models, `"id": "b"`) {
		t.Fatalf("append lost a model:\n%s", models)
	}
	replaceArgs := []string{"models", "add", "--agent-dir", dir, "--protocol", "anthropic", "--provider", "p", "--model", "c", "--replace", "--no-default"}
	if err, _, _ := runCommand(t, replaceArgs, strings.NewReader("")); err != nil {
		t.Fatal(err)
	}
	models = readFileString(t, filepath.Join(dir, "models.json"))
	if !strings.Contains(models, `"id": "c"`) || strings.Contains(models, `"id": "a"`) {
		t.Fatalf("replace kept old models:\n%s", models)
	}
	// --no-default must not create settings.json.
	if _, err := os.Stat(filepath.Join(dir, "settings.json")); !os.IsNotExist(err) {
		t.Errorf("settings.json written despite --no-default (err %v)", err)
	}
}

func TestModelsAddDryRun(t *testing.T) {
	dir := t.TempDir()
	err, out, _ := runCommand(t, []string{
		"models", "add", "--agent-dir", dir, "--protocol", "openai-responses", "--model", "gpt-5",
		"--api-key", "sk-test", "--dry-run",
	}, strings.NewReader(""))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "would write") {
		t.Errorf("output = %q", out.String())
	}
	for _, name := range []string{"models.json", "auth.json", "settings.json"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Errorf("%s written despite --dry-run", name)
		}
	}
}

func TestModelsAddAPIKeyStdinAndErrors(t *testing.T) {
	dir := t.TempDir()
	err, _, _ := runCommand(t, []string{
		"models", "add", "--agent-dir", dir, "--protocol", "openai-chat", "--model", "m", "--api-key-stdin",
	}, strings.NewReader("sk-stdin\n"))
	if err != nil {
		t.Fatal(err)
	}
	if auth := readFileString(t, filepath.Join(dir, "auth.json")); !strings.Contains(auth, `"sk-stdin"`) {
		t.Errorf("auth.json = %s", auth)
	}

	err, _, _ = runCommand(t, []string{"models", "add", "--agent-dir", dir, "--model", "m"}, strings.NewReader(""))
	if err == nil || !strings.Contains(err.Error(), "--protocol is required") {
		t.Errorf("err = %v", err)
	}
	err, _, _ = runCommand(t, []string{"models", "add", "--agent-dir", dir, "--protocol", "openai-chat"}, strings.NewReader(""))
	if err == nil || !strings.Contains(err.Error(), "at least one --model") {
		t.Errorf("err = %v", err)
	}
	err, _, _ = runCommand(t, []string{"models", "add", "--agent-dir", dir, "--protocol", "openai-chat", "--model", "m", "--api-key-stdin"}, strings.NewReader(""))
	if err == nil || !strings.Contains(err.Error(), "empty key") {
		t.Errorf("err = %v", err)
	}
	err, _, _ = runCommand(t, []string{"models", "add", "--agent-dir", dir, "--protocol", "openai-chat", "--model", "m", "--api-key", "k", "--api-key-stdin"}, strings.NewReader("k\n"))
	if err == nil || !strings.Contains(err.Error(), "either --api-key or --api-key-stdin") {
		t.Errorf("err = %v", err)
	}
}

func TestModelsAddGolden(t *testing.T) {
	dir := t.TempDir()
	err, out, _ := runCommand(t, []string{
		"models", "add", "--agent-dir", dir,
		"--protocol", "openai-chat", "--base-url", "https://api.openai.com/v1",
		"--model", "gpt-5", "--api-key", "sk-test",
	}, strings.NewReader(""))
	if err != nil {
		t.Fatal(err)
	}
	got := strings.ReplaceAll(out.String(), dir, "$TMP")
	got = filepath.ToSlash(got)
	compareGolden(t, filepath.Join("testdata", "models-add.golden"), got)
}

func TestSetupWizardScripted(t *testing.T) {
	dir := t.TempDir()
	input := strings.Join([]string{
		"2",                        // protocol: OpenAI Chat Completions
		"https://aihub.1zz.one/v1", // base URL (normalized)
		"",                         // provider id: derived
		"gpt-5, gpt-5-mini",        // model ids
		"",                         // end of model ids
		"sk-test",                  // API key
		"y",                        // set as default
		"y",                        // write
	}, "\n") + "\n"
	// Drive the wizard itself; cmdSetup requires a real terminal.
	var out bytes.Buffer
	spec, confirmed, err := runSetupWizard(strings.NewReader(input), &out, dir)
	if err != nil {
		t.Fatalf("wizard: %v\n%s", err, out.String())
	}
	if !confirmed {
		t.Fatalf("wizard did not confirm:\n%s", out.String())
	}
	if spec.ProviderID != "aihub" || spec.BaseURL != "https://aihub.1zz.one" {
		t.Errorf("spec = %+v", spec)
	}
	if len(spec.ModelIDs) != 2 || spec.ModelIDs[0] != "gpt-5" || spec.ModelIDs[1] != "gpt-5-mini" {
		t.Errorf("models = %v", spec.ModelIDs)
	}
	if !spec.SetDefault || spec.APIKey != "sk-test" || !spec.Reasoning {
		t.Errorf("spec = %+v", spec)
	}
	report, err := applyProviderSpec(dir, spec)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if len(report) == 0 {
		t.Error("empty report")
	}
	settings := readFileString(t, filepath.Join(dir, "settings.json"))
	if !strings.Contains(settings, `"defaultProvider": "aihub"`) || !strings.Contains(settings, `"defaultModel": "gpt-5"`) {
		t.Errorf("settings.json = %s", settings)
	}
	if auth := readFileString(t, filepath.Join(dir, "auth.json")); !strings.Contains(auth, `"sk-test"`) {
		t.Errorf("auth.json = %s", auth)
	}
	if models := readFileString(t, filepath.Join(dir, "models.json")); !strings.Contains(models, `"reasoning": true`) {
		t.Errorf("wizard models.json = %s", models)
	}
	if !strings.Contains(out.String(), "note:") || !strings.Contains(out.String(), "write these files?") {
		t.Errorf("wizard output:\n%s", out.String())
	}
}

func TestSetupWizardExistingProviderAsks(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "models.json"),
		[]byte(`{"providers":{"p":{"api":"anthropic-messages","baseUrl":"https://p.invalid","models":[{"id":"a"}]}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	input := strings.Join([]string{"1", "https://p.invalid", "p", "2", "b", "", "", "n", "y"}, "\n") + "\n"
	spec, confirmed, err := runSetupWizard(strings.NewReader(input), &out, dir)
	if err != nil {
		t.Fatalf("wizard: %v\n%s", err, out.String())
	}
	if !confirmed || spec.ReplaceModels {
		t.Errorf("spec = %+v confirmed = %v", spec, confirmed)
	}
	if _, err := applyProviderSpec(dir, spec); err != nil {
		t.Fatal(err)
	}
	models := readFileString(t, filepath.Join(dir, "models.json"))
	if !strings.Contains(models, `"id": "a"`) || !strings.Contains(models, `"id": "b"`) {
		t.Errorf("append branch lost models:\n%s", models)
	}
	if !strings.Contains(out.String(), `provider "p" already exists`) {
		t.Errorf("output:\n%s", out.String())
	}

	// The replace branch drops the old list.
	input = strings.Join([]string{"1", "https://p.invalid", "p", "1", "z", "", "", "n", "y"}, "\n") + "\n"
	spec, confirmed, err = runSetupWizard(strings.NewReader(input), &out, dir)
	if err != nil || !confirmed || !spec.ReplaceModels {
		t.Fatalf("replace branch: spec = %+v confirmed = %v err = %v", spec, confirmed, err)
	}
	if _, err := applyProviderSpec(dir, spec); err != nil {
		t.Fatal(err)
	}
	models = readFileString(t, filepath.Join(dir, "models.json"))
	if strings.Contains(models, `"id": "a"`) || !strings.Contains(models, `"id": "z"`) {
		t.Errorf("replace branch kept models:\n%s", models)
	}
}

func TestSetupWizardAbort(t *testing.T) {
	dir := t.TempDir()
	input := strings.Join([]string{"1", "", "", "m", "", "sk", "y", "n"}, "\n") + "\n"
	var out bytes.Buffer
	spec, confirmed, err := runSetupWizard(strings.NewReader(input), &out, dir)
	if err != nil {
		t.Fatalf("wizard: %v\n%s", err, out.String())
	}
	if confirmed {
		t.Fatal("wizard should not confirm on n")
	}
	if spec.ProviderID == "" {
		t.Errorf("spec = %+v", spec)
	}
	for _, name := range []string{"models.json", "auth.json", "settings.json"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Errorf("%s written after abort", name)
		}
	}
}

func TestSetupWizardRequiresModel(t *testing.T) {
	var out bytes.Buffer
	input := strings.Join([]string{"1", "", "", "", "sk"}, "\n") + "\n"
	if _, _, err := runSetupWizard(strings.NewReader(input), &out, t.TempDir()); err == nil ||
		!strings.Contains(err.Error(), "at least one model id") {
		t.Fatalf("err = %v", err)
	}
}

func TestSetupNonTerminal(t *testing.T) {
	err, _, _ := runCommand(t, []string{"setup", "--agent-dir", t.TempDir()}, strings.NewReader(""))
	if err == nil || !strings.Contains(err.Error(), "interactive terminal") {
		t.Fatalf("err = %v", err)
	}
	if ExitCode(err) != 2 {
		t.Errorf("exit = %d", ExitCode(err))
	}
}

func TestModelsAddReasoningDefaultAndOptOut(t *testing.T) {
	dir := t.TempDir()
	if err, _, _ := runCommand(t, []string{
		"models", "add", "--agent-dir", dir, "--protocol", "openai-chat", "--provider", "p",
		"--model", "m1", "--no-default",
	}, strings.NewReader("")); err != nil {
		t.Fatal(err)
	}
	models := readFileString(t, filepath.Join(dir, "models.json"))
	if !strings.Contains(models, `"id": "m1"`) || !strings.Contains(models, `"reasoning": true`) {
		t.Fatalf("new model entry should carry reasoning: true:\n%s", models)
	}
	// Opting out leaves the flag off for new entries and never rewrites an
	// existing one.
	if err, _, _ := runCommand(t, []string{
		"models", "add", "--agent-dir", dir, "--protocol", "openai-chat", "--provider", "q",
		"--model", "m2", "--no-reasoning", "--no-default",
	}, strings.NewReader("")); err != nil {
		t.Fatal(err)
	}
	models = readFileString(t, filepath.Join(dir, "models.json"))
	if strings.Contains(models, `"id": "m2"`) && strings.Count(models, `"reasoning": true`) != 1 {
		t.Fatalf("--no-reasoning should not mark m2:\n%s", models)
	}
}

func TestModelsAddMarksExistingModelReasoning(t *testing.T) {
	dir := t.TempDir()
	// The state the user hit: a hand-written model entry without reasoning.
	if err := os.WriteFile(filepath.Join(dir, "models.json"),
		[]byte(`{"providers":{"p":{"api":"anthropic-messages","baseUrl":"https://p.invalid","models":[{"id":"m"}]}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	err, out, _ := runCommand(t, []string{
		"models", "add", "--agent-dir", dir, "--protocol", "anthropic", "--provider", "p", "--model", "m",
	}, strings.NewReader(""))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `model "m": added "reasoning": true`) {
		t.Errorf("output = %q", out.String())
	}
	models := readFileString(t, filepath.Join(dir, "models.json"))
	if !strings.Contains(models, `"reasoning": true`) {
		t.Errorf("models.json = %s", models)
	}
}

func TestModelsAddReasoningFlag(t *testing.T) {
	dir := t.TempDir()
	if err, _, _ := runCommand(t, []string{
		"models", "add", "--agent-dir", dir, "--protocol", "openai-chat", "--model", "m", "--no-reasoning",
	}, strings.NewReader("")); err != nil {
		t.Fatal(err)
	}
	if models := readFileString(t, filepath.Join(dir, "models.json")); strings.Contains(models, "reasoning") {
		t.Errorf("--no-reasoning still wrote the field: %s", models)
	}
}
