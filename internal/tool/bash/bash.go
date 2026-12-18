// Package bash implements the shell agent tool: run a command.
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

	"github.com/geekjam/ezpi/internal/tool"
)

const (
	defaultTimeoutSeconds = 120
	maxTimeoutSeconds     = 86400
	defaultMaxOutputChars = 65536

	// bashWaitDelay bounds how long Wait keeps waiting after the command is
	// killed, for a child process that ignores termination and for output pipes
	// still held open by orphaned grandchildren. Without it a killed bash whose
	// grandchild keeps stdout/stderr open makes Wait block until EOF, so the
	// agent never returns from the tool call (Standards.md §6 "超时").
	bashWaitDelay = 2 * time.Second

	// bashCancelGrace is how long a canceled or timed-out command may take to
	// report its real exit status before the tool gives up and answers with the
	// output captured so far.
	bashCancelGrace = 400 * time.Millisecond

	// windowsArgLimit is the longest script `bash -c` can carry on Windows.
	// CreateProcess itself allows 32767 UTF-16 code units for the whole command
	// line, but Git Bash (MSYS2) silently truncates a *quoted* argument at
	// ~8186 bytes before bash ever sees it (measured on bash 5.2.37, Git for
	// Windows: a 9000-byte script runs up to 8186 bytes and exits 0 with the
	// rest missing), so the practical budget is well below the Windows cap.
	windowsArgLimit = 8000

	// unixArgLimit stays under Linux's MAX_ARG_STRLEN (128 KiB) for a single
	// argv element. macOS allows more, so this is the bound that holds
	// everywhere; the 8 KiB of slack keeps argv+envp clear of the cap.
	unixArgLimit = 120 * 1024
)

// argvLimitFor returns the longest script that still fits in a single `bash -c`
// argument on goos, after reserving room for the command prefix. Longer scripts
// run as `bash <file>` instead, which has no such limit.
func argvLimitFor(goos, prefix string) int {
	if goos == "windows" {
		return max(windowsArgLimit-len(prefix), 0)
	}
	return max(unixArgLimit-len(prefix)-1, 0)
}

// fitsArgv reports whether script can travel as a single `bash -c` argument.
func fitsArgv(limit int, script string) bool { return len(script) <= limit }

// Invocation returns the bash argv for prefix+script and, when the script does
// not fit in one command-line argument, the file in dir that carries it. An
// empty dir means the system temp directory. The caller owns that file: bash
// reads a script as it runs it, so it has to outlive the process, and the caller
// may remove it once the process is gone.
//
// Long scripts go through a file rather than the stdin of `bash -s` because the
// script would then be the only stdin content: a `read` inside it would consume
// the following lines instead of seeing EOF, which `bash -c` gives it.
func Invocation(dir, prefix, script string) ([]string, string, error) {
	return invocation(argvLimitFor(runtime.GOOS, prefix), dir, prefix+script)
}

// invocation is Invocation against a precomputed limit.
func invocation(limit int, dir, script string) ([]string, string, error) {
	if fitsArgv(limit, script) {
		return []string{"-c", script}, "", nil
	}
	path, err := writeScript(dir, script)
	if err != nil {
		return nil, "", err
	}
	return []string{path}, path, nil
}

// writeScript writes script to a fresh file in dir (the system temp directory
// when dir is empty) and returns its path. CreateTemp picks a name that cannot
// collide with a concurrent long command and creates the file 0600.
func writeScript(dir, script string) (string, error) {
	if dir == "" {
		dir = os.TempDir()
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("bash: create script dir: %w", err)
	}
	file, err := os.CreateTemp(dir, "bash-*.sh")
	if err != nil {
		return "", fmt.Errorf("bash: create script: %w", err)
	}
	path := file.Name()
	if _, err := file.WriteString(script); err != nil {
		file.Close()
		os.Remove(path)
		return "", fmt.Errorf("bash: write script: %w", err)
	}
	if err := file.Close(); err != nil {
		os.Remove(path)
		return "", fmt.Errorf("bash: write script: %w", err)
	}
	return path, nil
}

// writeScriptFile writes script to path with owner-only permissions. Used by the
// detached path, where the script sits next to the log and stays there.
func writeScriptFile(path, script string) error {
	if err := os.WriteFile(path, []byte(script), 0o600); err != nil {
		return fmt.Errorf("bash: write script: %w", err)
	}
	return nil
}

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

