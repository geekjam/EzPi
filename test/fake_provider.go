// Package test contains end-to-end tests that drive the agent with a scripted
// fake provider and the real bash tool. They never touch the network.
package test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/geekjam/ezpi/internal/agent"
	"github.com/geekjam/ezpi/internal/provider"
	"github.com/geekjam/ezpi/internal/provider/fake"
	"github.com/geekjam/ezpi/internal/tool"
	"github.com/geekjam/ezpi/internal/tool/bash"
)

// resolveTestShell finds bash or skips the test with a clear message.
func resolveTestShell(t *testing.T) string {
	t.Helper()
	shell, err := bash.ResolveShell("", runtime.GOOS, os.Getenv, exec.LookPath)
	if err != nil {
		t.Skipf("bash is not available: %v", err)
	}
	return shell
}

// newTestAgent builds an agent with the fake provider and the real bash tool
// running in dir.
func newTestAgent(t *testing.T, p *fake.Provider, dir, shell string) *agent.Agent {
	t.Helper()
	bashTool, err := bash.New(bash.Config{
		ShellPath:      shell,
		Dir:            dir,
		DefaultTimeout: 30 * time.Second,
		MaxOutputChars: 65536,
		OutputsDir:     t.TempDir(),
	})
	if err != nil {
		t.Fatalf("bash.New: %v", err)
	}
	ag, err := agent.New(agent.Options{
		Provider: p,
		Tools:    tool.NewRegistry(bashTool),
		Model:    provider.Model{ID: "fake-model", API: "fake", MaxTokens: 4096},
		Session: agent.SessionInfo{
			Schema: 1, ID: "e2e-session",
			Path: filepath.Join(dir, "session.jsonl"), Version: 3,
		},
		Retry: agent.RetryPolicy{Enabled: true, MaxRetries: 1, BaseDelay: time.Millisecond},
	})
	if err != nil {
		t.Fatalf("agent.New: %v", err)
	}
	return ag
}
