package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/geekjam/ezpi/internal/config"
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
		"--model", "gpt-5", "--api-key", "sk-test", "--context-window", "285k",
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
		"gpt-5, gpt-5-mini",        // first model id (comma list)
		"n",                        // add another model id? default is no
		"",                         // context window: default (385k)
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
	input := strings.Join([]string{"1", "https://p.invalid", "p", "2", "b", "n", "", "", "n", "y"}, "\n") + "\n"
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
	input = strings.Join([]string{"1", "https://p.invalid", "p", "1", "z", "n", "", "", "n", "y"}, "\n") + "\n"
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
	input := strings.Join([]string{"1", "", "", "m", "n", "", "sk", "y", "n"}, "\n") + "\n"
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

func TestSetupWizardModelIDsYesNo(t *testing.T) {
	// Each model id is its own question; the follow-up "add another model id?"
	// defaults to no, so a single model needs no terminator line.
	var out bytes.Buffer
	input := strings.Join([]string{"1", "", "", "a", "y", "b", "y", "c,d", "", "", "", "n", "y"}, "\n") + "\n"
	spec, confirmed, err := runSetupWizard(strings.NewReader(input), &out, t.TempDir())
	if err != nil || !confirmed {
		t.Fatalf("wizard: err = %v confirmed = %v\n%s", err, confirmed, out.String())
	}
	want := []string{"a", "b", "c", "d"}
	if strings.Join(spec.ModelIDs, ",") != strings.Join(want, ",") {
		t.Errorf("models = %v, want %v", spec.ModelIDs, want)
	}
	if !strings.Contains(out.String(), "add another model id? [y/N]: ") {
		t.Errorf("wizard output:\n%s", out.String())
	}

	// An empty answer to the follow-up takes the default (no) and ends the list.
	out.Reset()
	input = strings.Join([]string{"1", "", "", "solo", "", "", "", "n", "y"}, "\n") + "\n"
	spec, confirmed, err = runSetupWizard(strings.NewReader(input), &out, t.TempDir())
	if err != nil || !confirmed {
		t.Fatalf("wizard: err = %v confirmed = %v\n%s", err, confirmed, out.String())
	}
	if len(spec.ModelIDs) != 1 || spec.ModelIDs[0] != "solo" {
		t.Errorf("models = %v, want [solo]", spec.ModelIDs)
	}

	// Anything that is not y/n is a usage error, not a silent "no".
	out.Reset()
	input = strings.Join([]string{"1", "", "", "m", "maybe"}, "\n") + "\n"
	if _, _, err := runSetupWizard(strings.NewReader(input), &out, t.TempDir()); err == nil ||
		!strings.Contains(err.Error(), "expected y or n") {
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

func TestParseContextWindow(t *testing.T) {
	cases := map[string]int{
		"":        0,
		"   ":     0,
		"285k":    285000,
		"285K":    285000,
		" 385k  ": 385000,
		"385k":    385000,
		"285000":  285000,
		"385000":  385000,
		"1":       1,
	}
	for input, want := range cases {
		got, err := parseContextWindow(input)
		if err != nil {
			t.Errorf("%q: %v", input, err)
			continue
		}
		if got != want {
			t.Errorf("%q = %d, want %d", input, got, want)
		}
	}
	for _, bad := range []string{"0", "abc", "999k", "-1", "285kb", "1.5k"} {
		if _, err := parseContextWindow(bad); err == nil || !strings.Contains(err.Error(), "unknown context window") {
			t.Errorf("%q: err = %v", bad, err)
		}
	}
}

func TestResolveContextWindowChoice(t *testing.T) {
	cases := map[string]int{
		"1":      385000,
		"2":      285000,
		"3":      0,
		"285k":   285000,
		"385k":   385000,
		"285000": 285000,
		"none":   0,
		"off":    0,
	}
	for input, want := range cases {
		got, err := resolveContextWindowChoice(input)
		if err != nil {
			t.Errorf("%q: %v", input, err)
			continue
		}
		if got != want {
			t.Errorf("%q = %d, want %d", input, got, want)
		}
	}
	if _, err := resolveContextWindowChoice("9"); err == nil || !strings.Contains(err.Error(), "unknown context window") {
		t.Errorf("err = %v", err)
	}
}

func TestSetupWizardContextWindow(t *testing.T) {
	// Menu 1 is the 385k preset (the default); the compaction budget matches
	// the built-in defaults, so settings.json needs no token overrides.
	dir := t.TempDir()
	var out bytes.Buffer
	input := strings.Join([]string{"1", "", "", "m", "n", "1", "", "n", "y"}, "\n") + "\n"
	spec, confirmed, err := runSetupWizard(strings.NewReader(input), &out, dir)
	if err != nil {
		t.Fatalf("wizard: %v\n%s", err, out.String())
	}
	if !confirmed || spec.ContextWindow != 385000 {
		t.Fatalf("spec = %+v confirmed = %v", spec, confirmed)
	}
	if _, err := applyProviderSpec(dir, spec); err != nil {
		t.Fatal(err)
	}
	if models := readFileString(t, filepath.Join(dir, "models.json")); !strings.Contains(models, `"contextWindow": 385000`) {
		t.Errorf("models.json = %s", models)
	}
	if models := readFileString(t, filepath.Join(dir, "models.json")); strings.Count(models, `"maxTokens": 65536`) != 1 {
		t.Errorf("385k preset did not write maxTokens:\n%s", models)
	}
	if !strings.Contains(out.String(), "385k (385000 tokens)") || !strings.Contains(out.String(), "maxTokens 65536 (models.json)") {
		t.Errorf("wizard output:\n%s", out.String())
	}
	// The 385k preset's compaction budget equals the built-in defaults, so a
	// pristine directory needs no settings.json write at all.
	if _, err := os.Stat(filepath.Join(dir, "settings.json")); !os.IsNotExist(err) {
		t.Errorf("settings.json written although the 385k budget matches the defaults (err %v)", err)
	}

	// The default answer (an empty line) is the first preset, 385k.
	out.Reset()
	dir = t.TempDir()
	input = strings.Join([]string{"1", "", "", "m", "n", "", "", "n", "y"}, "\n") + "\n"
	spec, confirmed, err = runSetupWizard(strings.NewReader(input), &out, dir)
	if err != nil || !confirmed {
		t.Fatalf("default: spec = %+v err = %v\n%s", spec, err, out.String())
	}
	if spec.ContextWindow != 385000 {
		t.Errorf("default choice = %d, want 385000", spec.ContextWindow)
	}
	if _, err := applyProviderSpec(dir, spec); err != nil {
		t.Fatal(err)
	}
	if models := readFileString(t, filepath.Join(dir, "models.json")); !strings.Contains(models, `"contextWindow": 385000`) {
		t.Errorf("models.json = %s", models)
	}
	if !strings.Contains(out.String(), "385k (385000 tokens)") {
		t.Errorf("wizard output:\n%s", out.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "settings.json")); !os.IsNotExist(err) {
		t.Errorf("settings.json written although the 385k budget matches the defaults (err %v)", err)
	}

	// Menu 2 is the 285k preset with its own compaction budget.
	out.Reset()
	dir = t.TempDir()
	input = strings.Join([]string{"1", "", "", "m", "n", "2", "", "n", "y"}, "\n") + "\n"
	spec, confirmed, err = runSetupWizard(strings.NewReader(input), &out, dir)
	if err != nil || !confirmed || spec.ContextWindow != 285000 {
		t.Fatalf("285k: spec = %+v confirmed = %v err = %v\n%s", spec, confirmed, err, out.String())
	}
	if _, err := applyProviderSpec(dir, spec); err != nil {
		t.Fatal(err)
	}
	if models := readFileString(t, filepath.Join(dir, "models.json")); !strings.Contains(models, `"contextWindow": 285000`) {
		t.Errorf("models.json = %s", models)
	}
	if models := readFileString(t, filepath.Join(dir, "models.json")); strings.Count(models, `"maxTokens": 32768`) != 1 {
		t.Errorf("285k preset did not write maxTokens:\n%s", models)
	}
	if !strings.Contains(out.String(), "285k (285000 tokens)") || !strings.Contains(out.String(), "maxTokens 32768 (models.json)") {
		t.Errorf("wizard output:\n%s", out.String())
	}
	if settings := readFileString(t, filepath.Join(dir, "settings.json")); !strings.Contains(settings, `"reserveTokens": 49152`) || !strings.Contains(settings, `"keepRecentTokens": 24576`) {
		t.Errorf("settings.json = %s", settings)
	}
}

func TestSetupWizardCompactionOverwritesAndKeepsKeys(t *testing.T) {
	dir := t.TempDir()
	// Existing compaction values and neighbouring keys; the preset replaces the
	// two token keys and leaves the rest alone.
	if err := os.WriteFile(filepath.Join(dir, "settings.json"),
		[]byte(`{"compaction":{"enabled":false,"reserveTokens":65536,"keepRecentTokens":65536},"theme":"dark"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	// Not the default model ("n") on purpose: compaction is still written.
	// Menu 2 is 285k, which differs from the 65536/65536 already in settings.json.
	input := strings.Join([]string{"1", "", "", "m", "n", "2", "", "n", "y"}, "\n") + "\n"
	spec, confirmed, err := runSetupWizard(strings.NewReader(input), &out, dir)
	if err != nil || !confirmed {
		t.Fatalf("wizard: %v %v\n%s", err, confirmed, out.String())
	}
	if spec.ContextWindow != 285000 || spec.SetDefault {
		t.Fatalf("spec = %+v", spec)
	}
	report, err := applyProviderSpec(dir, spec)
	if err != nil {
		t.Fatal(err)
	}
	settings := readFileString(t, filepath.Join(dir, "settings.json"))
	for _, want := range []string{`"reserveTokens": 49152`, `"keepRecentTokens": 24576`, `"enabled": false`, `"theme": "dark"`} {
		if !strings.Contains(settings, want) {
			t.Errorf("settings.json missing %s:\n%s", want, settings)
		}
	}
	if strings.Contains(settings, "defaultProvider") {
		t.Errorf("settings.json gained a default model on n:\n%s", settings)
	}
	joined := strings.Join(report, "\n")
	if !strings.Contains(joined, "compaction.reserveTokens 65536 -> 49152") || !strings.Contains(joined, "compaction.keepRecentTokens 65536 -> 24576") {
		t.Errorf("report = %v", report)
	}

	// Re-running with the same preset changes nothing and writes nothing.
	again, err := applyProviderSpec(dir, spec)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(again, "\n"), "compaction.") {
		t.Errorf("report = %v", again)
	}
}

func TestSetupWizardCustomWindowLeavesCompaction(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"),
		[]byte(`{"compaction":{"reserveTokens":65536,"keepRecentTokens":65536}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	// A plain token count has no preset, so compaction stays as it is.
	input := strings.Join([]string{"1", "", "", "m", "n", "300000", "", "n", "y"}, "\n") + "\n"
	spec, confirmed, err := runSetupWizard(strings.NewReader(input), &out, dir)
	if err != nil || !confirmed || spec.ContextWindow != 300000 {
		t.Fatalf("wizard: spec = %+v err = %v\n%s", spec, err, out.String())
	}
	report, err := applyProviderSpec(dir, spec)
	if err != nil {
		t.Fatal(err)
	}
	settings := readFileString(t, filepath.Join(dir, "settings.json"))
	if settings != `{"compaction":{"reserveTokens":65536,"keepRecentTokens":65536}}` {
		t.Errorf("settings.json was rewritten: %s", settings)
	}
	if !strings.Contains(out.String(), "unchanged (settings.json)") {
		t.Errorf("wizard output:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "maxTokens default (65536)") {
		t.Errorf("wizard output:\n%s", out.String())
	}
	if strings.Contains(strings.Join(report, "\n"), "compaction.") {
		t.Errorf("report = %v", report)
	}
	if models := readFileString(t, filepath.Join(dir, "models.json")); strings.Contains(models, "maxTokens") {
		t.Errorf("custom window wrote maxTokens:\n%s", models)
	}
}

func TestSetupWizardContextWindowNotSet(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "models.json"),
		[]byte(`{"providers":{"p":{"api":"anthropic-messages","baseUrl":"https://p.invalid","models":[{"id":"old","contextWindow":200000}]}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	// Existing provider, append; "3" leaves the window unset.
	input := strings.Join([]string{"1", "https://p.invalid", "p", "2", "old", "y", "new", "n", "3", "", "n", "y"}, "\n") + "\n"
	spec, confirmed, err := runSetupWizard(strings.NewReader(input), &out, dir)
	if err != nil {
		t.Fatalf("wizard: %v\n%s", err, out.String())
	}
	if !confirmed || spec.ContextWindow != 0 {
		t.Fatalf("spec = %+v confirmed = %v", spec, confirmed)
	}
	if _, err := applyProviderSpec(dir, spec); err != nil {
		t.Fatal(err)
	}
	models := readFileString(t, filepath.Join(dir, "models.json"))
	if !strings.Contains(models, `"contextWindow": 200000`) {
		t.Errorf("existing window lost:\n%s", models)
	}
	if strings.Count(models, "contextWindow") != 1 {
		t.Errorf("unset choice wrote a window:\n%s", models)
	}
	if strings.Contains(models, "maxTokens") {
		t.Errorf("unset choice wrote maxTokens:\n%s", models)
	}
	if !strings.Contains(out.String(), "default (385000 tokens)") || !strings.Contains(out.String(), "maxTokens default (65536)") {
		t.Errorf("wizard output:\n%s", out.String())
	}
}

func TestSetupWizardContextWindowGapFill(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "models.json"),
		[]byte(`{"providers":{"p":{"api":"anthropic-messages","baseUrl":"https://p.invalid","models":[{"id":"old","contextWindow":200000},{"id":"bare"}]}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	input := strings.Join([]string{"1", "https://p.invalid", "p", "2", "old", "y", "bare", "n", "1", "", "n", "y"}, "\n") + "\n"
	spec, confirmed, err := runSetupWizard(strings.NewReader(input), &out, dir)
	if err != nil || !confirmed {
		t.Fatalf("wizard: %v %v\n%s", err, confirmed, out.String())
	}
	report, err := applyProviderSpec(dir, spec)
	if err != nil {
		t.Fatal(err)
	}
	models := readFileString(t, filepath.Join(dir, "models.json"))
	if !strings.Contains(models, `"contextWindow": 200000`) {
		t.Errorf("explicit window overwritten:\n%s", models)
	}
	if !strings.Contains(models, `"contextWindow": 385000`) {
		t.Errorf("entry without a window was not filled in:\n%s", models)
	}
	if strings.Count(models, `"maxTokens": 65536`) != 2 {
		t.Errorf("entries without maxTokens were not filled in:\n%s", models)
	}
	joined := strings.Join(report, "\n")
	for _, want := range []string{
		`model "bare": added "contextWindow": 385000`,
		`model "old": added "maxTokens": 65536`,
		`model "bare": added "maxTokens": 65536`,
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("report missing %s: %v", want, report)
		}
	}
}

func TestSetupWizardContextWindowInvalid(t *testing.T) {
	var out bytes.Buffer
	input := strings.Join([]string{"1", "", "", "m", "n", "abc", "sk", "y", "y"}, "\n") + "\n"
	if _, _, err := runSetupWizard(strings.NewReader(input), &out, t.TempDir()); err == nil ||
		!strings.Contains(err.Error(), "unknown context window") {
		t.Fatalf("err = %v", err)
	}
}

func TestModelsAddContextWindow(t *testing.T) {
	dir := t.TempDir()
	if err, _, _ := runCommand(t, []string{
		"models", "add", "--agent-dir", dir, "--protocol", "anthropic", "--provider", "p",
		"--model", "a", "--context-window", "385k", "--no-default",
	}, strings.NewReader("")); err != nil {
		t.Fatal(err)
	}
	if models := readFileString(t, filepath.Join(dir, "models.json")); !strings.Contains(models, `"contextWindow": 385000`) {
		t.Errorf("models.json = %s", models)
	}
	if models := readFileString(t, filepath.Join(dir, "models.json")); !strings.Contains(models, `"maxTokens": 65536`) {
		t.Errorf("385k preset did not write maxTokens:\n%s", models)
	}

	// Adding a second model keeps the first window and fills in missing ones.
	if err, _, _ := runCommand(t, []string{
		"models", "add", "--agent-dir", dir, "--protocol", "anthropic", "--provider", "p",
		"--model", "a", "--model", "b", "--context-window", "285k", "--no-default",
	}, strings.NewReader("")); err != nil {
		t.Fatal(err)
	}
	models := readFileString(t, filepath.Join(dir, "models.json"))
	if strings.Count(models, `"contextWindow": 385000`) != 1 || strings.Count(models, `"contextWindow": 285000`) != 1 {
		t.Errorf("models.json = %s", models)
	}
	// The first model keeps its explicit 65536; the new one gets the 285k budget.
	if strings.Count(models, `"maxTokens": 65536`) != 1 || strings.Count(models, `"maxTokens": 32768`) != 1 {
		t.Errorf("maxTokens not paired with each window:\n%s", models)
	}

	// Without the flag nothing is written.
	dir2 := t.TempDir()
	if err, _, _ := runCommand(t, []string{
		"models", "add", "--agent-dir", dir2, "--protocol", "anthropic", "--provider", "p",
		"--model", "a", "--no-default",
	}, strings.NewReader("")); err != nil {
		t.Fatal(err)
	}
	if models := readFileString(t, filepath.Join(dir2, "models.json")); strings.Contains(models, "contextWindow") || strings.Contains(models, "maxTokens") {
		t.Errorf("models.json = %s", models)
	}
}

func TestModelsAddContextWindowInvalid(t *testing.T) {
	err, _, _ := runCommand(t, []string{
		"models", "add", "--agent-dir", t.TempDir(), "--protocol", "anthropic", "--model", "m",
		"--context-window", "abc",
	}, strings.NewReader(""))
	if err == nil || !strings.Contains(err.Error(), "unknown context window") {
		t.Fatalf("err = %v", err)
	}
	if ExitCode(err) != 2 {
		t.Errorf("exit = %d", ExitCode(err))
	}
}

func TestModelsAddCompaction(t *testing.T) {
	// 385k matches the built-in defaults, so a pristine directory needs no
	// settings.json write; an older settings.json is brought back in line.
	dir := t.TempDir()
	if err, _, _ := runCommand(t, []string{
		"models", "add", "--agent-dir", dir, "--protocol", "anthropic", "--provider", "p",
		"--model", "a", "--context-window", "385k", "--no-default",
	}, strings.NewReader("")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "settings.json")); !os.IsNotExist(err) {
		t.Errorf("settings.json written although the 385k budget matches the defaults (err %v)", err)
	}

	dirOld := t.TempDir()
	if err := os.WriteFile(filepath.Join(dirOld, "settings.json"),
		[]byte(`{"compaction":{"reserveTokens":32768,"keepRecentTokens":40000}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	err, out, _ := runCommand(t, []string{
		"models", "add", "--agent-dir", dirOld, "--protocol", "anthropic", "--provider", "p",
		"--model", "a", "--context-window", "385k", "--no-default",
	}, strings.NewReader(""))
	if err != nil {
		t.Fatal(err)
	}
	settings := readFileString(t, filepath.Join(dirOld, "settings.json"))
	if !strings.Contains(settings, `"reserveTokens": 65536`) || !strings.Contains(settings, `"keepRecentTokens": 32768`) {
		t.Errorf("settings.json = %s", settings)
	}
	if !strings.Contains(out.String(), "compaction.reserveTokens 32768 -> 65536") {
		t.Errorf("output = %q", out.String())
	}

	// --no-compaction keeps the window but leaves the compaction tokens alone.
	dir2 := t.TempDir()
	if err, _, _ := runCommand(t, []string{
		"models", "add", "--agent-dir", dir2, "--protocol", "anthropic", "--provider", "p",
		"--model", "a", "--context-window", "285k", "--no-compaction",
	}, strings.NewReader("")); err != nil {
		t.Fatal(err)
	}
	models := readFileString(t, filepath.Join(dir2, "models.json"))
	if !strings.Contains(models, `"contextWindow": 285000`) || !strings.Contains(models, `"maxTokens": 32768`) {
		t.Errorf("--no-compaction must keep the window/maxTokens pairing:\n%s", models)
	}
	if settings := readFileString(t, filepath.Join(dir2, "settings.json")); strings.Contains(settings, "compaction") {
		t.Errorf("settings.json gained compaction keys:\n%s", settings)
	}
	// The default model is still written, as before.
	if settings := readFileString(t, filepath.Join(dir2, "settings.json")); !strings.Contains(settings, `"defaultProvider": "p"`) {
		t.Errorf("settings.json = %s", settings)
	}

	// A custom token count has no preset and leaves compaction untouched.
	dir3 := t.TempDir()
	if err, _, _ := runCommand(t, []string{
		"models", "add", "--agent-dir", dir3, "--protocol", "anthropic", "--provider", "p",
		"--model", "a", "--context-window", "300000", "--no-default",
	}, strings.NewReader("")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir3, "settings.json")); !os.IsNotExist(err) {
		t.Errorf("settings.json written for a custom window (err %v)", err)
	}
	if models := readFileString(t, filepath.Join(dir3, "models.json")); strings.Contains(models, "maxTokens") {
		t.Errorf("custom window wrote maxTokens:\n%s", models)
	}
}

func TestModelsAddWritesVisionInput(t *testing.T) {
	dir := t.TempDir()
	if err, _, _ := runCommand(t, []string{
		"models", "add", "--agent-dir", dir, "--protocol", "openai-chat", "--provider", "p",
		"--model", "m1", "--no-default",
	}, strings.NewReader("")); err != nil {
		t.Fatal(err)
	}
	models := readFileString(t, filepath.Join(dir, "models.json"))
	if !strings.Contains(models, `"input"`) || !strings.Contains(models, `"image"`) {
		t.Fatalf("new model entry should carry input [text,image]:\n%s", models)
	}

	// --no-vision leaves the key off entirely.
	dir2 := t.TempDir()
	if err, _, _ := runCommand(t, []string{
		"models", "add", "--agent-dir", dir2, "--protocol", "openai-chat", "--provider", "p",
		"--model", "m1", "--no-vision", "--no-default",
	}, strings.NewReader("")); err != nil {
		t.Fatal(err)
	}
	if models := readFileString(t, filepath.Join(dir2, "models.json")); strings.Contains(models, `"input"`) {
		t.Errorf("--no-vision still wrote input:\n%s", models)
	}
}

func TestModelsAddAddsMissingVisionInput(t *testing.T) {
	dir := t.TempDir()
	// A hand-written entry without an "input" key gains it, with a note; an
	// explicit input is never overwritten.
	if err := os.WriteFile(filepath.Join(dir, "models.json"),
		[]byte(`{"providers":{"p":{"api":"anthropic-messages","baseUrl":"https://p.invalid","models":[{"id":"m"},{"id":"textonly","input":["text"]}]}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	err, out, _ := runCommand(t, []string{
		"models", "add", "--agent-dir", dir, "--protocol", "anthropic", "--provider", "p", "--model", "m", "--model", "textonly",
	}, strings.NewReader(""))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `model "m": added "input"`) {
		t.Errorf("output = %q", out.String())
	}
	if strings.Contains(out.String(), `model "textonly": added "input"`) {
		t.Errorf("explicit input was rewritten: %q", out.String())
	}
	models := readFileString(t, filepath.Join(dir, "models.json"))
	if !strings.Contains(models, `"image"`) {
		t.Errorf("models.json = %s", models)
	}
	if strings.Count(models, `"text"`) < 2 {
		t.Errorf("models.json = %s", models)
	}
	// The explicit text-only entry keeps ["text"] only.
	parsed, err := config.LoadModels(filepath.Join(dir, "models.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range parsed.Providers["p"].Models {
		switch m.ID {
		case "m":
			if len(m.Input) != 2 {
				t.Errorf("m input = %v", m.Input)
			}
		case "textonly":
			if len(m.Input) != 1 || m.Input[0] != "text" {
				t.Errorf("textonly input = %v", m.Input)
			}
		}
	}
}
