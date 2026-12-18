package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/geekjam/ezpi/internal/pi"
)

// AgentDirOptions configures AgentDir (Standards.md §3.2).
type AgentDirOptions struct {
	Explicit string              // --agent-dir
	Env      func(string) string // environment lookup; defaults to os.Getenv
	Home     string              // user home directory
	Cwd      string              // working directory for relative paths
}

// Source labels returned by AgentDirWithSource and SessionDirWithSource. They
// name the rule that won, so `ezpi env` can show why a directory was chosen.
const (
	SourceAgentDirFlag       = "--agent-dir"
	SourceAgentDirEnv        = "EZPI_AGENT_DIR"
	SourceAgentDirPiEnv      = "PI_CODING_AGENT_DIR"
	SourceAgentDirDefault    = "default"
	SourceSessionDirFlag     = "--session-dir"
	SourceSessionDirEnv      = "EZPI_SESSION_DIR"
	SourceSessionDirPiEnv    = "PI_CODING_AGENT_SESSION_DIR"
	SourceSessionDirSettings = "settings.sessionDir"
	SourceSessionDirDefault  = "default"
)

// AgentDir resolves the ezpi agent directory:
// --agent-dir -> EZPI_AGENT_DIR -> PI_CODING_AGENT_DIR -> ~/.ezpi.
//
// ezpi keeps its own configuration root (RT-1): a pi agent directory is only
// used when the user points at it explicitly.
func AgentDir(o AgentDirOptions) (string, error) {
	dir, _, err := AgentDirWithSource(o)
	return dir, err
}

// AgentDirWithSource is AgentDir plus the source label of the rule that won.
// The source is returned even when expandPath fails, so callers can report
// which setting produced the bad path.
func AgentDirWithSource(o AgentDirOptions) (dir, source string, err error) {
	env := o.Env
	if env == nil {
		env = os.Getenv
	}
	switch {
	case o.Explicit != "":
		dir, err = expandPath(o.Explicit, o.Home, o.Cwd)
		return dir, SourceAgentDirFlag, err
	case env("EZPI_AGENT_DIR") != "":
		dir, err = expandPath(env("EZPI_AGENT_DIR"), o.Home, o.Cwd)
		return dir, SourceAgentDirEnv, err
	case env("PI_CODING_AGENT_DIR") != "":
		dir, err = expandPath(env("PI_CODING_AGENT_DIR"), o.Home, o.Cwd)
		return dir, SourceAgentDirPiEnv, err
	case o.Home != "":
		return filepath.Join(o.Home, ".ezpi"), SourceAgentDirDefault, nil
	default:
		return "", "", errors.New("cannot determine the agent directory: home directory is unknown")
	}
}

// SessionDirOptions configures SessionDir (Standards.md §3.2).
type SessionDirOptions struct {
	Explicit    string              // --session-dir
	Env         func(string) string // environment lookup; defaults to os.Getenv
	SettingsDir string              // settings.sessionDir, may be empty
	AgentDir    string              // fallback parent
	Home        string
	Cwd         string
}

// SessionDir resolves the session storage directory:
// --session-dir -> EZPI_SESSION_DIR -> PI_CODING_AGENT_SESSION_DIR ->
// settings.sessionDir (relative paths resolve against cwd) ->
// <agent-dir>/sessions.
func SessionDir(o SessionDirOptions) (string, error) {
	dir, _, err := SessionDirWithSource(o)
	return dir, err
}

// SessionDirWithSource is SessionDir plus the source label of the rule that
// won. The source is returned even when expandPath fails, so callers can
// report which setting produced the bad path.
func SessionDirWithSource(o SessionDirOptions) (dir, source string, err error) {
	env := o.Env
	if env == nil {
		env = os.Getenv
	}
	switch {
	case o.Explicit != "":
		dir, err = expandPath(o.Explicit, o.Home, o.Cwd)
		return dir, SourceSessionDirFlag, err
	case env("EZPI_SESSION_DIR") != "":
		dir, err = expandPath(env("EZPI_SESSION_DIR"), o.Home, o.Cwd)
		return dir, SourceSessionDirEnv, err
	case env("PI_CODING_AGENT_SESSION_DIR") != "":
		dir, err = expandPath(env("PI_CODING_AGENT_SESSION_DIR"), o.Home, o.Cwd)
		return dir, SourceSessionDirPiEnv, err
	case o.SettingsDir != "":
		dir, err = expandPath(o.SettingsDir, o.Home, o.Cwd)
		return dir, SourceSessionDirSettings, err
	case o.AgentDir != "":
		return filepath.Join(o.AgentDir, "sessions"), SourceSessionDirDefault, nil
	default:
		return "", "", errors.New("cannot determine the session directory: agent directory is unknown")
	}
}

// SessionDirForCwd returns the per-project session directory inside a session
// root, using the --path-- naming rule. Session JSONL files and the per-session
// state directories (StateDir) live side by side in that directory.
func SessionDirForCwd(sessionDir, cwd string) string {
	return filepath.Join(sessionDir, pi.SessionDirName(cwd))
}

// expandPath expands a leading ~ and resolves a relative path against cwd.
func expandPath(path, home, cwd string) (string, error) {
	if path == "~" || strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		if home == "" {
			return "", fmt.Errorf("cannot expand %q: home directory is unknown", path)
		}
		path = filepath.Join(home, path[1:])
	}
	if !filepath.IsAbs(path) {
		if cwd == "" {
			return "", fmt.Errorf("cannot resolve relative path %q: working directory is unknown", path)
		}
		path = filepath.Join(cwd, path)
	}
	return filepath.Clean(path), nil
}
