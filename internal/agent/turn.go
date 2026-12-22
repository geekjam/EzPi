package agent

import (
	"context"
	"fmt"
	"time"

	"github.com/geekjam/ezpi/internal/pi"
	"github.com/geekjam/ezpi/internal/provider"
	"github.com/geekjam/ezpi/internal/tool"
)

// runTurn performs one model request, including retries. It reports the number
// of retries and the wall-clock duration for the journal.
func (a *Agent) runTurn(ctx context.Context) (pi.Message, int, time.Duration, error) {
	request := provider.Request{
		Model:    a.options.Model,
		System:   a.options.System,
		Messages: a.requestMessages(),
		Tools:    a.options.Tools.Specs(),
		Thinking: a.options.Thinking,
		// Clamp the output budget to what remains of the context window so
		// input and output together fit (task 036).
		MaxTokens: clampMaxTokensToWindow(a.requestInputTokens(), a.options.ContextWindow, a.options.Model.MaxTokens),
	}
	start := a.now()
	assistant, retries, err := a.streamWithRetry(ctx, request)
	duration := a.now().Sub(start)
	if err != nil {
		// The partial message travels with the error so an interrupted turn
		// can still be recorded (see Agent.Run).
		return assistant, retries, duration, err
	}
	assistant.Timestamp = a.now().UnixMilli()
	return assistant, retries, duration, nil
}

// streamWithRetry streams one request, retrying rate-limit, transient, and
// network failures with exponential backoff. A partial attempt is discarded
// when it is retried; when the last attempt fails its partial content is
// returned together with the error.
func (a *Agent) streamWithRetry(ctx context.Context, request provider.Request) (pi.Message, int, error) {
	policy := a.options.Retry
	for attempt := 0; ; attempt++ {
		assistant, err := a.streamOnce(ctx, request, true)
		if err == nil {
			return assistant, attempt, nil
		}
		if ctx.Err() != nil {
			return assistant, attempt, ctx.Err()
		}
		reason, status, retryAfter, retryable := classifyRetry(err)
		if !retryable || !policy.Enabled || attempt >= policy.MaxRetries {
			return assistant, attempt, err
		}
		wait := policy.delay(attempt, retryAfter)
		retry := RetryEvent{Reason: reason, Status: status, WaitS: wait.Seconds(), Attempt: attempt + 1}
		a.emit(Event{Type: EventRetry, Turn: a.turn, Retry: &retry, Activity: activityForRetry(retry)})
		if err := sleepContext(ctx, wait); err != nil {
			return pi.Message{}, attempt, err
		}
	}
}

// streamOnce consumes one provider stream into an assistant message. On a
// stream error it returns the content aggregated so far together with the
// error, so the caller can decide whether to keep an interrupted turn.
func (a *Agent) streamOnce(ctx context.Context, request provider.Request, emitEvents bool) (pi.Message, error) {
	stream, err := a.options.Provider.Stream(ctx, request)
	if err != nil {
		return pi.Message{}, err
	}
	defer stream.Close()

	var blocks []pi.ContentBlock
	usage := pi.Usage{}
	stop := pi.StopReasonStop
	done := false

	build := func(stopReason pi.StopReason) pi.Message {
		assistant := pi.NewAssistantMessage(blocks...)
		assistant.API = a.options.Provider.API()
		assistant.Provider = a.options.Provider.ID()
		assistant.Model = request.Model.ID
		assistant.Usage = &usage
		assistant.StopReason = stopReason
		return assistant
	}

	for event := range stream.Events() {
		switch event.Type {
		case provider.EventText:
			if event.Text == "" {
				continue
			}
			if n := len(blocks); n > 0 && blocks[n-1].Type == pi.BlockText {
				blocks[n-1].Text += event.Text
			} else {
				blocks = append(blocks, pi.NewTextBlock(event.Text))
			}
			if emitEvents {
				a.emit(Event{Type: EventText, Turn: a.turn, Delta: event.Text, Activity: ActivityWriting})
			}
		case provider.EventThinking:
			if event.Text != "" {
				if n := len(blocks); n > 0 && blocks[n-1].Type == pi.BlockThinking {
					blocks[n-1].Thinking += event.Text
				} else {
					blocks = append(blocks, pi.NewThinkingBlock(event.Text, ""))
				}
				if emitEvents {
					a.emit(Event{Type: EventReasoning, Turn: a.turn, Delta: event.Text, Activity: ActivityThinking})
				}
			}
			if event.Signature != "" || event.ItemID != "" {
				index := lastThinkingBlock(blocks)
				if index < 0 {
					blocks = append(blocks, pi.ContentBlock{Type: pi.BlockThinking})
					index = len(blocks) - 1
				}
				if event.Signature != "" {
					blocks[index].ThinkingSignature = event.Signature
				}
				if event.ItemID != "" {
					blocks[index].ID = event.ItemID
				}
			}
		case provider.EventToolCall:
			if event.ToolCall == nil {
				continue
			}
			arguments := event.ToolCall.Arguments
			if arguments == nil {
				arguments = map[string]any{}
			}
			blocks = append(blocks, pi.NewToolCallBlock(event.ToolCall.ID, event.ToolCall.Name, arguments))
		case provider.EventUsage:
			if event.Usage != nil {
				usage = *event.Usage
				usage.Cost = nil
			}
		case provider.EventDone:
			done = true
			stop = event.StopReason
		case provider.EventError:
			if event.Err == nil {
				event.Err = &provider.Error{Kind: provider.ErrorTransient, Message: "provider reported an empty error"}
			}
			return build(pi.StopReasonError), event.Err
		}
	}
	if !done {
		stopReason := pi.StopReasonError
		if ctx.Err() != nil {
			stopReason = pi.StopReasonAborted
		}
		return build(stopReason), &provider.Error{
			Kind:    provider.ErrorTransient,
			Message: "stream ended without a done event",
		}
	}
	return build(stop), nil
}

