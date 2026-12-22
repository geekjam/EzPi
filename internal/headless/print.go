// Package headless implements the two non-interactive output modes shared by
// the agent events: -p (process on stderr, final summary on stdout) and --json
// (one schema-1 event per line on stdout).
package headless

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/geekjam/ezpi/internal/agent"
)

// Print runs the agent and writes the process log to errOut and the final
// assistant summary to out (Standards.md §10).
func Print(ctx context.Context, ag *agent.Agent, prompt string, out, errOut io.Writer) error {
	return PrintWithImages(ctx, ag, prompt, nil, out, errOut)
}

// PrintWithImages is Print with images attached to the leading user message
// (task 041). The images share the -p output rules: stdout is still the final
// summary only, the process log goes to errOut.
func PrintWithImages(ctx context.Context, ag *agent.Agent, prompt string, images []agent.Image, out, errOut io.Writer) error {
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
			fmt.Fprintln(errOut, toolLine(event.Tool))
		case agent.EventToolEnd:
			if event.Tool != nil && event.Tool.IsError {
				if event.Tool.ExitCode != 0 {
					fmt.Fprintf(errOut, "  [command failed: exit %d]\n", event.Tool.ExitCode)
				} else {
					fmt.Fprintln(errOut, "  [tool failed]")
				}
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

	result, err := ag.RunWithImages(ctx, prompt, images)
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

// toolLine renders one started tool for the -p process log: bash keeps the `$`
// prompt, MCP tools use the same `⚙ name {args}` shape as the TUI
// (Standards.md §9.1, §10).
func toolLine(tool *agent.ToolEvent) string {
	if tool.Name != "" && tool.Name != "bash" {
		if args := compactArgs(tool.Args); args != "" {
			return "⚙ " + tool.Name + " " + args
		}
		return "⚙ " + tool.Name
	}
	line := "$ " + commandOf(tool)
	if timeout, ok := tool.Args["timeout_s"]; ok {
		line += fmt.Sprintf(" (timeout %vs)", timeout)
	}
	return line
}

func commandOf(tool *agent.ToolEvent) string {
	if command, ok := tool.Args["command"].(string); ok && command != "" {
		return command
	}
	return tool.Name
}

// compactArgs renders non-bash tool arguments as compact JSON.
func compactArgs(args map[string]any) string {
	if len(args) == 0 {
		return ""
	}
	data, err := json.Marshal(args)
	if err != nil {
		return ""
	}
	return string(data)
}
