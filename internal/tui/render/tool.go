package render

import (
	"fmt"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
)

// ToolCall is the data the transcript keeps for one tool invocation.
type ToolCall struct {
	// Name is the tool name; empty or "bash" renders the shell header.
	Name    string
	Command string
	// Args is the compact JSON arguments of a non-bash tool.
	Args     string
	Timeout  string
	Output   string
	ExitCode int
	IsError  bool
	Detached bool
	LogPath  string
	Duration time.Duration
	// DisplayTitle and DisplayLines are the interface receipt an extension tool
	// reported through renderCall/renderResult. They are already styled for the
	// theme and replace the default header and output (Standards.md §9.1).
	DisplayTitle string
	DisplayLines []string
}

// Tool renders a tool call as a railed block: bash keeps the `$ command`
// header, MCP tools use `⚙ name {args}` in the accent color, then the output
// folds to its tail, then a closing `└` line with the status. The rail and
// indent carry the nesting, so no background fill is needed; failed calls stay
// expanded so the error is visible without pressing ctrl+o (README.md §3.2,
// Standards.md §9.1).
func Tool(theme Colors, call ToolCall, width int, expanded bool, keyExpand string) string {
	headWidth := max(width-2, 12)
	bodyWidth := max(width-4, 8)

	if call.DisplayTitle != "" || len(call.DisplayLines) > 0 {
		return toolDisplay(theme, call, headWidth, bodyWidth, expanded, keyExpand)
	}

	head, headRole := toolHead(call)
	var out strings.Builder
	if expanded {
		// The expanded header keeps the whole command; continuation lines stay
		// indented under the rail.
		header := wrapText(head, headWidth)
		lines := make([]string, 0, len(header))
		for i, line := range header {
			if i > 0 {
				line = blockIndent + line
			}
			lines = append(lines, rail(theme, fg(theme, headRole, line)))
		}
		out.WriteString(strings.Join(lines, "\n"))
	} else {
		out.WriteString(rail(theme, fg(theme, headRole, truncateWidth(head, headWidth))))
	}
	if call.Detached {
		line := "(detached)"
		if call.LogPath != "" {
			line += " log: " + call.LogPath
		}
		for _, wrapped := range wrapText(line, bodyWidth) {
			out.WriteString("\n" + rail(theme, fg(theme, "warning", wrapped)))
		}
	}

	lines := outputLines(call.Output, bodyWidth)
	limit := 0
	if expanded {
		limit = len(lines)
	} else if call.IsError {
		limit = 12
	} else {
		limit = 3
	}
	hidden := len(lines) - limit
	start := 0
	if hidden > 0 {
		hint := fmt.Sprintf(".. (%d earlier lines", hidden)
		if keyExpand != "" {
			hint += ", " + keyExpand + " to expand"
		}
		hint += ")"
		for _, wrapped := range wrapText(hint, bodyWidth) {
			out.WriteString("\n" + rail(theme, blockIndent+fg(theme, "dim", wrapped)))
		}
		start = hidden
	}
	for _, line := range lines[start:] {
		out.WriteString("\n" + rail(theme, blockIndent+fg(theme, "toolOutput", line)))
	}

	status := toolStatus(call)
	if status != "" {
		role := "dim"
		if call.IsError || call.ExitCode != 0 {
			role = "error"
		}
		for i, line := range wrapText(status, headWidth) {
			if i == 0 {
				out.WriteString("\n" + railEnd(theme, fg(theme, role, line)))
				continue
			}
			out.WriteString("\n" + rail(theme, fg(theme, role, line)))
		}
	}
	return out.String()
}

// toolDisplay draws a tool block whose text the tool itself rendered. The
// title heads the block; the lines are the body, folded to their tail like any
// other block (Standards.md §9.1).
func toolDisplay(theme Colors, call ToolCall, headWidth, bodyWidth int, expanded bool, keyExpand string) string {
	var out strings.Builder
	if call.DisplayTitle != "" {
		// The title is already styled by the extension, so it is not wrapped in
		// another theme color.
		if expanded {
			for i, line := range wrapText(call.DisplayTitle, headWidth) {
				if i > 0 {
					line = blockIndent + line
				}
				out.WriteString(rail(theme, line))
				if i < len(wrapText(call.DisplayTitle, headWidth))-1 {
					out.WriteString("\n")
				}
			}
		} else {
			out.WriteString(rail(theme, truncateWidth(call.DisplayTitle, headWidth)))
		}
	}
	lines := call.DisplayLines
	limit := len(lines)
	if !expanded {
		limit = 3
		if call.IsError || call.ExitCode != 0 {
			limit = 12
		}
	}
	hidden := len(lines) - limit
	start := 0
	if hidden > 0 {
		hint := fmt.Sprintf(".. (%d earlier lines", hidden)
		if keyExpand != "" {
			hint += ", " + keyExpand + " to expand"
		}
		hint += ")"
		if out.Len() > 0 {
			out.WriteString("\n")
		}
		out.WriteString(rail(theme, blockIndent+fg(theme, "dim", hint)))
		start = hidden
	}
	for _, line := range lines[start:] {
		if out.Len() > 0 {
			out.WriteString("\n")
		}
		out.WriteString(rail(theme, blockIndent+truncateWidth(line, bodyWidth)))
	}

	status := toolStatus(call)
	if status != "" {
		role := "dim"
		if call.IsError || call.ExitCode != 0 {
			role = "error"
		}
		for i, line := range wrapText(status, headWidth) {
			out.WriteString("\n")
			if i == 0 {
				out.WriteString(railEnd(theme, fg(theme, role, line)))
				continue
			}
			out.WriteString(rail(theme, fg(theme, role, line)))
		}
	}
	return out.String()
}