// skipTool answers a tool call that must not run, currently one from a
// response truncated at the output token limit (StopReason length). Its
// arguments may be cut mid-JSON, so the result asks the model to re-issue the
// call and the event pair keeps the TUI and --json output complete.
func (a *Agent) skipTool(call pi.ContentBlock) pi.Message {
	reason := fmt.Sprintf("Tool call %q was not executed: the response hit the output token limit, "+
		"so its arguments may be truncated. Re-issue the tool call with complete arguments.", call.Name)
	started := ToolEvent{Name: call.Name, Args: call.Arguments}
	a.emit(Event{Type: EventToolStart, Turn: a.turn, Tool: &started, Activity: ActivityForTool(started)})
	a.emit(Event{Type: EventToolEnd, Turn: a.turn, Tool: &ToolEvent{
		Name: call.Name, Args: call.Arguments, Result: reason, ExitCode: -1, IsError: true,
	}, Activity: ActivityWorking})
	message := pi.NewToolResultMessage(call.ID, call.Name, reason, true)
	message.Timestamp = a.now().UnixMilli()
	return message
}

func (a *Agent) runTool(ctx context.Context, call pi.ContentBlock) pi.Message {
	started := ToolEvent{Name: call.Name, Args: call.Arguments}
	if describer, ok := a.options.Tools.Lookup(call.Name); ok {
		if d, isDescriber := describer.(tool.Describer); isDescriber {
			started.Display = d.DescribeCall(ctx, call.Arguments)
		}
	}
	a.emit(Event{Type: EventToolStart, Turn: a.turn, Tool: &started, Activity: ActivityForTool(started)})
	// Stream the tool's output while it runs (bash reports every chunk through
	// the context sink). The stream is closed before tool_end is emitted, so
	// the event order is always tool_start → tool_output* → tool_end.
	turn := a.turn
	stream := newToolStream(call.Name, func(delta string) {
		a.emit(Event{Type: EventToolOutput, Turn: turn, Tool: &ToolEvent{Name: call.Name}, Delta: delta})
	})
	ctx = tool.WithOutputSink(ctx, stream.Push)
	start := a.now()
	result, err := a.callTool(ctx, call)
	stream.Close()
	if err != nil {
		result = tool.Result{Text: "error: " + err.Error(), IsError: true, ExitCode: -1}
		if ctx.Err() != nil {
			result.Text = "interrupted: " + ctx.Err().Error()
		}
		result.Images = nil
	}
	// Tool images (MCP image blocks) are normalized and attached to the tool
	// result message; the text gains the hints and omission notices.
	imageBlocks := a.normalizeToolImages(&result)
	duration := time.Duration(0)
	if a.now != nil {
		duration = a.now().Sub(start)
	}
	a.emit(Event{Type: EventToolEnd, Turn: a.turn, Tool: &ToolEvent{
		Name: call.Name, Args: call.Arguments, Result: result.Text,
		ExitCode: result.ExitCode, IsError: result.IsError,
		Detached: result.Detached, LogPath: result.LogPath, Duration: duration,
		Display: result.Display,
	}, Activity: ActivityWorking})
	message := pi.NewToolResultMessage(call.ID, call.Name, result.Text, result.IsError)
	message.Content = append(message.Content, imageBlocks...)
	message.Timestamp = a.now().UnixMilli()
	return message
}

// callTool runs one tool through the extension hooks: tool_call may block it,
// tool_result may rewrite text, error flag, and display. Hook failures are
// warnings and leave the tool result as it was.
func (a *Agent) callTool(ctx context.Context, call pi.ContentBlock) (tool.Result, error) {
	hooks := a.options.ExtensionHooks
	if hooks != nil {
		reason, err := hooks.ToolCall(ctx, call.Name, call.Arguments)
		if err != nil {
			a.warnf("extension tool_call: %v", err)
		}
		if reason != "" {
			return tool.Result{Text: reason, IsError: true, ExitCode: -1}, nil
		}
	}
	result, err := a.options.Tools.Call(ctx, call.Name, call.Arguments)
	if hooks != nil {
		updated, hookErr := hooks.ToolResult(ctx, call.Name, call.Arguments, result)
		if hookErr != nil {
			a.warnf("extension tool_result: %v", hookErr)
		} else {
			result = updated
		}
	}
	return result, err
}

func (a *Agent) warnf(format string, args ...any) {
	if a.options.Warn != nil {
		a.options.Warn(fmt.Sprintf(format, args...))
	}
}

func lastThinkingBlock(blocks []pi.ContentBlock) int {
	for i := len(blocks) - 1; i >= 0; i-- {
		if blocks[i].Type == pi.BlockThinking {
			return i
		}
	}
	return -1
}
