package cli

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestModelsGolden(t *testing.T) {
	dir := t.TempDir()
	copyFixture(t, filepath.Join("..", "..", "testdata", "models", "custom-provider.json"), filepath.Join(dir, "models.json"))

	err, out, _ := runCommand(t, []string{"models", "--agent-dir", dir}, nil)
	if err != nil {
		t.Fatal(err)
	}
	compareGolden(t, filepath.Join("testdata", "models.golden"), out.String())
}

func TestModelsProviderFilter(t *testing.T) {
	dir := t.TempDir()
	copyFixture(t, filepath.Join("..", "..", "testdata", "models", "custom-provider.json"), filepath.Join(dir, "models.json"))

	err, out, _ := runCommand(t, []string{"models", "--provider", "local", "--agent-dir", dir}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "llama-3.1-8b") {
		t.Fatalf("output = %q", out.String())
	}
	if strings.Contains(out.String(), "claude-sonnet-5") {
		t.Fatalf("filter leaked other providers: %q", out.String())
	}
}

func TestModelsUnknownProvider(t *testing.T) {
	dir := t.TempDir()
	copyFixture(t, filepath.Join("..", "..", "testdata", "models", "custom-provider.json"), filepath.Join(dir, "models.json"))

	err, _, _ := runCommand(t, []string{"models", "--provider", "nope", "--agent-dir", dir}, nil)
	if err == nil || !strings.Contains(err.Error(), `unknown provider "nope"`) {
		t.Fatalf("err = %v", err)
	}
}

func TestModelsUnsupportedAPI(t *testing.T) {
	dir := t.TempDir()
	copyFixture(t, filepath.Join("..", "..", "testdata", "models", "unsupported-api.json"), filepath.Join(dir, "models.json"))

	err, _, _ := runCommand(t, []string{"models", "--agent-dir", dir}, nil)
	if err == nil || !strings.Contains(err.Error(), "unsupported api") {
		t.Fatalf("err = %v", err)
	}
	if ExitCode(err) != 2 {
		t.Fatalf("exit = %d", ExitCode(err))
	}
}
