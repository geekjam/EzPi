package bash

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func newTestBash(t *testing.T, mutate func(*Config)) *Bash {
	t.Helper()
	shell, err := ResolveShell("", runtime.GOOS, os.Getenv, exec.LookPath)
	if err != nil {
		t.Skipf("bash is not available: %v", err)
	}
	cfg := Config{
		ShellPath:      shell,
		Dir:            t.TempDir(),
		DefaultTimeout: 10 * time.Second,
		MaxOutputChars: 65536,
		Inject: map[string]string{
			"PI_SESSION_ID":      "session-1",
			"PI_PROVIDER":        "test-provider",
			"PI_MODEL":           "test-model",
			"PI_REASONING_LEVEL": "high",
			"AI_AGENT":           "ezpi",
			"EZPI_CODING_AGENT":  "true",
		},
	}
	if mutate != nil {
		mutate(&cfg)
	}
	b, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return b
}

func TestEcho(t *testing.T) {
	b := newTestBash(t, nil)
	result, err := b.Call(context.Background(), map[string]any{"command": "echo hello"})
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if result.Text != "hello\n" {
		t.Errorf("text = %q", result.Text)
	}
	if result.IsError || result.ExitCode != 0 {
		t.Errorf("result = %+v", result)
	}
}

func TestNonZeroExit(t *testing.T) {
	b := newTestBash(t, nil)
	result, err := b.Call(context.Background(), map[string]any{"command": "echo oops; exit 3"})
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if !result.IsError || result.ExitCode != 3 {
		t.Errorf("result = %+v", result)
	}
	if !strings.Contains(result.Text, "oops") || !strings.Contains(result.Text, "[exit code 3]") {
		t.Errorf("text = %q", result.Text)
	}
}

func TestCancelReturnsPromptly(t *testing.T) {
	b := newTestBash(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(100 * time.Millisecond)
		cancel()
	}()

	start := time.Now()
	result, err := b.Call(ctx, map[string]any{"command": "sleep 60"})
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if elapsed > 5*time.Second {
		t.Fatalf("cancel took %v", elapsed)
	}
	if !result.IsError || result.ExitCode != -1 {
		t.Errorf("result = %+v", result)
	}
	if !strings.Contains(result.Text, "[interrupted: context canceled]") {
		t.Errorf("text = %q", result.Text)
	}
}

func TestCancelKeepsOutput(t *testing.T) {
	b := newTestBash(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(200 * time.Millisecond)
		cancel()
	}()

	result, err := b.Call(ctx, map[string]any{"command": "echo before; sleep 60"})
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if !strings.HasPrefix(result.Text, "before\n") {
		t.Errorf("captured output was dropped: %q", result.Text)
	}
}

// TestCancelWithBackgroundChildDoesNotHang pins the deadlock this task fixes: a
// killed bash whose grandchild keeps stdout/stderr open made Wait block until
// EOF, so the tool call never returned (Standards.md §6 "超时").
func TestCancelWithBackgroundChildDoesNotHang(t *testing.T) {
	commands := map[string]string{
		"background job": "sleep 30 & sleep 30",
		"subshell":       "(sleep 30)",
	}
	for name, command := range commands {
		t.Run(name, func(t *testing.T) {
			b := newTestBash(t, nil)
			ctx, cancel := context.WithCancel(context.Background())
			go func() {
				time.Sleep(100 * time.Millisecond)
				cancel()
			}()

			start := time.Now()
			result, err := b.Call(ctx, map[string]any{"command": command})
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("Call: %v", err)
			}
			if elapsed > 5*time.Second {
				t.Fatalf("cancel hung for %v", elapsed)
			}
			if !result.IsError || !strings.Contains(result.Text, "[interrupted: context canceled]") {
				t.Errorf("result = %+v", result)
			}
		})
	}
}

func TestTimeoutKillsBackgroundChild(t *testing.T) {
	b := newTestBash(t, nil)
	start := time.Now()
	result, err := b.Call(context.Background(), map[string]any{
		"command": "sleep 30 & wait", "timeout_s": float64(1),
	})
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if elapsed > 5*time.Second {
		t.Fatalf("timeout took %v", elapsed)
	}
	if !result.IsError || !strings.Contains(result.Text, "[timeout after 1s]") {
		t.Errorf("result = %+v", result)
	}
}

func TestTimeout(t *testing.T) {
	b := newTestBash(t, nil)
	start := time.Now()
	result, err := b.Call(context.Background(), map[string]any{
		"command": "sleep 5", "timeout_s": float64(1),
	})
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if !result.IsError || !strings.Contains(result.Text, "[timeout after 1s]") {
		t.Errorf("result = %+v", result)
	}
	if elapsed > 4*time.Second {
		t.Errorf("timeout took %v", elapsed)
	}
}

func TestTruncation(t *testing.T) {
	b := newTestBash(t, func(c *Config) { c.MaxOutputChars = 1000 })
	result, err := b.Call(context.Background(), map[string]any{"command": "seq 1 20000"})
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if !strings.Contains(result.Text, "[truncated") {
		t.Errorf("missing truncation marker: %q", result.Text[:min(200, len(result.Text))])
	}
	if !strings.HasPrefix(result.Text, "1\n2\n") {
		t.Errorf("head lost: %q", result.Text[:20])
	}
	if !strings.Contains(result.Text, "20000") {
		t.Errorf("tail lost: %q", result.Text[len(result.Text)-30:])
	}
	if len(result.Text) > 1500 {
		t.Errorf("truncated output is %d chars", len(result.Text))
	}
}

