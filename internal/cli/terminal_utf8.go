package cli

import (
	"path/filepath"

	"github.com/geekjam/ezpi/internal/config"
)

// utf8ConsoleCodePage is the Windows console code page for UTF-8.
const utf8ConsoleCodePage = 65001

// Environment variables exported when the console is switched to UTF-8: the
// bash tool inherits os.Environ(), so Python children outside a pty see UTF-8
// for stdio and the filesystem.
const (
	envPythonUTF8       = "PYTHONUTF8"
	envPythonIOEncoding = "PYTHONIOENCODING"
)

// utf8Deps abstracts the Windows console and the process environment so the
// startup hook can be unit-tested on every platform.
type utf8Deps struct {
	// OS is the GOOS of the running process.
	OS string
	// IsTerminal reports whether stdout is attached to a terminal.
	IsTerminal func() bool
	// ConsoleOutputCP reads GetConsoleOutputCP; 0 means there is no console.
	ConsoleOutputCP func() uint32
	// SetOutputCP writes SetConsoleOutputCP.
	SetOutputCP func(uint32)
	// SetInputCP writes SetConsoleCP.
	SetInputCP func(uint32)
	// Setenv writes one process environment variable.
	Setenv func(key, value string)
}

// ensureWindowsUTF8 switches the console to UTF-8 and exports the Python UTF-8
// variables when stdout is a Windows terminal that is not already in code page
// 65001. It reports whether the switch happened. The function is idempotent:
// a second call reads 65001 and returns false.
func ensureWindowsUTF8(enabled bool, deps utf8Deps) bool {
	if !enabled || deps.OS != "windows" {
		return false
	}
	if deps.IsTerminal == nil || !deps.IsTerminal() {
		return false
	}
	if deps.ConsoleOutputCP == nil {
		return false
	}
	cp := deps.ConsoleOutputCP()
	if cp == utf8ConsoleCodePage || cp == 0 {
		return false
	}
	deps.SetOutputCP(utf8ConsoleCodePage)
	deps.SetInputCP(utf8ConsoleCodePage)
	// Overwrite inherited values: a stale PYTHONUTF8=0 or a code page in
	// PYTHONIOENCODING would keep mangling CJK output.
	deps.Setenv(envPythonUTF8, "1")
	deps.Setenv(envPythonIOEncoding, "utf-8")
	return true
}

// windowsUTF8Enabled reports whether <agent-dir>/ezpi.json leaves the Windows
// UTF-8 startup hook on. A read failure means no side effects; the command's
// own LoadEzpi path reports the error.
func windowsUTF8Enabled(agentDir string) bool {
	cfg, err := config.LoadEzpi(filepath.Join(agentDir, "ezpi.json"))
	if err != nil {
		return false
	}
	return cfg.WindowsUTF8
}

// applyTerminalUTF8 runs the startup hook once. It only touches the console
// code page and the process environment, never a file. Non-Windows platforms
// return before reading ezpi.json (zero I/O, zero side effects).
func applyTerminalUTF8(g globalFlags) bool {
	deps := defaultUTF8Deps()
	if deps.OS != "windows" {
		return false
	}
	agentDir, err := resolveAgentDir(g)
	if err != nil {
		return false
	}
	return ensureWindowsUTF8(windowsUTF8Enabled(agentDir), deps)
}
