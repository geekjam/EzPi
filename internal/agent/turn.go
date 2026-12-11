package agent

import (
	"context"
	"time"

	"github.com/cnjam/ezpi/internal/pi"
	"github.com/cnjam/ezpi/internal/provider"
	"github.com/cnjam/ezpi/internal/tool"
)

// runTurn performs one model request, including retries. It reports the number
// of retries and the wall-clock duration for the journal.
func (a *Agent) runTurn(ctx context.Context) (pi.Message, int, time.Duration, error) {
	request := provider.Request{
		Model:     a.options.Model,
		System:    a.options.System,
		Messages:  a.requestMessages(),
		Tools:     a.options.Tools.Specs(),
		Thinking:  a.options.Thinking,
		MaxTokens: a.options.Model.MaxTokens,
	}
	start := a.now()
	assistant, retries, err := a.streamWithRetry(ctx, request)
	duration := a.now().Sub(start)
	if err != nil {
		return pi.Message{}, retries, duration, err
	}
	assistant.Timestamp = a.now().UnixMilli()
	return assistant, retries, duration, nil
}

// streamWithRetry streams one request, retrying rate-limit, transient, and
// network failures with exponential backoff. Partial text from a failed
// attempt is discarded.
func (a *Agent) streamWithRetry(ctx context.Context, request provider.Request) (pi.Message, int, error) {
	policy := a.options.Retry
	for attempt := 0; ; attempt++ {
		assistant, err := a.streamOnce(ctx, request, true)
		if err == nil {
			return assistant, attempt, nil
		}
		if ctx.Err() != nil {
			return pi.Message{}, attempt, ctx.Err()
		}
		reason, status, retryAfter, retryable := classifyRetry(err)
		if !retryable || !policy.Enabled || attempt >= policy.MaxRetries {
			return pi.Message{}, attempt, err
		}
		wait := policy.delay(attempt, retryAfter)
		retry := RetryEvent{Reason: reason, Status: status, WaitS: wait.Seconds(), Attempt: attempt + 1}
		a.emit(Event{Type: EventRetry, Turn: a.turn, Retry: &retry, Activity: activityForRetry(retry)})
		if err := sleepContext(ctx, wait); err != nil {
			return pi.Message{}, attempt, err
		}
	}
}

// streamOnce consumes one provider stream into an assistant message.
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
			return pi.Message{}, event.Err
		}
	}
	if !done {
		return pi.Message{}, &provider.Error{
			Kind:    provider.ErrorTransient,
			Message: "stream ended without a done event",
		}
	}

	assistant := pi.NewAssistantMessage(blocks...)
	assistant.API = a.options.Provider.API()
	assistant.Provider = a.options.Provider.ID()
	assistant.Model = request.Model.ID
	assistant.Usage = &usage
	assistant.StopReason = stop
	return assistant, nil
}

func (a *Agent) runTool(ctx context.Context, call pi.ContentBlock) pi.Message {
	started := ToolEvent{Name: call.Name, Args: call.Arguments}
	a.emit(Event{Type: EventToolStart, Turn: a.turn, Tool: &started, Activity: ActivityForTool(started)})
	start := a.now()
	result, err := a.options.Tools.Call(ctx, call.Name, call.Arguments)
	if err != nil {
		result = tool.Result{Text: "error: " + err.Error(), IsError: true, ExitCode: -1}
		if ctx.Err() != nil {
			result.Text = "interrupted: " + ctx.Err().Error()
		}
	}
	duration := time.Duration(0)
	if a.now != nil {
		duration = a.now().Sub(start)
	}
	a.emit(Event{Type: EventToolEnd, Turn: a.turn, Tool: &ToolEvent{
		Name: call.Name, Args: call.Arguments, Result: result.Text,
		ExitCode: result.ExitCode, IsError: result.IsError,
		Detached: result.Detached, LogPath: result.LogPath, Duration: duration,
	}, Activity: ActivityWorking})
	message := pi.NewToolResultMessage(call.ID, call.Name, result.Text, result.IsError)
	message.Timestamp = a.now().UnixMilli()
	return message
}

func lastThinkingBlock(blocks []pi.ContentBlock) int {
	for i := len(blocks) - 1; i >= 0; i-- {
		if blocks[i].Type == pi.BlockThinking {
			return i
		}
	}
	return -1
}
