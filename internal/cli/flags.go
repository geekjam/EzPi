package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/geekjam/ezpi/internal/config"
)

// globalFlags are accepted before and after the subcommand.
type globalFlags struct {
	AgentDir   string
	SessionDir string
	Version    bool
	Help       bool
}

// register adds the shared flags to a command flag set.
func (g *globalFlags) register(fs *flag.FlagSet) {
	fs.StringVar(&g.AgentDir, "agent-dir", g.AgentDir, "ezpi agent directory (default ~/.ezpi)")
	fs.StringVar(&g.SessionDir, "session-dir", g.SessionDir, "session storage directory")
}

// parseGlobalFlags parses flags that appear before the subcommand. Parsing
// stops at the first non-flag argument, which is the subcommand name.
func parseGlobalFlags(args []string) (globalFlags, []string, error) {
	var g globalFlags
	fs := flag.NewFlagSet("ezpi", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	g.register(fs)
	fs.BoolVar(&g.Version, "version", false, "print the version")
	addHelpFlags(fs, &g.Help)

	// Global flags may only appear before the command. Stop at the first
	// argument that is not a known global flag so command flags such as
	// `-p` are left untouched for the command parser.
	end := 0
loop:
	for end < len(args) {
		arg := args[end]
		if arg == "--" || arg == "-" || !strings.HasPrefix(arg, "-") {
			break
		}
		name, _, hasValue := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		switch name {
		case "agent-dir", "session-dir":
			end++
			if !hasValue && end < len(args) {
				end++
			}
		case "version", "help", "h":
			end++
		default:
			break loop
		}
	}
	if err := fs.Parse(args[:end]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			g.Help = true
			return g, args[end:], nil
		}
		return g, nil, fmt.Errorf("%w: %v", ErrUsage, err)
	}
	return g, args[end:], nil
}

// hoistGlobalFlags removes --agent-dir and --session-dir from args wherever
// they appear, so that they work before or after positional arguments. The Go
// flag package stops at the first positional argument, which would otherwise
// make `ezpi auth set PROVIDER --agent-dir DIR` a usage error.
func hoistGlobalFlags(g *globalFlags, args []string) ([]string, error) {
	rest := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			rest = append(rest, args[i:]...)
			break
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			rest = append(rest, arg)
			continue
		}
		name, value, hasValue := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		var target *string
		switch name {
		case "agent-dir":
			target = &g.AgentDir
		case "session-dir":
			target = &g.SessionDir
		default:
			rest = append(rest, arg)
			continue
		}
		if !hasValue {
			if i+1 >= len(args) {
				return nil, fmt.Errorf("%w: flag --%s needs a value", ErrUsage, name)
			}
			i++
			value = args[i]
		}
		*target = value
	}
	return rest, nil
}

// addHelpFlags registers -h and --help on a command flag set.
func addHelpFlags(fs *flag.FlagSet, target *bool) {
	fs.BoolVar(target, "help", false, "show help")
	fs.BoolVar(target, "h", false, "show help")
}

// parseCommand parses subcommand arguments. It returns false when help was
// requested and the usage text was printed.
func parseCommand(fs *flag.FlagSet, args []string, help *bool, usage func(io.Writer), out io.Writer) (bool, error) {
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			usage(out)
			return false, nil
		}
		return false, fmt.Errorf("%w: %v", ErrUsage, err)
	}
	if help != nil && *help {
		usage(out)
		return false, nil
	}
	return true, nil
}

// resolveAgentDir resolves the agent directory for the current invocation.
func resolveAgentDir(g globalFlags) (string, error) {
	dir, _, err := resolveAgentDirWithSource(g)
	return dir, err
}

// resolveAgentDirWithSource resolves the agent directory and the rule that
// selected it (--agent-dir, EZPI_AGENT_DIR, ...), for `ezpi env`.
func resolveAgentDirWithSource(g globalFlags) (dir, source string, err error) {
	cwd, err := os.Getwd()
	if err != nil {
		cwd = ""
	}
	home, err := os.UserHomeDir()
	if err != nil {
		home = ""
	}
	return config.AgentDirWithSource(config.AgentDirOptions{
		Explicit: g.AgentDir,
		Env:      os.Getenv,
		Home:     home,
		Cwd:      cwd,
	})
}

// loadSettings loads <agent-dir>/settings.json.
func loadSettings(agentDir string) (*config.Settings, error) {
	return config.LoadSettings(filepath.Join(agentDir, "settings.json"))
}

// resolveSessionDir resolves the session storage directory for the invocation.
func resolveSessionDir(g globalFlags, agentDir string, settings *config.Settings) (string, error) {
	dir, _, err := resolveSessionDirWithSource(g, agentDir, settings)
	return dir, err
}

// resolveSessionDirWithSource resolves the session storage directory and the
// rule that selected it (--session-dir, EZPI_SESSION_DIR, ...), for `ezpi env`.
func resolveSessionDirWithSource(g globalFlags, agentDir string, settings *config.Settings) (dir, source string, err error) {
	cwd, err := os.Getwd()
	if err != nil {
		cwd = ""
	}
	home, err := os.UserHomeDir()
	if err != nil {
		home = ""
	}
	settingsDir := ""
	if settings != nil {
		settingsDir = settings.SessionDir
	}
	return config.SessionDirWithSource(config.SessionDirOptions{
		Explicit:    g.SessionDir,
		Env:         os.Getenv,
		SettingsDir: settingsDir,
		AgentDir:    agentDir,
		Home:        home,
		Cwd:         cwd,
	})
}
