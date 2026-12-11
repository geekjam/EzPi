package agent

import (
	"fmt"
	"strings"
)

// Activity phrases shown on the TUI working line (Standards.md §9.1). The
// agent owns the wording so the TUI only renders it; the --json stream ignores
// Event.Activity.
const (
	ActivityWorking    = "Working"
	ActivityThinking   = "Thinking"
	ActivityWriting    = "Writing"
	ActivityCompacting = "Summarizing context"
)

// ActivityForTool returns the working-line phrase for one tool call: the
// single-lined command for bash, the tool name otherwise.
func ActivityForTool(tool ToolEvent) string {
	name := strings.TrimSpace(tool.Name)
	if name == "" {
		return ActivityWorking
	}
	if name != "bash" {
		return name
	}
	command := singleLine(stringValue(tool.Args["command"]))
	if command == "" {
		return ActivityWorking
	}
	return "Running " + command
}

// activityForRetry returns the working-line phrase for one retry attempt.
func activityForRetry(retry RetryEvent) string {
	return fmt.Sprintf("Retrying in %.0fs (attempt %d)", retry.WaitS, retry.Attempt)
}

// singleLine collapses every whitespace run, including newlines and tabs, into
// one space so a multi-line command fits on the working line.
func singleLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

// stringValue reads one string argument, tolerating a missing or mistyped key.
func stringValue(value any) string {
	text, _ := value.(string)
	return text
}
