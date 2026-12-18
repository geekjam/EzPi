// Package cli implements the ezpi command line: global flag parsing, subcommand
// routing, and the exit code contract from Standards.md §2.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/geekjam/ezpi/internal/pi"
)

// Streams are the process streams a command reads from and writes to.
type Streams struct {
	In  io.Reader
	Out io.Writer
	Err io.Writer
}

// Sentinel errors used to map failures onto exit codes.
var (
	// ErrUsage reports invalid command line arguments (exit code 2).
	ErrUsage = errors.New("usage error")
	// ErrNotImplemented reports a subcommand scheduled for a later milestone
	// (exit code 2).
	ErrNotImplemented = errors.New("not implemented yet")
	// ErrConfig reports an unusable pi configuration (exit code 2).
	ErrConfig = errors.New("invalid configuration")
)

const usageText = `ezpi — a minimal coding agent with its own configuration root

Usage:
  ezpi [flags] [message]                interactive session (TUI)
  ezpi init [--from-pi]                 create ~/.ezpi (or copy a pi agent directory)
  ezpi setup                            interactive model setup wizard
  ezpi models [--provider P]            list models from models.json
  ezpi models add --protocol P ...      add or update a provider in models.json
  ezpi auth list|set|remove             manage API keys in auth.json
  ezpi sessions list|rm|export|import   manage sessions
  ezpi skills [--json]                   list discovered skills
  ezpi mcp list|tools|call|add|remove   inspect and manage MCP servers
  ezpi env [--json]                      print config paths and effective settings
  ezpi doctor                            offline self-check
  ezpi version                           print the version
  ezpi help                              print this help

Global flags:
  --agent-dir DIR     ezpi agent directory (default ~/.ezpi)
  --session-dir DIR   session storage directory
  --version           print the version and exit
  -h, --help          print this help and exit

Exit codes: 0 ok, 1 runtime error, 2 cannot start, 130 interrupted.
`

// Run executes one ezpi invocation and returns the error that determines the
// process exit code. Streams must not be nil; missing streams fall back to the
// process standard streams.
func Run(ctx context.Context, args []string, streams Streams) error {
	streams = withDefaults(streams)

	g, rest, err := parseGlobalFlags(args)
	if err != nil {
		return err
	}
	// Windows UTF-8 startup hook (Standards.md §3.5). Called twice on purpose:
	// --agent-dir may appear after the subcommand or positional arguments, so
	// hoistGlobalFlags below can still change g.AgentDir. applyTerminalUTF8 is
	// idempotent and has no error path, so the return value is ignored.
	applyTerminalUTF8(g)
	if g.Version {
		return cmdVersion(streams)
	}
	if g.Help {
		fmt.Fprint(streams.Out, usageText)
		return nil
	}
	if len(rest) == 0 {
		return cmdRun(ctx, g, nil, streams)
	}
	command := rest[0]
	commandArgs := rest[1:]
	commandArgs, err = hoistGlobalFlags(&g, commandArgs)
	if err != nil {
		return err
	}
	// Re-run with the fully hoisted --agent-dir (see the first call above).
	applyTerminalUTF8(g)
	switch command {
	case "run":
		return cmdRun(ctx, g, commandArgs, streams)
	case "init":
		return cmdInit(g, commandArgs, streams)
	case "setup":
		return cmdSetup(g, commandArgs, streams)
	case "models":
		return cmdModels(g, commandArgs, streams)
	case "auth":
		return cmdAuth(g, commandArgs, streams)
	case "sessions":
		return cmdSessions(g, commandArgs, streams)
	case "skills":
		return cmdSkills(g, commandArgs, streams)
	case "mcp":
		return cmdMCP(g, commandArgs, streams)
	case "env":
		return cmdEnv(g, commandArgs, streams)
	case "doctor":
		return cmdDoctor(g, commandArgs, streams)
	case "version":
		return cmdVersion(streams)
	case "help":
		fmt.Fprint(streams.Out, usageText)
		return nil
	default:
		// No subcommand: the arguments are the interactive message (pi
		// accepts `ezpi [flags] [message]`).
		runArgs, err := hoistGlobalFlags(&g, rest)
		if err != nil {
			return err
		}
		return cmdRun(ctx, g, runArgs, streams)
	}
}

// ExitCode maps an error returned by Run onto the documented exit codes.
func ExitCode(err error) int {
	switch {
	case err == nil:
		return 0
	case errors.Is(err, context.Canceled):
		return 130
	case errors.Is(err, ErrUsage), errors.Is(err, ErrNotImplemented),
		errors.Is(err, ErrConfig), errors.Is(err, pi.ErrNoCredentials),
		errors.Is(err, pi.ErrUnsupportedAuth), errors.Is(err, pi.ErrUnsupportedAPI):
		return 2
	default:
		return 1
	}
}

func withDefaults(s Streams) Streams {
	if s.In == nil {
		s.In = os.Stdin
	}
	if s.Out == nil {
		s.Out = os.Stdout
	}
	if s.Err == nil {
		s.Err = os.Stderr
	}
	return s
}