func toolStatus(call ToolCall) string {
	parts := make([]string, 0, 2)
	switch {
	case call.ExitCode != 0:
		parts = append(parts, fmt.Sprintf("exit %d", call.ExitCode))
	case call.IsError:
		parts = append(parts, "error")
	}
	if call.Duration > 0 {
		parts = append(parts, FormatDuration(call.Duration))
	}
	return strings.Join(parts, " · ")
}

// toolHead returns the header text and the theme role it is drawn with.
// bash keeps the `$` prompt; MCP tools use a gear plus compact arguments so
// the two kinds of call never look alike (Standards.md §9.1).
func toolHead(call ToolCall) (string, string) {
	if call.Name != "" && call.Name != "bash" {
		head := "⚙ " + call.Name
		if call.Args != "" && call.Args != "{}" {
			head += " " + call.Args
		}
		return head, "accent"
	}
	head := "$ " + call.Command
	if call.Timeout != "" {
		head += " (timeout " + call.Timeout + ")"
	}
	return head, "toolTitle"
}

func outputLines(output string, width int) []string {
	output = strings.TrimRight(output, "\n")
	if strings.TrimSpace(output) == "" {
		return nil
	}
	lines := strings.Split(output, "\n")
	wrapped := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.ReplaceAll(line, "\t", "    ")
		if lipgloss.Width(line) <= width {
			wrapped = append(wrapped, line)
			continue
		}
		wrapped = append(wrapped, strings.Split(lipgloss.Wrap(line, width, " "), "\n")...)
	}
	return wrapped
}

// WorkedFor renders the end-of-turn summary line:
//
//	Worked for 2m 10s · 3 commands
//	Worked for 1.2s · 2 tool calls
//	Worked for 4.0s · 1 command · 2 tool calls
func WorkedFor(theme Colors, duration time.Duration, commands, toolCalls int, keyExpand string) string {
	if duration <= 0 && commands == 0 && toolCalls == 0 {
		return ""
	}
	text := "Worked for " + FormatDuration(duration)
	if commands > 0 {
		text += " · " + countLabel(commands, "command")
	}
	if toolCalls > 0 {
		text += " · " + countLabel(toolCalls, "tool call")
	}
	if hint := keyExpand; hint != "" {
		text += " (" + hint + " for details)"
	}
	return fg(theme, "muted", text)
}

func countLabel(n int, singular string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, singular)
	}
	return fmt.Sprintf("%d %ss", n, singular)
}

// FormatDuration shortens durations the way pi prints them (0.3s, 12s, 2m 10s).
func FormatDuration(d time.Duration) string {
	if d <= 0 {
		return "0.0s"
	}
	if d < 10*time.Second {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	minutes := int(d / time.Minute)
	seconds := int((d % time.Minute) / time.Second)
	if seconds == 0 {
		return fmt.Sprintf("%dm", minutes)
	}
	return fmt.Sprintf("%dm %ds", minutes, seconds)
}

// FormatElapsed renders the working line's elapsed time in whole seconds, so
// the text changes once a second instead of ten times (FormatDuration keeps one
// decimal for tool durations).
func FormatElapsed(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	minutes := int(d / time.Minute)
	seconds := int((d % time.Minute) / time.Second)
	if minutes < 60 {
		if seconds == 0 {
			return fmt.Sprintf("%dm", minutes)
		}
		return fmt.Sprintf("%dm %02ds", minutes, seconds)
	}
	hours := minutes / 60
	minutes %= 60
	if minutes == 0 {
		return fmt.Sprintf("%dh", hours)
	}
	return fmt.Sprintf("%dh %02dm", hours, minutes)
}
