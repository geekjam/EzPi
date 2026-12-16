package ext

import (
	"context"
	"encoding/json"

	"github.com/geekjam/ezpi/internal/tool"
)

// hookReply is what __ezpiEmit returns: the merged reply of every handler.
type hookReply struct {
	Block   bool   `json:"block"`
	Reason  string `json:"reason"`
	Text    string `json:"text"`
	IsError bool   `json:"isError"`
	Display *struct {
		Title string   `json:"title"`
		Lines []string `json:"lines"`
	} `json:"display"`
	Errors []string `json:"errors"`
}

// Emit dispatches one extension event and returns the handlers' merged reply.
func (h *Host) Emit(ctx context.Context, event string, payload map[string]any) (hookReply, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return hookReply{}, err
	}
	value, err := h.call(ctx, func() (any, error) {
		return h.vm.CallValue("__ezpiEmit", event, string(data))
	})
	if err != nil {
		return hookReply{}, err
	}
	text, err := valueText(value)
	if err != nil {
		return hookReply{}, err
	}
	var reply hookReply
	if err := json.Unmarshal([]byte(text), &reply); err != nil {
		return hookReply{}, err
	}
	for _, message := range reply.Errors {
		h.logf("warn", "extension event %s: %s", event, message)
	}
	return reply, nil
}

// SessionStart implements agent.ExtensionHooks.
func (h *Host) SessionStart(ctx context.Context) error {
	_, err := h.Emit(ctx, "session_start", map[string]any{
		"cwd":      h.opts.Cwd,
		"agentDir": h.opts.AgentDir,
		"session":  h.opts.Session,
		"mode":     h.opts.Mode,
		"hasUI":    h.opts.HasUI,
	})
	return err
}

// TurnEnd implements agent.ExtensionHooks.
func (h *Host) TurnEnd(ctx context.Context, turn int) error {
	_, err := h.Emit(ctx, "turn_end", map[string]any{"turn": turn})
	return err
}

// ToolCall implements agent.ExtensionHooks: a handler may block the call and
// give the reason the model sees.
func (h *Host) ToolCall(ctx context.Context, name string, args map[string]any) (string, error) {
	reply, err := h.Emit(ctx, "tool_call", map[string]any{"name": name, "args": args})
	if err != nil {
		return "", err
	}
	if !reply.Block {
		return "", nil
	}
	if reply.Reason == "" {
		return "blocked by an extension", nil
	}
	return reply.Reason, nil
}

// ToolResult implements agent.ExtensionHooks: a handler may rewrite the text,
// the error flag, and the display snapshot.
func (h *Host) ToolResult(ctx context.Context, name string, args map[string]any, result tool.Result) (tool.Result, error) {
	reply, err := h.Emit(ctx, "tool_result", map[string]any{
		"name":    name,
		"args":    args,
		"text":    result.Text,
		"isError": result.IsError,
	})
	if err != nil {
		return result, err
	}
	if reply.Text != "" {
		result.Text = reply.Text
	}
	if reply.IsError {
		result.IsError = true
	}
	if reply.Display != nil && (reply.Display.Title != "" || len(reply.Display.Lines) > 0) {
		result.Display = &tool.Display{Title: reply.Display.Title, Lines: reply.Display.Lines}
	}
	return result, nil
}
