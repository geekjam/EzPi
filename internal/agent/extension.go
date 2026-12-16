package agent

import (
	"context"

	"github.com/geekjam/ezpi/internal/tool"
)

// ExtensionHooks receives extension lifecycle events (README.md §7.2). Every
// call is synchronous and bounded by the caller's context; a returned error is
// a warning and never stops the turn.
type ExtensionHooks interface {
	// SessionStart runs once at the beginning of Run.
	SessionStart(ctx context.Context) error
	// TurnEnd runs after the turn's meter line.
	TurnEnd(ctx context.Context, turn int) error
	// ToolCall runs before a tool executes. A non-empty reason blocks the call
	// and becomes its error result.
	ToolCall(ctx context.Context, name string, args map[string]any) (string, error)
	// ToolResult runs after a tool executed and may rewrite the result,
	// including its Display snapshot.
	ToolResult(ctx context.Context, name string, args map[string]any, result tool.Result) (tool.Result, error)
}
