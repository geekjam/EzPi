// Package bash implements the single agent tool: run a shell command.
package bash

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/cnjam/ezpi/internal/tool"
)

const (
	defaultTimeoutSeconds = 120
	maxTimeoutSeconds     = 86400
	defaultMaxOutputChars = 65536
)

// Config builds a Bash tool. ShellPath is resolved from the environment when
// empty; zero values fall back to the documented defaults.
type Config struct {
	ShellPath      string
	CommandPrefix  string
	Dir            string
	DefaultTimeout time.Duration
	MaxOutputChars int
	Env            EnvPolicy
	Inject         map[string]string
	OutputsDir     string
	OnChunk        func([]byte)
}

// Bash runs commands through bash -c.
type Bash struct {
	shellPath      string
	commandPrefix  string
	dir            string
	defaultTimeout time.Duration
	maxOutputChars int
	env            EnvPolicy
	inject         map[string]string
	outputsDir     string
	onChunk        func([]byte)
}

// New builds the tool, resolving bash when ShellPath is empty.
func New(cfg Config) (*Bash, error) {
	shellPath := cfg.ShellPath
	if shellPath == "" {
		resolved, err := ResolveShell("", runtime.GOOS, os.Getenv, exec.LookPath)
		if err != nil {
			return nil, err
		}
		shellPath = resolved
	}
	timeout := cfg.DefaultTimeout
	if timeout <= 0 {
		timeout = defaultTimeoutSeconds * time.Second
	}
	maxChars := cfg.MaxOutputChars
	if maxChars <= 0 {
		maxChars = defaultMaxOutputChars
	}
	return &Bash{
		shellPath:      shellPath,
		commandPrefix:  cfg.CommandPrefix,
		dir:            cfg.Dir,
		defaultTimeout: timeout,
		maxOutputChars: maxChars,
		env:            cfg.Env,
		inject:         cfg.Inject,
		outputsDir:     cfg.OutputsDir,
		onChunk:        cfg.OnChunk,
	}, nil
}

// Name returns the tool name.
func (b *Bash) Name() string { return "bash" }

// Description returns the tool description shown to the model.
func (b *Bash) Description() string {
	return "Run a shell command with bash. stdout and stderr are merged; long output is truncated."
}

// InputSchema returns the JSON schema of the bash arguments.
func (b *Bash) InputSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"command": map[string]any{
				"type":        "string",
				"description": "Shell command to run",
			},
			"timeout_s": map[string]any{
				"type":        "number",
				"description": "Seconds before the command is killed (1-86400)",
			},
			"detached": map[string]any{
				"type":        "boolean",
				"description": "Run in the background and return the log path",
			},
		},
		"required": []string{"command"},
	}
}

// Call implements tool.Tool.
func (b *Bash) Call(ctx context.Context, args map[string]any) (tool.Result, error) {
	command, _ := args["command"].(string)
	if strings.TrimSpace(command) == "" {
		return tool.Result{}, errors.New("bash: command is required")
	}
	timeout := b.defaultTimeout
	if seconds, ok := numberValue(args["timeout_s"]); ok {
		if seconds < 1 {
			seconds = 1
		}
		if seconds > maxTimeoutSeconds {
			seconds = maxTimeoutSeconds
		}
		timeout = time.Duration(seconds * float64(time.Second))
	}
	detached, _ := args["detached"].(bool)
	if detached {
		return b.startDetached(command)
	}
	return b.run(ctx, command, timeout)
}

func (b *Bash) run(ctx context.Context, command string, timeout time.Duration) (tool.Result, error) {
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.Command(b.shellPath, "-c", b.commandPrefix+command)
	cmd.Dir = b.dir
	cmd.Env = BuildEnv(os.Environ(), b.env, b.inject)
	cmd.SysProcAttr = sysProcAttr(false)
	out := NewOutputBuffer(b.maxOutputChars, b.onChunk)
	cmd.Stdout = out
	cmd.Stderr = out

	if err := cmd.Start(); err != nil {
		return tool.Result{}, fmt.Errorf("bash: start: %w", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	var waitErr error
	timedOut := false
	select {
	case waitErr = <-done:
	case <-runCtx.Done():
		_ = killProcessTree(cmd.Process.Pid)
		waitErr = <-done
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			timedOut = true
		} else {
			return tool.Result{Text: out.String(), IsError: true, ExitCode: -1}, ctx.Err()
		}
	}

	exitCode := 0
	if waitErr != nil {
		var exitErr *exec.ExitError
		if !errors.As(waitErr, &exitErr) {
			return tool.Result{Text: out.String()}, fmt.Errorf("bash: wait: %w", waitErr)
		}
		exitCode = exitErr.ExitCode()
	}

	text := out.String()
	isError := false
	switch {
	case timedOut:
		text = appendLine(text, fmt.Sprintf("[timeout after %ds]", int(timeout/time.Second)))
		isError = true
	case exitCode != 0:
		text = appendLine(text, fmt.Sprintf("[exit code %d]", exitCode))
		isError = true
	}
	return tool.Result{Text: text, IsError: isError, ExitCode: exitCode}, nil
}

func (b *Bash) startDetached(command string) (tool.Result, error) {
	dir := b.outputsDir
	if dir == "" {
		dir = os.TempDir()
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return tool.Result{}, fmt.Errorf("bash: create outputs dir: %w", err)
	}
	logPath := filepath.Join(dir, fmt.Sprintf("bash-%d.log", time.Now().UnixNano()))
	file, err := os.Create(logPath)
	if err != nil {
		return tool.Result{}, fmt.Errorf("bash: create log: %w", err)
	}
	defer file.Close()

	cmd := exec.Command(b.shellPath, "-c", b.commandPrefix+command)
	cmd.Dir = b.dir
	cmd.Env = BuildEnv(os.Environ(), b.env, b.inject)
	cmd.Stdout = file
	cmd.Stderr = file
	cmd.SysProcAttr = sysProcAttr(true)
	if err := cmd.Start(); err != nil {
		return tool.Result{}, fmt.Errorf("bash: start detached: %w", err)
	}
	pid := cmd.Process.Pid
	_ = cmd.Process.Release()
	return tool.Result{
		Text:     fmt.Sprintf("started in background (pid %d); log: %s", pid, logPath),
		Detached: true,
		PID:      pid,
		LogPath:  logPath,
	}, nil
}

func appendLine(text, line string) string {
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	return text + line
}

func numberValue(value any) (float64, bool) {
	switch number := value.(type) {
	case float64:
		return number, true
	case float32:
		return float64(number), true
	case int:
		return float64(number), true
	case int64:
		return float64(number), true
	case json.Number:
		f, err := number.Float64()
		return f, err == nil
	default:
		return 0, false
	}
}
