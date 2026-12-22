package headless

import (
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/geekjam/ezpi/internal/agent"
)

// JSONSchema is the schema version of the --json event stream.
const JSONSchema = 1

// JSON runs the agent and writes one JSON object per event to out. The first
// event is "session" and the last is "result" (Standards.md §10).
func JSON(ctx context.Context, ag *agent.Agent, prompt string, out io.Writer) error {
	return JSONWithImages(ctx, ag, prompt, nil, out)
}

// JSONWithImages is JSON with images attached to the leading user message
// (task 041). The images are not part of the event stream: the schema stays
// version 1 and an image never reaches stdout, it only enters the session and
// the model context.
func JSONWithImages(ctx context.Context, ag *agent.Agent, prompt string, images []agent.Image, out io.Writer) error {
	encoder := json.NewEncoder(out)
	encoder.SetEscapeHTML(false)
	var writeErr error

	ag.SetOnEvent(func(event agent.Event) {
		if writeErr != nil {
			return
		}
		payload := eventPayload(event)
		if payload == nil {
			return
		}
		if err := encoder.Encode(payload); err != nil {
			writeErr = err
		}
	})

	_, runErr := ag.RunWithImages(ctx, prompt, images)
	if writeErr != nil {
		return fmt.Errorf("headless: write event: %w", writeErr)
	}
	return runErr
}

// eventPayload maps an agent event to its schema-1 JSON object. It returns nil
// for internal events that are not part of the stream.
func eventPayload(event agent.Event) map[string]any {
	switch event.Type {
	case agent.EventSession:
		if event.Session == nil {
			return nil
		}
		return map[string]any{
			"type":    "session",
			"schema":  JSONSchema,
			"id":      event.Session.ID,
			"path":    event.Session.Path,
			"version": event.Session.Version,
			"resumed": event.Session.Resumed,
		}
	case agent.EventModelCall:
		return map[string]any{"type": "model_call", "turn": event.Turn}
	case agent.EventText:
		return map[string]any{"type": "text", "delta": event.Delta}
	case agent.EventReasoning:
		return map[string]any{"type": "reasoning", "delta": event.Delta}
	case agent.EventMessage:
		if event.Message == nil {
			return nil
		}
		return map[string]any{
			"type":   "message",
			"role":   event.Message.Role,
			"text":   event.Message.TextContent(),
			"queued": event.Queued,
		}
	case agent.EventToolStart:
		if event.Tool == nil {
			return nil
		}
		args := event.Tool.Args
		if args == nil {
			args = map[string]any{}
		}
		return map[string]any{"type": "tool_start", "name": event.Tool.Name, "args": args}
	case agent.EventToolOutput:
		name := ""
		if event.Tool != nil {
			name = event.Tool.Name
		}
		if name == "" || event.Delta == "" {
			return nil
		}
		return map[string]any{"type": "tool_output", "name": name, "delta": event.Delta}
	case agent.EventToolEnd:
		if event.Tool == nil {
			return nil
		}
		return map[string]any{
			"type":      "tool_end",
			"name":      event.Tool.Name,
			"result":    event.Tool.Result,
			"exit_code": event.Tool.ExitCode,
			"is_error":  event.Tool.IsError,
		}
	case agent.EventRetry:
		if event.Retry == nil {
			return nil
		}
		return map[string]any{
			"type":    "retry",
			"reason":  event.Retry.Reason,
			"status":  event.Retry.Status,
			"wait_s":  event.Retry.WaitS,
			"attempt": event.Retry.Attempt,
		}
	case agent.EventMemoryCurateStart:
		if event.Compaction == nil {
			return nil
		}
		return map[string]any{
			"type":             "memory_curate_start",
			"reason":           event.Compaction.Reason,
			"estimated_tokens": event.Compaction.EstimatedTokens,
		}
	case agent.EventMemoryCurated:
		if event.Compaction == nil {
			return nil
		}
		payload := map[string]any{
			"type":          "memory_curated",
			"reason":        event.Compaction.Reason,
			"tokens_before": event.Compaction.TokensBefore,
			"tokens_after":  event.Compaction.TokensAfter,
			"page":          event.Compaction.Page,
			"archive":       event.Compaction.Archive,
		}
		if event.Compaction.Usage != nil {
			payload["usage"] = event.Compaction.Usage
		}
		return payload
	case agent.EventMemoryCurateFail:
		if event.Compaction == nil {
			return nil
		}
		payload := map[string]any{
			"type":   "memory_curate_failed",
			"reason": event.Compaction.Reason,
			"error":  event.Compaction.Error,
		}
		// A failed curation still spends tokens; report them so a consumer can
		// account for the cost. paused marks the failure that stopped
		// automatic curation (task 025).
		if event.Compaction.Usage != nil {
			payload["usage"] = event.Compaction.Usage
		}
		if event.Compaction.Paused {
			payload["paused"] = true
		}
		return payload
	case agent.EventResult:
		if event.Result == nil {
			return nil
		}
		return map[string]any{
			"type":    "result",
			"status":  event.Result.Status,
			"summary": event.Result.Summary,
			"session": event.Result.Session,
			"model":   event.Result.Model,
			"usage":   event.Result.Usage,
		}
	default:
		return nil
	}
}
