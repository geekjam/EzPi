package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/geekjam/ezpi/internal/config"
	"github.com/geekjam/ezpi/internal/pi"
)

// doctorFixture builds an agent directory with every file doctor inspects.
func doctorFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	copyFixture(t, filepath.Join("..", "..", "testdata", "models", "custom-provider.json"), filepath.Join(dir, "models.json"))

	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	shell := filepath.Join(binDir, "bash")
	if err := os.WriteFile(shell, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	settings := fmt.Sprintf(`{
  "defaultProvider": "anthropic-proxy",
  "defaultModel": "claude-sonnet-5",
  "defaultThinkingLevel": "high",
  "defaultTools": ["+codemode"],
  "packages": ["npm:@juicesharp/rpiv-ask-user-question"],
  "shellPath": %q
}
`, shell)
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(settings), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "auth.json"), []byte(`{"local":{"type":"api_key","key":"$LOCAL_KEY"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func normalizeDoctorOutput(output, root string) string {
	output = strings.ReplaceAll(output, root, "$TMP")
	if cwd, err := os.Getwd(); err == nil {
		output = strings.ReplaceAll(output, cwd, "$CWD")
		// Session directory names encode cwd by replacing separators with '-'.
		output = strings.ReplaceAll(output, pi.SessionDirName(cwd), "--$CWD--")
	}
	return filepath.ToSlash(output)
}

func TestDoctorGolden(t *testing.T) {
	dir := doctorFixture(t)
	err, out, _ := runCommand(t, []string{"doctor", "--agent-dir", dir}, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := normalizeDoctorOutput(out.String(), dir)
	compareGolden(t, filepath.Join("testdata", "doctor.golden"), got)
}

func TestDoctorReportsProblems(t *testing.T) {
	dir := t.TempDir()
	err, out, _ := runCommand(t, []string{"doctor", "--agent-dir", dir}, nil)
	if err == nil {
		t.Fatal("expected doctor to report problems")
	}
	if ExitCode(err) != 1 {
		t.Fatalf("exit = %d", ExitCode(err))
	}
	output := out.String()
	if !strings.Contains(output, "models.json") || !strings.Contains(output, "error") {
		t.Fatalf("output = %q", output)
	}
}

func TestDoctorUnsupportedAPI(t *testing.T) {
	dir := doctorFixture(t)
	copyFixture(t, filepath.Join("..", "..", "testdata", "models", "unsupported-api.json"), filepath.Join(dir, "models.json"))

	err, out, _ := runCommand(t, []string{"doctor", "--agent-dir", dir}, nil)
	if err == nil {
		t.Fatal("expected doctor to report problems")
	}
	if !strings.Contains(out.String(), "unsupported api") {
		t.Fatalf("output = %q", out.String())
	}
}

func TestDoctorHintsLegacyPiAgentDir(t *testing.T) {
	home := t.TempDir()
	if runtime.GOOS == "windows" {
		t.Setenv("USERPROFILE", home)
	} else {
		t.Setenv("HOME", home)
	}
	if err := os.MkdirAll(filepath.Join(home, ".ezpi"), 0o755); err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(home, ".pi", "agent")
	if err := os.MkdirAll(legacy, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacy, "settings.json"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, out, _ := runCommand(t, []string{"doctor"}, nil)
	output := filepath.ToSlash(out.String())
	if !strings.Contains(output, "ezpi init --from-pi") || !strings.Contains(output, ".pi/agent") {
		t.Fatalf("output = %q", output)
	}
}

func TestDoctorMissingAgentDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "does-not-exist")
	err, out, _ := runCommand(t, []string{"doctor", "--agent-dir", dir}, nil)
	if err == nil {
		t.Fatal("expected an error")
	}
	if !strings.Contains(out.String(), "missing") {
		t.Fatalf("output = %q", out.String())
	}
}

func TestNonBashTools(t *testing.T) {
	got := nonBashTools([]string{"+codemode", "-bash", "read", "+bash"})
	want := []string{"codemode", "read"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("nonBashTools = %v, want %v", got, want)
	}
}

func TestDetectShellSettingsPath(t *testing.T) {
	settings := loadSettingsForTest(t, `{"shellPath":"/custom/bash"}`)
	path, source := detectShell(settings)
	if path != "/custom/bash" || source != "settings.shellPath" {
		t.Fatalf("detectShell = %q %q", path, source)
	}
}

func TestDetectShellFromPath(t *testing.T) {
	binDir := t.TempDir()
	name := "bash"
	if filepath.Separator == '\\' {
		name = "bash.exe"
	}
	shellPath := filepath.Join(binDir, name)
	if err := os.WriteFile(shellPath, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)
	t.Setenv("ProgramFiles", t.TempDir())
	t.Setenv("ProgramFiles(x86)", t.TempDir())

	path, source := detectShell(nil)
	if source != "PATH" {
		t.Fatalf("source = %q (path %q)", source, path)
	}
	if path != shellPath {
		t.Fatalf("path = %q, want %q", path, shellPath)
	}
}

func loadSettingsForTest(t *testing.T, content string) *config.Settings {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	settings, err := loadSettings(dir)
	if err != nil {
		t.Fatal(err)
	}
	return settings
}