// Bash runs commands through bash -c, or through a script file when the command
// is too long for a single argument.
type Bash struct {
	shellPath      string
	commandPrefix  string
	argvLimit      int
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
		argvLimit:      argvLimitFor(runtime.GOOS, cfg.CommandPrefix),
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

// scriptDir is where long scripts are written: the session's outputs directory
// when the tool has one, the system temp directory otherwise.
func (b *Bash) scriptDir() string {
	if b.outputsDir != "" {
		return b.outputsDir
	}
	return os.TempDir()
}

func (b *Bash) run(ctx context.Context, command string, timeout time.Duration) (tool.Result, error) {
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	args, scriptPath, err := invocation(b.argvLimit, b.scriptDir(), b.commandPrefix+command)
	if err != nil {
		return tool.Result{}, err
	}
	if scriptPath != "" {
		// bash reads a script as it runs it, so the file has to survive until
		// the process is gone; the tool call returns only after that. Removal is
		// best effort: Windows refuses to delete a file a surviving grandchild
		// still holds open.
		defer os.Remove(scriptPath)
	}
	cmd := exec.CommandContext(runCtx, b.shellPath, args...)
	cmd.Dir = b.dir
	cmd.Env = BuildEnv(os.Environ(), b.env, b.inject)
	cmd.SysProcAttr = sysProcAttr(false)
	cmd.Cancel = func() error { return killProcessTree(cmd.Process.Pid) }
	cmd.WaitDelay = bashWaitDelay
	// The agent installs a per-call sink in the context (internal/agent's
	// runTool); Config.OnChunk is the fallback for callers that build the tool
	// directly. OutputBuffer calls the sink while holding its own lock, so the
	// sink must only buffer and return (Standards.md §6 "流式").
	sink := b.onChunk
	if fromCtx := tool.OutputSinkFrom(ctx); fromCtx != nil {
		sink = fromCtx
	}
	out := NewOutputBuffer(b.maxOutputChars, sink)
	cmd.Stdout = out
	cmd.Stderr = out

	if err := cmd.Start(); err != nil {
		return tool.Result{}, fmt.Errorf("bash: start: %w", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	var waitErr error
	// abandoned reports that Wait was still blocked on output pipes held open
	// by orphaned grandchildren when the grace period ran out; the result is
	// then the output captured so far (Standards.md §6 "超时").
	abandoned := false
	select {
	case waitErr = <-done:
	case <-runCtx.Done():
		// cmd.Cancel already killed the process tree; give it a bounded moment
		// to report the real exit status, then stop waiting for the pipes.
		select {
		case waitErr = <-done:
		case <-time.After(bashCancelGrace):
			abandoned = true
		}
	}

	// The parent context decides between cancellation and timeout: runCtx is a
	// WithTimeout of it, so its Err() is DeadlineExceeded in both cases.
	interrupted := ctx.Err() != nil
	timedOut := !interrupted && errors.Is(runCtx.Err(), context.DeadlineExceeded)

	exitCode := 0
	killed := abandoned
	if waitErr != nil {
		var exitErr *exec.ExitError
		switch {
		case errors.As(waitErr, &exitErr):
			exitCode = exitErr.ExitCode()
		case errors.Is(waitErr, exec.ErrWaitDelay):
			// The command exited on its own but left its pipes open (a
			// background child still running). That is not a failure.
			if cmd.ProcessState != nil {
				exitCode = cmd.ProcessState.ExitCode()
			}
		default:
			// The kill took effect, so there is no exit status to report.
			killed = true
			exitCode = -1
		}
	}
	if abandoned || interrupted || timedOut {
		// There is no meaningful exit status once the tree was killed.
		exitCode = -1
	}

	text := out.String()
	var notes []string
	switch {
	case interrupted:
		notes = append(notes, fmt.Sprintf("[interrupted: %v]", ctx.Err()))
	case timedOut:
		notes = append(notes, fmt.Sprintf("[timeout after %ds]", int(timeout/time.Second)))
	case exitCode != 0 && !killed:
		notes = append(notes, fmt.Sprintf("[exit code %d]", exitCode))
	}
	if killed {
		// The kill left no exit status to report (killed during shutdown or
		// abandoned mid-flight); flag it alongside the interrupt/timeout note.
		notes = append(notes, "[killed]")
	}
	for _, note := range notes {
		text = appendLine(text, note)
	}
	// Cancellation and timeout are reported through IsError, never through a
	// non-nil error: internal/agent/turn.go replaces the result when Call fails,
	// which would drop the output captured above.
	return tool.Result{Text: text, IsError: len(notes) > 0, ExitCode: exitCode}, nil
}

func (b *Bash) startDetached(command string) (tool.Result, error) {
	dir := b.outputsDir
	if dir == "" {
		dir = os.TempDir()
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return tool.Result{}, fmt.Errorf("bash: create outputs dir: %w", err)
	}
	stamp := time.Now().UnixNano()
	logPath := filepath.Join(dir, fmt.Sprintf("bash-%d.log", stamp))
	file, err := os.Create(logPath)
	if err != nil {
		return tool.Result{}, fmt.Errorf("bash: create log: %w", err)
	}
	defer file.Close()

	script := b.commandPrefix + command
	args := []string{"-c", script}
	if !fitsArgv(b.argvLimit, script) {
		// The script has to outlive this process: bash reads it as it runs, and
		// the detached child keeps going after ezpi exits. Keep it on disk next
		// to the log, where it stays for debugging.
		scriptPath := filepath.Join(dir, fmt.Sprintf("bash-%d.sh", stamp))
		if err := writeScriptFile(scriptPath, script); err != nil {
			return tool.Result{}, err
		}
		args = []string{scriptPath}
	}
	cmd := exec.Command(b.shellPath, args...)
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
