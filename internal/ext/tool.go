package ext

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"modernc.org/quickjs"

	"github.com/geekjam/ezpi/internal/tool"
)

// Tool is one tool contributed by a JavaScript extension.
type Tool struct {
	host        *Host
	name        string
	description string
	parameters  map[string]any
	snippet     string
	index       int
}

// Name implements tool.Tool.
func (t *Tool) Name() string { return t.name }

// Description implements tool.Tool.
func (t *Tool) Description() string { return t.description }

// InputSchema implements tool.Tool.
func (t *Tool) InputSchema() map[string]any { return t.parameters }

// Snippet returns the one-line system prompt description the extension gave.
func (t *Tool) Snippet() string { return t.snippet }

// Call implements tool.Tool. A thrown or rejected execute becomes an error
// result for the model; a host failure is returned as a Go error.
func (t *Tool) Call(ctx context.Context, args map[string]any) (tool.Result, error) {
	data, err := json.Marshal(args)
	if err != nil {
		return tool.Result{}, fmt.Errorf("extension tool %s: encode arguments: %w", t.name, err)
	}
	out, err := t.host.invokeTool(ctx, t.index, string(data))
	if err != nil {
		if ctx.Err() != nil {
			return tool.Result{}, ctx.Err()
		}
		return tool.Result{Text: "error: " + err.Error(), IsError: true, ExitCode: -1}, nil
	}
	result := tool.Result{Text: out.Text, IsError: out.IsError}
	if out.IsError && result.Text == "" {
		result.Text = "error: extension tool failed"
	}
	display := t.host.renderDisplay(ctx, t.index, "result", map[string]any{
		"args":    args,
		"text":    out.Text,
		"isError": out.IsError,
		"details": out.Details,
	}, t.host.displayWidth())
	if display == nil && out.Display != nil {
		display = &tool.Display{Title: out.Display.Title, Lines: out.Display.Lines}
	}
	if display != nil {
		result.Display = display
	}
	return result, nil
}

// DescribeCall implements tool.Describer: it snapshots renderCall for the TUI
// before the tool runs. The model never sees the display.
func (t *Tool) DescribeCall(ctx context.Context, args map[string]any) *tool.Display {
	return t.host.renderDisplay(ctx, t.index, "call", map[string]any{"args": args}, t.host.displayWidth())
}

// toolOutcome is the JSON `execute` resolves to. Display is the fallback for
// tools that report their transcript block from execute instead of renderResult.
type toolOutcome struct {
	Text    string          `json:"text"`
	IsError bool            `json:"isError"`
	Details json.RawMessage `json:"details"`
	Display *struct {
		Title string   `json:"title"`
		Lines []string `json:"lines"`
	} `json:"display"`
}

// invokeTool calls one extension tool and waits for its promise. The command
// only starts the async function; the wait happens outside the VM goroutine so
// a component mounted by the tool can still be rendered and keyed.
func (h *Host) invokeTool(ctx context.Context, index int, argsJSON string) (toolOutcome, error) {
	settled := make(chan commandResult, 1)
	_, err := h.call(ctx, func() (any, error) {
		promise, err := h.vm.CallValue("__ezpiInvoke", index, argsJSON)
		if err != nil {
			return nil, err
		}
		defer promise.Free()
		if _, err := promise.Then(func(v quickjs.Value) {
			text, err := v.Any()
			if err != nil {
				settled <- commandResult{err: err}
				return
			}
			data, ok := text.(string)
			if !ok {
				settled <- commandResult{err: errors.New("extension tool returned a non-string result")}
				return
			}
			var out toolOutcome
			if err := json.Unmarshal([]byte(data), &out); err != nil {
				settled <- commandResult{err: fmt.Errorf("extension tool result: %w", err)}
				return
			}
			settled <- commandResult{value: out}
		}, func(v quickjs.Value) {
			e := quickjs.ErrorFromValue(v)
			settled <- commandResult{err: errors.New(errorText(e))}
		}); err != nil {
			return nil, err
		}
		return nil, nil
	})
	if err != nil {
		return toolOutcome{}, err
	}
	select {
	case r := <-settled:
		if r.err != nil {
			return toolOutcome{}, r.err
		}
		out, _ := r.value.(toolOutcome)
		return out, nil
	case <-ctx.Done():
		// Closing the component resolves the promise; give the JavaScript a
		// bounded moment to unwind before reporting the cancellation.
		select {
		case r := <-settled:
			if r.err != nil {
				return toolOutcome{}, ctx.Err()
			}
			return toolOutcome{}, ctx.Err()
		case <-time.After(h.opts.Timeout):
			return toolOutcome{}, ctx.Err()
		}
	}
}

// renderDisplay snapshots one renderCall/renderResult result. A nil or empty
// display yields nil so the TUI keeps its default block.
func (h *Host) renderDisplay(ctx context.Context, index int, kind string, payload map[string]any, width int) *tool.Display {
	data, err := json.Marshal(payload)
	if err != nil {
		return nil
	}
	value, err := h.call(ctx, func() (any, error) {
		return h.vm.CallValue("__ezpiRenderTool", index, kind, string(data), width, 0)
	})
	if err != nil {
		return nil
	}
	text, err := valueText(value)
	if err != nil {
		return nil
	}
	var out struct {
		Title string   `json:"title"`
		Lines []string `json:"lines"`
		Error string   `json:"error"`
	}
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		return nil
	}
	if out.Error != "" {
		h.logf("warn", "extension display: %s", out.Error)
		return nil
	}
	if out.Title == "" && len(out.Lines) == 0 {
		return nil
	}
	return &tool.Display{Title: out.Title, Lines: out.Lines}
}

// displayWidth is the width display snapshots are rendered at.
func (h *Host) displayWidth() int {
	width, _ := h.size()
	return width
}

func (h *Host) logf(level, format string, args ...any) {
	if h.opts.Log == nil {
		return
	}
	h.opts.Log(level, fmt.Sprintf(format, args...))
}