func TestDetached(t *testing.T) {
	outputs := t.TempDir()
	b := newTestBash(t, func(c *Config) { c.OutputsDir = outputs })
	result, err := b.Call(context.Background(), map[string]any{
		"command": "echo started; sleep 1; echo finished", "detached": true,
	})
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if !result.Detached || result.PID <= 0 || result.LogPath == "" {
		t.Fatalf("result = %+v", result)
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(result.LogPath)
		if err == nil && strings.Contains(string(data), "finished") {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	data, _ := os.ReadFile(result.LogPath)
	t.Fatalf("detached log never completed: %q", string(data))
}

func TestEnvPolicyAndInjection(t *testing.T) {
	t.Setenv("MY_SECRET_TOKEN", "hunter2")
	b := newTestBash(t, nil)
	result, err := b.Call(context.Background(), map[string]any{
		"command": `printf '%s:%s:%s:%s' "$PI_MODEL" "$PI_SESSION_ID" "$AI_AGENT" "${MY_SECRET_TOKEN}"`,
	})
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if result.Text != "test-model:session-1:ezpi:" {
		t.Errorf("text = %q", result.Text)
	}

	allowing := newTestBash(t, func(c *Config) {
		c.Env.IgnoreDefaultExcludes = true
	})
	result, err = allowing.Call(context.Background(), map[string]any{
		"command": `printf '%s' "${MY_SECRET_TOKEN}"`,
	})
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if result.Text != "hunter2" {
		t.Errorf("secret should be inherited when defaults are ignored: %q", result.Text)
	}
}

func TestBuildEnv(t *testing.T) {
	parent := []string{"PATH=/bin", "HOME=/home/me", "FOO=bar", "OTHER=1"}
	tests := []struct {
		name   string
		policy EnvPolicy
		inject map[string]string
		want   []string
	}{
		{
			name:   "none keeps only set and inject",
			policy: EnvPolicy{Inherit: "none", Set: map[string]string{"SET": "yes"}},
			inject: map[string]string{"PI_MODEL": "m"},
			want:   []string{"PI_MODEL=m", "SET=yes"},
		},
		{
			name:   "core keeps essentials",
			policy: EnvPolicy{Inherit: "core"},
			want:   []string{"HOME=/home/me", "PATH=/bin"},
		},
		{
			name:   "include only",
			policy: EnvPolicy{IncludeOnly: []string{"FOO"}},
			want:   []string{"FOO=bar"},
		},
		{
			name:   "exclude wins over parent",
			policy: EnvPolicy{Exclude: []string{"FOO"}},
			want:   []string{"HOME=/home/me", "OTHER=1", "PATH=/bin"},
		},
		{
			name:   "set overrides",
			policy: EnvPolicy{Set: map[string]string{"PATH": "/custom"}},
			want:   []string{"FOO=bar", "HOME=/home/me", "OTHER=1", "PATH=/custom"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := BuildEnv(parent, test.policy, test.inject)
			if strings.Join(got, ",") != strings.Join(test.want, ",") {
				t.Errorf("got %v, want %v", got, test.want)
			}
		})
	}
}

func TestResolveShell(t *testing.T) {
	lookPath := func(name string) (string, error) { return "/fake/" + name, nil }
	if got, err := ResolveShell("/configured/bash", "linux", nil, lookPath); err != nil || got != "/configured/bash" {
		t.Errorf("configured = %q, %v", got, err)
	}
	if got, err := ResolveShell("", "linux", nil, lookPath); err != nil || got != "/fake/bash" {
		t.Errorf("linux = %q, %v", got, err)
	}

	if runtime.GOOS == "windows" {
		root := t.TempDir()
		bashPath := filepath.Join(root, "Git", "bin", "bash.exe")
		if err := os.MkdirAll(filepath.Dir(bashPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(bashPath, []byte(""), 0o644); err != nil {
			t.Fatal(err)
		}
		env := func(key string) string {
			if key == "ProgramFiles" {
				return root
			}
			return ""
		}
		if got, err := ResolveShell("", "windows", env, lookPath); err != nil || got != bashPath {
			t.Errorf("windows program files = %q, %v", got, err)
		}
	}
}

func TestOutputBufferTruncation(t *testing.T) {
	buffer := NewOutputBuffer(20, nil)
	if _, err := buffer.Write([]byte(strings.Repeat("a", 30) + strings.Repeat("z", 30))); err != nil {
		t.Fatal(err)
	}
	text := buffer.String()
	if !strings.Contains(text, "[truncated") {
		t.Errorf("text = %q", text)
	}
	if !strings.HasPrefix(text, strings.Repeat("a", 10)) || !strings.HasSuffix(text, strings.Repeat("z", 10)) {
		t.Errorf("head/tail = %q", text)
	}
	if buffer.Total() != 60 {
		t.Errorf("total = %d", buffer.Total())
	}
}

// TestOutputBufferTruncationKeepsUTF8Valid cuts through multi-byte characters
// on purpose: the head/tail split must move to rune boundaries, otherwise the
// transcript prints a replacement glyph wherever the cut landed.
func TestOutputBufferTruncationKeepsUTF8Valid(t *testing.T) {
	for _, unit := range []string{"中文", "🙂", "e\u0301"} {
		for boundary := 1; boundary <= 8; boundary++ {
			buffer := NewOutputBuffer(boundary, nil)
			body := strings.Repeat(unit, 40)
			if _, err := buffer.Write([]byte(body)); err != nil {
				t.Fatal(err)
			}
			text := buffer.String()
			if !utf8.ValidString(text) {
				t.Fatalf("max=%d unit=%q: invalid UTF-8 %q", boundary, unit, text)
			}
			if !strings.Contains(text, "[truncated") {
				t.Fatalf("max=%d unit=%q: no marker %q", boundary, unit, text)
			}
			if strings.ContainsRune(text, utf8.RuneError) {
				t.Fatalf("max=%d unit=%q: replacement rune in %q", boundary, unit, text)
			}
		}
	}
}
