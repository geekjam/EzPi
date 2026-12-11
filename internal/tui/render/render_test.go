package render

import (
	"strings"
	"testing"
	"time"

	"charm.land/lipgloss/v2"
)

func TestSpinnerDeterministic(t *testing.T) {
	spinner := NewSpinner([]string{"Pondering", "Noodling"})
	if spinner.Word() != "Pondering" || spinner.Frame() != "✳" {
		t.Fatalf("initial = %q %q", spinner.Word(), spinner.Frame())
	}
	spinner.Advance()
	if spinner.Word() != "Noodling" || spinner.Frame() != "✢" {
		t.Fatalf("after one tick = %q %q", spinner.Word(), spinner.Frame())
	}
	spinner.Advance()
	if spinner.Word() != "Pondering" || spinner.Frame() != "✶" {
		t.Fatalf("words and frames must wrap, got %q %q", spinner.Word(), spinner.Frame())
	}
	line := spinner.Line(nil, 40, 1500*time.Millisecond)
	if !strings.Contains(line, "Pondering...") || !strings.Contains(line, "(1.5s)") {
		t.Errorf("line = %q", line)
	}
	if width := lipgloss.Width(line); width != 40 {
		t.Errorf("line width = %d; want 40: %q", width, line)
	}
}

func TestToolFolding(t *testing.T) {
	call := ToolCall{Command: "ls", Output: "a\nb\nc\nd\ne"}
	collapsed := Tool(nil, call, 60, false, "ctrl+o")
	if !strings.Contains(collapsed, "2 earlier lines") {
		t.Errorf("collapsed = %q", collapsed)
	}
	if !strings.Contains(collapsed, "d") || !strings.Contains(collapsed, "e") {
		t.Errorf("collapsed must keep the tail: %q", collapsed)
	}
	full := Tool(nil, call, 60, true, "ctrl+o")
	for _, want := range []string{"a", "b", "c", "d", "e"} {
		if !strings.Contains(full, want) {
			t.Errorf("expanded output missing %q: %q", want, full)
		}
	}
	if strings.Contains(full, "earlier lines") {
		t.Errorf("expanded output should not show the folding hint: %q", full)
	}
}

func TestToolErrorExpandsTail(t *testing.T) {
	var sb strings.Builder
	for i := 0; i < 30; i++ {
		sb.WriteString("line\n")
	}
	call := ToolCall{Command: "false", Output: sb.String(), IsError: true, ExitCode: 1, Duration: 300 * time.Millisecond}
	view := Tool(nil, call, 60, false, "ctrl+o")
	if strings.Count(view, "line") < 12 {
		t.Errorf("failed calls must expand the tail: %q", view)
	}
	if !strings.Contains(view, "exit 1") || !strings.Contains(view, "0.3s") {
		t.Errorf("error status missing: %q", view)
	}
}

func TestFormatDuration(t *testing.T) {
	tests := map[time.Duration]string{
		0:                              "0.0s",
		300 * time.Millisecond:         "0.3s",
		12 * time.Second:               "12s",
		2*time.Minute + 10*time.Second: "2m 10s",
		3 * time.Minute:                "3m",
	}
	for duration, want := range tests {
		if got := FormatDuration(duration); got != want {
			t.Errorf("FormatDuration(%v) = %q; want %q", duration, got, want)
		}
	}
}

func TestWorkedFor(t *testing.T) {
	line := WorkedFor(nil, 2*time.Minute+10*time.Second, 3, "")
	if line != "Worked for 2m 10s · 3 commands" {
		t.Errorf("line = %q", line)
	}
	if line := WorkedFor(nil, time.Second, 1, ""); line != "Worked for 1.0s · 1 command" {
		t.Errorf("singular = %q", line)
	}
}
