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

	"github.com/geekjam/ezpi/internal/tool"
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

func TestOutputSinkFromContext(t *testing.T) {
	b := newTestBash(t, nil)
	var chunks []string
	sink := func(chunk []byte) { chunks = append(chunks, string(chunk)) }
	ctx := tool.WithOutputSink(context.Background(), sink)
	result, err := b.Call(ctx, map[string]any{"command": "printf 'one' && printf 'two'"})
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if result.Text != "onetwo" {
		t.Errorf("text = %q", result.Text)
	}
	if got := strings.Join(chunks, ""); got != result.Text {
		t.Errorf("sink received %q; want %q", got, result.Text)
	}
}

func TestConfigOnChunkFallback(t *testing.T) {
	var chunks []string
	b := newTestBash(t, func(c *Config) {
		c.OnChunk = func(chunk []byte) { chunks = append(chunks, string(chunk)) }
	})
	if _, err := b.Call(context.Background(), map[string]any{"command": "printf 'fallback'"}); err != nil {
		t.Fatalf("Call: %v", err)
	}
	if got := strings.Join(chunks, ""); got != "fallback" {
		t.Errorf("OnChunk received %q; want %q", got, "fallback")
	}
}

func TestContextSinkWinsOverConfig(t *testing.T) {
	var configChunks, ctxChunks []string
	b := newTestBash(t, func(c *Config) {
		c.OnChunk = func(chunk []byte) { configChunks = append(configChunks, string(chunk)) }
	})
	ctx := tool.WithOutputSink(context.Background(), func(chunk []byte) {
		ctxChunks = append(ctxChunks, string(chunk))
	})
	if _, err := b.Call(ctx, map[string]any{"command": "printf 'ctx'"}); err != nil {
		t.Fatalf("Call: %v", err)
	}
	if got := strings.Join(ctxChunks, ""); got != "ctx" {
		t.Errorf("context sink received %q; want %q", got, "ctx")
	}
	if len(configChunks) != 0 {
		t.Errorf("Config.OnChunk must not run when a context sink is set: %q", configChunks)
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

func TestArgvLimit(t *testing.T) {
	if got := argvLimitFor("windows", "set -e; "); got != windowsArgLimit-len("set -e; ") {
		t.Errorf("windows limit = %d", got)
	}
	if got := argvLimitFor("linux", ""); got != unixArgLimit-1 {
		t.Errorf("linux limit = %d", got)
	}
	if got := argvLimitFor("darwin", "prefix"); got != unixArgLimit-len("prefix")-1 {
		t.Errorf("darwin limit = %d", got)
	}
	// The prefix is spent out of the same budget, not appended past it.
	if got := argvLimitFor("linux", strings.Repeat("p", 100)); got != unixArgLimit-101 {
		t.Errorf("prefixed limit = %d", got)
	}
}

func TestInvocation(t *testing.T) {
	dir := t.TempDir()
	args, path, err := invocation(10, dir, "echo short")
	if err != nil {
		t.Fatalf("short: %v", err)
	}
	if len(args) != 2 || args[0] != "-c" || args[1] != "echo short" || path != "" {
		t.Errorf("short: args=%v path=%q", args, path)
	}
	args, path, err = invocation(10, dir, "echo way too long")
	if err != nil {
		t.Fatalf("long: %v", err)
	}
	if len(args) != 1 || args[0] != path || path == "" {
		t.Fatalf("long: args=%v path=%q", args, path)
	}
	if filepath.Dir(path) != dir {
		t.Errorf("script written to %q, want %q", filepath.Dir(path), dir)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "echo way too long" {
		t.Errorf("script = %q", data)
	}
	if info, err := os.Stat(path); err != nil {
		t.Fatal(err)
	} else if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", info.Mode().Perm())
	}
}

// TestInvocationDefaultsToTempDir covers the tool without a session outputs
// directory: the script still has to land somewhere bash can read it.
func TestInvocationDefaultsToTempDir(t *testing.T) {
	args, path, err := invocation(4, "", "echo long")
	if err != nil {
		t.Fatalf("invocation: %v", err)
	}
	defer os.Remove(path)
	if len(args) != 1 || args[0] != path {
		t.Fatalf("args=%v path=%q", args, path)
	}
	if filepath.Dir(path) != os.TempDir() {
		t.Errorf("script written to %q, want %q", filepath.Dir(path), os.TempDir())
	}
}

// padding is long enough to push a script past a forced -c budget, so the
// script travels as a file instead of a single argv element.
const padding = "echo padding; echo padding; echo padding; echo padding; echo padding;"

func longScript(body string) string {
	return strings.Repeat(padding+padding+padding, 4) + body
}

// TestLongCommandUsesScriptFile runs a script past the -c budget through a
// script file: it must run in full, keep the injected environment, and report
// the real exit code instead of dying on argv or losing the tail.
func TestLongCommandUsesScriptFile(t *testing.T) {
	script := longScript(`echo from-long-script
printf '%s' "$PI_MODEL"
false
`)
	b := newTestBash(t, nil)
	b.argvLimit = 64
	result, err := b.Call(context.Background(), map[string]any{"command": script})
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if result.ExitCode != 1 || !result.IsError {
		t.Errorf("result = %+v", result)
	}
	if !strings.Contains(result.Text, "from-long-script"+"\n"+"test-model") {
		t.Errorf("text = %q", result.Text)
	}
	if !strings.Contains(result.Text, "[exit code 1]") {
		t.Errorf("missing exit note: %q", result.Text)
	}
}

// TestLongCommandRemovesScriptFile pins the cleanup: a sync long command must
// not leave its script behind in the session outputs directory.
func TestLongCommandRemovesScriptFile(t *testing.T) {
	outputs := t.TempDir()
	b := newTestBash(t, func(c *Config) { c.OutputsDir = outputs })
	b.argvLimit = 64
	result, err := b.Call(context.Background(), map[string]any{
		"command": longScript("echo done\n"),
	})
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if result.IsError {
		t.Fatalf("result = %+v", result)
	}
	if scripts, _ := filepath.Glob(filepath.Join(outputs, "*.sh")); len(scripts) != 0 {
		t.Errorf("script files left behind: %v", scripts)
	}
}

func TestLongCommandTimeoutUsesScriptFile(t *testing.T) {
	b := newTestBash(t, nil)
	b.argvLimit = 64
	start := time.Now()
	result, err := b.Call(context.Background(), map[string]any{
		"command": longScript("sleep 30"), "timeout_s": float64(1),
	})
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("timeout took %v", elapsed)
	}
	if !result.IsError || !strings.Contains(result.Text, "[timeout after 1s]") {
		t.Errorf("result = %+v", result)
	}
}

// TestLongCommandDetachedUsesScriptFile pins the detached path: a long script
// must reach the background bash as a file on disk, because bash reads a script
// as it runs and the child outlives the ezpi process that started it.
func TestLongCommandDetachedUsesScriptFile(t *testing.T) {
	outputs := t.TempDir()
	b := newTestBash(t, func(c *Config) { c.OutputsDir = outputs })
	b.argvLimit = 64
	result, err := b.Call(context.Background(), map[string]any{
		"command": longScript("echo started; sleep 1; echo finished"), "detached": true,
	})
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	scripts, _ := filepath.Glob(filepath.Join(outputs, "*.sh"))
	if len(scripts) != 1 {
		t.Fatalf("scripts = %v", scripts)
	}
	if data, err := os.ReadFile(scripts[0]); err != nil {
		t.Fatalf("read script: %v", err)
	} else if !strings.Contains(string(data), "echo finished") {
		t.Errorf("script content = %q", data)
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

// TestLongCommandEarlyExitUsesScriptFile stops the script before the padding is
// consumed: bash exits early and the result must still carry the script's own
// exit code rather than a read error.
func TestLongCommandEarlyExitUsesScriptFile(t *testing.T) {
	script := "exit 7\n" + longScript("echo never")
	b := newTestBash(t, nil)
	b.argvLimit = 64
	result, err := b.Call(context.Background(), map[string]any{"command": script})
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if result.ExitCode != 7 || !result.IsError {
		t.Errorf("result = %+v", result)
	}
	if strings.Contains(result.Text, "never") {
		t.Errorf("script ran past exit: %q", result.Text)
	}
	if !strings.Contains(result.Text, "[exit code 7]") {
		t.Errorf("missing exit note: %q", result.Text)
	}
}

// TestVeryLongCommandRunsOnThisPlatform keeps the real argv budget: a script
// past the platform limit used to fail at Start with "argument list too long"
// (Unix) or an over-long command line (Windows). It must now simply run.
func TestVeryLongCommandRunsOnThisPlatform(t *testing.T) {
	var script strings.Builder
	for script.Len() < 40000 {
		script.WriteString(": padding for the long command test\n")
	}
	script.WriteString("echo long-command-finished\n")
	b := newTestBash(t, nil)
	if len(script.String()) <= b.argvLimit {
		t.Skipf("argvLimit %d already covers %d bytes", b.argvLimit, script.Len())
	}
	result, err := b.Call(context.Background(), map[string]any{"command": script.String()})
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if result.IsError || result.ExitCode != 0 {
		t.Fatalf("result = %+v", result)
	}
	if result.Text != "long-command-finished\n" {
		t.Errorf("text = %q", result.Text)
	}
}

// TestScriptAtArgvLimitIsNotTruncated pins the real per-platform budget: a
// script that just fits must run to the last byte through bash -c. Git Bash on
// Windows silently cuts a quoted argument at ~8186 bytes, so the limit has to
// stay under that, and one byte over must take the script-file path instead of
// losing the tail.
func TestScriptAtArgvLimitIsNotTruncated(t *testing.T) {
	b := newTestBash(t, nil)
	marker := "echo ENDMARK\n"
	fit := b.argvLimit - len(marker) - 2
	if fit < 100 {
		t.Skipf("argvLimit %d too small for the test", b.argvLimit)
	}
	script := "#" + strings.Repeat("p", fit) + "\n" + marker
	if len(script) != b.argvLimit {
		t.Fatalf("script is %d bytes, want %d", len(script), b.argvLimit)
	}
	result, err := b.Call(context.Background(), map[string]any{"command": script})
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if result.IsError || result.Text != "ENDMARK\n" {
		t.Fatalf("script at the limit was cut short: %+v", result)
	}

	over := script + "#" // one byte past the budget, so it goes through a file
	result, err = b.Call(context.Background(), map[string]any{"command": over})
	if err != nil {
		t.Fatalf("Call over: %v", err)
	}
	if result.IsError || result.Text != "ENDMARK\n" {
		t.Fatalf("script over the limit was cut short: %+v", result)
	}
}

// TestLongCommandKeepsStdinEmpty pins why long scripts go through a file and
// not the stdin of bash -s: the script must not become stdin, or a `read`
// inside it would swallow the following lines instead of seeing EOF the way
// bash -c leaves it.
func TestLongCommandKeepsStdinEmpty(t *testing.T) {
	b := newTestBash(t, nil)
	b.argvLimit = 64
	body := `if read -r line; then echo "got:$line"; else echo eof; fi
echo after-read
`
	script := longScript(body)
	result, err := b.Call(context.Background(), map[string]any{"command": script})
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if result.IsError {
		t.Fatalf("result = %+v", result)
	}
	fields := strings.Fields(result.Text)
	if n := len(fields); n < 2 || fields[n-2] != "eof" || fields[n-1] != "after-read" {
		t.Errorf("read consumed the script: %q", result.Text)
	}
}

// TestLongCommandConcurrentScriptsDoNotCollide runs several long commands at
// once: each needs its own script file, and every one has to see its own body.
func TestLongCommandConcurrentScriptsDoNotCollide(t *testing.T) {
	outputs := t.TempDir()
	b := newTestBash(t, func(c *Config) { c.OutputsDir = outputs })
	b.argvLimit = 64
	const n = 4
	results := make(chan string, n)
	for i := range n {
		go func() {
			script := longScript("echo worker-" + string(rune('0'+i)) + "\n")
			result, err := b.Call(context.Background(), map[string]any{"command": script})
			if err != nil {
				results <- "error: " + err.Error()
				return
			}
			results <- strings.TrimSpace(result.Text)
		}()
	}
	seen := map[string]bool{}
	for range n {
		text := <-results
		if !strings.Contains(text, "worker-") {
			t.Fatalf("unexpected result: %q", text)
		}
		seen[text] = true
	}
	if len(seen) != n {
		t.Errorf("workers did not all run: %v", seen)
	}
	if scripts, _ := filepath.Glob(filepath.Join(outputs, "*.sh")); len(scripts) != 0 {
		t.Errorf("script files left behind: %v", scripts)
	}
}
