// Package headless implements the two non-interactive output modes shared by
// the agent events: -p (process on stderr, final summary on stdout) and --json
// (one schema-1 event per line on stdout).
package headless

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/cnjam/ezpi/internal/agent"
)

// Print runs the agent and writes the process log to errOut and the final
// assistant summary to out (Standards.md §10).
func Print(ctx context.Context, ag *agent.Agent, prompt string, out, errOut io.Writer) error {
	var pending strings.Builder
	pendingTurn := 0

	flush := func(w io.Writer) {
		text := pending.String()
		pending.Reset()
		if text == "" {
			return
		}
		if !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		fmt.Fprint(w, text)
	}

	ag.SetOnEvent(func(event agent.Event) {
		switch event.Type {
		case agent.EventText:
			if event.Turn != pendingTurn {
				flush(errOut)
				pendingTurn = event.Turn
			}
			pending.WriteString(event.Delta)
		case agent.EventToolStart:
			flush(errOut)
			if event.Tool == nil {
				return
			}
			fmt.Fprintf(errOut, "$ %s", commandOf(event.Tool))
			if timeout, ok := event.Tool.Args["timeout_s"]; ok {
				fmt.Fprintf(errOut, " (timeout %vs)", timeout)
			}
			fmt.Fprintln(errOut)
		case agent.EventToolEnd:
			if event.Tool != nil && event.Tool.IsError {
				fmt.Fprintf(errOut, "  [command failed: exit %d]\n", event.Tool.ExitCode)
			}
		case agent.EventRetry:
			// Partial text from the failed attempt is discarded, matching the
			// agent's own retry semantics.
			pending.Reset()
			if event.Retry == nil {
				return
			}
			fmt.Fprintf(errOut, "retry %d: %s", event.Retry.Attempt, event.Retry.Reason)
			if event.Retry.Status != 0 {
				fmt.Fprintf(errOut, " (HTTP %d)", event.Retry.Status)
			}
			fmt.Fprintf(errOut, ", waiting %.1fs\n", event.Retry.WaitS)
		}
	})

	result, err := ag.Run(ctx, prompt)
	if err != nil {
		flush(errOut)
		return err
	}
	if pending.Len() > 0 {
		flush(out)
	} else if result != nil && result.Summary != "" {
		text := result.Summary
		if !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		fmt.Fprint(out, text)
	}
	return nil
}

func commandOf(tool *agent.ToolEvent) string {
	if command, ok := tool.Args["command"].(string); ok && command != "" {
		return command
	}
	return tool.Name
}
