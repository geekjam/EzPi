package cli

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geekjam/ezpi/internal/pi"
)

var updateGolden = flag.Bool("update", false, "rewrite golden files")

func testStreams(in io.Reader) (Streams, *bytes.Buffer, *bytes.Buffer) {
	out, errOut := &bytes.Buffer{}, &bytes.Buffer{}
	return Streams{In: in, Out: out, Err: errOut}, out, errOut
}

func runCommand(t *testing.T, args []string, in io.Reader) (error, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	streams, out, errOut := testStreams(in)
	err := Run(context.Background(), args, streams)
	return err, out, errOut
}

func compareGolden(t *testing.T, path, got string) {
	t.Helper()
	if *updateGolden {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Fatalf("output differs from %s:\n--- got ---\n%s\n--- want ---\n%s", path, got, want)
	}
}

func copyFixture(t *testing.T, src, dst string) {
	t.Helper()
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestExitCode(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want int
	}{
		{"nil", nil, 0},
		{"usage", ErrUsage, 2},
		{"not implemented", ErrNotImplemented, 2},
		{"config", ErrConfig, 2},
		{"no credentials", pi.ErrNoCredentials, 2},
		{"interrupted", context.Canceled, 130},
		{"runtime", errors.New("boom"), 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ExitCode(tt.err); got != tt.want {
				t.Fatalf("ExitCode = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestRunBareMessageIsInteractive(t *testing.T) {
	// `ezpi [message]` starts the TUI; without a terminal it must fail fast
	// instead of waiting for input.
	err, _, errOut := runCommand(t, []string{"frobnicate"}, nil)
	if !errors.Is(err, ErrUsage) {
		t.Fatalf("err = %v", err)
	}
	if ExitCode(err) != 2 {
		t.Fatalf("exit = %d", ExitCode(err))
	}
	if errOut.Len() != 0 {
		t.Fatalf("Run should not print errors itself: %q", errOut.String())
	}
}

func TestRunHelp(t *testing.T) {
	for _, args := range [][]string{{"help"}, {"--help"}, {"-h"}} {
		err, out, _ := runCommand(t, args, nil)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if !strings.Contains(out.String(), "Usage:") || !strings.Contains(out.String(), "ezpi doctor") ||
			!strings.Contains(out.String(), "ezpi env") {
			t.Fatalf("%v: help output missing usage: %q", args, out.String())
		}
	}
}

func TestRunVersion(t *testing.T) {
	for _, args := range [][]string{{"version"}, {"--version"}} {
		err, out, _ := runCommand(t, args, nil)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if strings.TrimSpace(out.String()) != "0.1.0-dev" {
			t.Fatalf("%v: version output = %q", args, out.String())
		}
	}
}

func TestRunResourceCommands(t *testing.T) {
	agentDir := t.TempDir()
	err, out, _ := runCommand(t, []string{"--agent-dir", agentDir, "skills"}, nil)
	if err != nil {
		t.Fatalf("skills: %v", err)
	}
	if !strings.Contains(out.String(), "no skills found") {
		t.Fatalf("skills output = %q", out.String())
	}

	// mcp without a subcommand is a usage error; an empty config lists nothing.
	err, _, _ = runCommand(t, []string{"--agent-dir", agentDir, "mcp"}, nil)
	if !errors.Is(err, ErrUsage) || ExitCode(err) != 2 {
		t.Fatalf("mcp: err = %v exit = %d", err, ExitCode(err))
	}
	err, out, _ = runCommand(t, []string{"--agent-dir", agentDir, "mcp", "list"}, nil)
	if err != nil {
		t.Fatalf("mcp list: %v", err)
	}
	if !strings.Contains(out.String(), "no MCP servers") {
		t.Fatalf("mcp list output = %q", out.String())
	}

	// sessions is implemented; a missing subcommand is a usage error.
	err, _, _ = runCommand(t, []string{"sessions"}, nil)
	if !errors.Is(err, ErrUsage) {
		t.Fatalf("sessions: err = %v", err)
	}
	if ExitCode(err) != 2 {
		t.Fatalf("sessions: exit = %d", ExitCode(err))
	}
}

func TestRunAuthRequiresSubcommand(t *testing.T) {
	err, _, _ := runCommand(t, []string{"auth"}, nil)
	if !errors.Is(err, ErrUsage) {
		t.Fatalf("err = %v", err)
	}
}

func TestRunModelsMissingConfig(t *testing.T) {
	dir := t.TempDir()
	err, _, _ := runCommand(t, []string{"models", "--agent-dir", dir}, nil)
	if !errors.Is(err, ErrConfig) {
		t.Fatalf("err = %v", err)
	}
	if ExitCode(err) != 2 {
		t.Fatalf("exit = %d", ExitCode(err))
	}
}

func TestRunGlobalFlagsBeforeCommand(t *testing.T) {
	dir := t.TempDir()
	copyFixture(t, filepath.Join("..", "..", "testdata", "models", "custom-provider.json"), filepath.Join(dir, "models.json"))
	for _, args := range [][]string{
		{"models", "--agent-dir", dir},
		{"--agent-dir", dir, "models"},
	} {
		err, out, _ := runCommand(t, args, nil)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if !strings.Contains(out.String(), "claude-sonnet-5") {
			t.Fatalf("%v: output = %q", args, out.String())
		}
	}
}

func TestRunModelsUnexpectedArgument(t *testing.T) {
	err, _, _ := runCommand(t, []string{"models", "extra"}, nil)
	if !errors.Is(err, ErrUsage) {
		t.Fatalf("err = %v", err)
	}
}

func TestRunDoctorHelp(t *testing.T) {
	err, out, _ := runCommand(t, []string{"doctor", "--help"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Usage: ezpi doctor") {
		t.Fatalf("output = %q", out.String())
	}
}
