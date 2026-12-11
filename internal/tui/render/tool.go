package render

import (
	"fmt"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
)

// ToolCall is the data the transcript keeps for one tool invocation.
type ToolCall struct {
	Command  string
	Timeout  string
	Output   string
	ExitCode int
	IsError  bool
	Detached bool
	LogPath  string
	Duration time.Duration
}

// Tool renders a bash tool call: one `$ command` line, then the output folded
// to its tail. Failed calls stay expanded so the error is visible without
// pressing ctrl+o (README.md §4, Standards.md §9.1).
func Tool(theme Colors, call ToolCall, width int, expanded bool, keyExpand string) string {
	if width < 20 {
		width = 20
	}
	var out strings.Builder
	header := "$ " + call.Command
	if call.Timeout != "" {
		header += " (timeout " + call.Timeout + ")"
	}
	out.WriteString(fg(theme, "toolTitle", header))
	if call.Detached {
		out.WriteString(fg(theme, "warning", " (detached)"))
		if call.LogPath != "" {
			out.WriteString(fg(theme, "dim", " log: "+call.LogPath))
		}
	}

	lines := outputLines(call.Output, width)
	limit := 0
	if expanded {
		limit = len(lines)
	} else if call.IsError {
		limit = 12
	} else {
		limit = 3
	}
	hidden := len(lines) - limit
	if hidden > 0 {
		hint := fmt.Sprintf(".. (%d earlier lines, %s to expand)", hidden, keyExpand)
		out.WriteString("\n" + fg(theme, "dim", hint))
	}
	start := 0
	if hidden > 0 {
		start = hidden
	}
	for _, line := range lines[start:] {
		out.WriteString("\n" + fg(theme, "toolOutput", line))
	}

	status := toolStatus(call)
	if status != "" {
		role := "dim"
		if call.IsError || call.ExitCode != 0 {
			role = "error"
		}
		out.WriteString("\n" + fg(theme, role, status))
	}
	return out.String()
}

func toolStatus(call ToolCall) string {
	parts := make([]string, 0, 2)
	if call.IsError || call.ExitCode != 0 {
		parts = append(parts, fmt.Sprintf("exit %d", call.ExitCode))
	}
	if call.Duration > 0 {
		parts = append(parts, FormatDuration(call.Duration))
	}
	return strings.Join(parts, " · ")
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
func WorkedFor(theme Colors, duration time.Duration, commands int, keyExpand string) string {
	if duration <= 0 && commands == 0 {
		return ""
	}
	text := "Worked for " + FormatDuration(duration)
	if commands > 0 {
		label := "commands"
		if commands == 1 {
			label = "command"
		}
		text += fmt.Sprintf(" · %d %s", commands, label)
	}
	if hint := keyExpand; hint != "" {
		text += " (" + hint + " for details)"
	}
	return fg(theme, "muted", text)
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
