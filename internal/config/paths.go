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

// AgentDir resolves the ezpi agent directory:
// --agent-dir -> EZPI_AGENT_DIR -> PI_CODING_AGENT_DIR -> ~/.ezpi.
//
// ezpi keeps its own configuration root (RT-1): a pi agent directory is only
// used when the user points at it explicitly.
func AgentDir(o AgentDirOptions) (string, error) {
	env := o.Env
	if env == nil {
		env = os.Getenv
	}
	switch {
	case o.Explicit != "":
		return expandPath(o.Explicit, o.Home, o.Cwd)
	case env("EZPI_AGENT_DIR") != "":
		return expandPath(env("EZPI_AGENT_DIR"), o.Home, o.Cwd)
	case env("PI_CODING_AGENT_DIR") != "":
		return expandPath(env("PI_CODING_AGENT_DIR"), o.Home, o.Cwd)
	case o.Home != "":
		return filepath.Join(o.Home, ".ezpi"), nil
	default:
		return "", errors.New("cannot determine the agent directory: home directory is unknown")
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
	env := o.Env
	if env == nil {
		env = os.Getenv
	}
	switch {
	case o.Explicit != "":
		return expandPath(o.Explicit, o.Home, o.Cwd)
	case env("EZPI_SESSION_DIR") != "":
		return expandPath(env("EZPI_SESSION_DIR"), o.Home, o.Cwd)
	case env("PI_CODING_AGENT_SESSION_DIR") != "":
		return expandPath(env("PI_CODING_AGENT_SESSION_DIR"), o.Home, o.Cwd)
	case o.SettingsDir != "":
		return expandPath(o.SettingsDir, o.Home, o.Cwd)
	case o.AgentDir != "":
		return filepath.Join(o.AgentDir, "sessions"), nil
	default:
		return "", errors.New("cannot determine the session directory: agent directory is unknown")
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
