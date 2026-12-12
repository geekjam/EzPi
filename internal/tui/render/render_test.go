package render

import (
	"strings"
	"testing"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestSpinnerDeterministic(t *testing.T) {
	spinner := NewSpinner("")
	if spinner.Message() != DefaultActivity || spinner.Frame() != "✳" {
		t.Fatalf("initial = %q %q", spinner.Message(), spinner.Frame())
	}
	spinner.SetMessage("Thinking")
	spinner.Advance()
	if spinner.Message() != "Thinking" || spinner.Frame() != "✢" {
		t.Fatalf("after one tick = %q %q", spinner.Message(), spinner.Frame())
	}
	spinner.SetMessage("")
	if spinner.Message() != DefaultActivity {
		t.Fatalf("an empty message must fall back to the default, got %q", spinner.Message())
	}
	for range len(workingFrames) {
		spinner.Advance()
	}
	if spinner.Frame() != "✢" {
		t.Fatalf("frames must wrap, got %q", spinner.Frame())
	}

	spinner = NewSpinner("Running go test ./...")
	line := spinner.Line(nil, 60, 1500*time.Millisecond)
	if !strings.Contains(line, "Running go test ./...") || !strings.Contains(line, "(1s)") {
		t.Errorf("line = %q", line)
	}
	if strings.Contains(line, "1.5s") {
		t.Errorf("the working line must use whole seconds: %q", line)
	}
	if !strings.Contains(line, "✳  Running") {
		t.Errorf("the star must be followed by two spaces: %q", line)
	}
	if width := lipgloss.Width(line); width != 60 {
		t.Errorf("line width = %d; want 60: %q", width, line)
	}
	narrow := spinner.Line(nil, 30, 1500*time.Millisecond)
	if !strings.Contains(narrow, "Running go test") || strings.Contains(narrow, "─") {
		t.Errorf("a narrow terminal must drop the dashes: %q", narrow)
	}
}

func TestSpinnerLineForBorder(t *testing.T) {
	spinner := NewSpinner("Reading")
	for _, width := range []int{30, 60, 120} {
		line := spinner.Line(nil, width, 0)
		if got := lipgloss.Width(line); got != width {
			t.Errorf("width %d: line width = %d: %q", width, got, line)
		}
		if strings.Contains(line, "(") {
			t.Errorf("width %d: the border mode must not show elapsed: %q", width, line)
		}
	}

	// The caller appends the pill; both parts must add up to the terminal
	// width so the border never wraps.
	pill := " ↓ Jump to latest message · ctrl+end "
	line := spinner.Line(nil, 80-lipgloss.Width(pill), 0) + pill
	if got := lipgloss.Width(line); got != 80 {
		t.Errorf("spinner + pill width = %d; want 80: %q", got, line)
	}

	silent := NewSpinner(strings.Repeat("x", 60))
	narrow := silent.Line(nil, 30, 0)
	if strings.Contains(narrow, "─") || strings.Contains(narrow, "(") {
		t.Errorf("a narrow border must drop dashes and elapsed: %q", narrow)
	}
}

func TestTruncateActivity(t *testing.T) {
	if got := TruncateActivity("Running ls"); got != "Running ls" {
		t.Errorf("short message = %q", got)
	}
	got := TruncateActivity(strings.Repeat("x", 60))
	if lipgloss.Width(got) != maxActivityWidth {
		t.Errorf("width = %d; want %d: %q", lipgloss.Width(got), maxActivityWidth, got)
	}
	if !strings.HasSuffix(got, "…") {
		t.Errorf("truncated message must end with an ellipsis: %q", got)
	}
}

func TestFormatElapsed(t *testing.T) {
	tests := map[time.Duration]string{
		0:                                     "0s",
		9 * time.Second:                       "9s",
		59*time.Second + 900*time.Millisecond: "59s",
		65 * time.Second:                      "1m 05s",
		2 * time.Minute:                       "2m",
		3*time.Hour + 2*time.Minute:           "3h 02m",
		time.Hour:                             "1h",
	}
	for duration, want := range tests {
		if got := FormatElapsed(duration); got != want {
			t.Errorf("FormatElapsed(%v) = %q; want %q", duration, got, want)
		}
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
	for _, line := range strings.Split(ansi.Strip(collapsed), "\n") {
		if !strings.HasPrefix(line, "│ ") && !strings.HasPrefix(line, "└ ") {
			t.Errorf("every tool line must sit on the rail: %q", line)
		}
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
	if !strings.Contains(ansi.Strip(view), "└ exit 1 · 0.3s") {
		t.Errorf("the status line must close the block on the rail: %q", view)
	}
}

func TestToolRailAlignment(t *testing.T) {
	long := ToolCall{
		Command:  "go test ./... -run TestEntryAtLine -count=1",
		Output:   "a\nb\nc\nd\ne",
		Duration: 2500 * time.Millisecond,
	}
	tests := []struct {
		name     string
		call     ToolCall
		expanded bool
	}{
		{name: "collapsed", call: long},
		{name: "expanded", call: long, expanded: true},
		{name: "failing", call: ToolCall{Command: "false", Output: "boom", IsError: true, ExitCode: 1}},
		{name: "pending", call: ToolCall{Command: "sleep 1"}},
		{name: "detached", call: ToolCall{Command: "serve", Detached: true, LogPath: "/tmp/serve.log"}},
		{name: "mcp", call: ToolCall{Name: "zword_decompile", Args: `{"address":"0x401000","depth":2}`, Output: "ok"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, width := range []int{24, 40, 64} {
				view := Tool(nil, tt.call, width, tt.expanded, "ctrl+o")
				for _, line := range strings.Split(view, "\n") {
					plain := ansi.Strip(line)
					if !strings.HasPrefix(plain, "│ ") && !strings.HasPrefix(plain, "└ ") {
						t.Errorf("width %d: line %q must sit on the rail", width, plain)
					}
					if got := lipgloss.Width(line); got > width {
						t.Errorf("width %d: line %q is %d cells", width, plain, got)
					}
				}
			}
		})
	}
}

func TestToolCommandTruncation(t *testing.T) {
	call := ToolCall{Command: "rg --color=never -n TODO ./internal ./cmd --glob !*_test.go", Output: "x"}
	collapsed := strings.Split(ansi.Strip(Tool(nil, call, 40, false, "ctrl+o")), "\n")[0]
	if !strings.HasPrefix(collapsed, "│ $ ") || !strings.HasSuffix(collapsed, "…") {
		t.Errorf("a collapsed header must truncate on one line: %q", collapsed)
	}
	expanded := ansi.Strip(Tool(nil, call, 40, true, "ctrl+o"))
	if !strings.Contains(expanded, "--glob") {
		t.Errorf("an expanded header must keep the whole command: %q", expanded)
	}
	if strings.Contains(expanded, "…") {
		t.Errorf("an expanded header must not truncate: %q", expanded)
	}
}

func TestThinkingGlyphs(t *testing.T) {
	tests := []struct {
		name     string
		text     string
		expanded bool
		hidden   bool
		want     string
	}{
		{name: "collapsed counts lines", text: "one\ntwo\nthree", want: "◇ Thinking · 3 lines (ctrl+o to expand)"},
		{name: "collapsed single line", text: "only", want: "◇ Thinking (ctrl+o to expand)"},
		{name: "hidden", text: "only", hidden: true, want: "◇ Thinking"},
		{name: "expanded", text: "alpha\nbeta", expanded: true, want: "◇ Thinking\n  alpha\n  beta"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ansi.Strip(Thinking(nil, tt.text, 60, tt.expanded, tt.hidden, "ctrl+o")); got != tt.want {
				t.Errorf("Thinking() = %q; want %q", got, tt.want)
			}
		})
	}
	// Narrow terminals must still fit: the hint wraps under a 2-cell indent.
	for _, width := range []int{20, 32} {
		for _, expanded := range []bool{false, true} {
			view := Thinking(nil, strings.Repeat("word ", 12), width, expanded, false, "ctrl+o")
			for _, line := range strings.Split(view, "\n") {
				if got := lipgloss.Width(line); got > width {
					t.Errorf("width %d expanded=%v: line %q is %d cells", width, expanded, ansi.Strip(line), got)
				}
			}
		}
	}
}

func TestNotePrefix(t *testing.T) {
	if got := ansi.Strip(Note(nil, "Worked for 4.1s · 1 command", 60)); got != "· Worked for 4.1s · 1 command" {
		t.Errorf("Note() = %q", got)
	}
	const width = 20
	wrapped := Note(nil, strings.Repeat("word ", 10), width)
	for _, line := range strings.Split(wrapped, "\n") {
		plain := ansi.Strip(line)
		if !strings.HasPrefix(plain, "· ") {
			t.Errorf("line %q must keep the bullet", plain)
		}
		if got := lipgloss.Width(line); got > width {
			t.Errorf("line %q is %d cells; want <= %d", plain, got, width)
		}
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
	cases := []struct {
		name      string
		duration  time.Duration
		commands  int
		toolCalls int
		want      string
	}{
		{"commands", 2*time.Minute + 10*time.Second, 3, 0, "Worked for 2m 10s · 3 commands"},
		{"one command", time.Second, 1, 0, "Worked for 1.0s · 1 command"},
		{"tool calls", time.Second, 0, 2, "Worked for 1.0s · 2 tool calls"},
		{"one tool call", time.Second, 0, 1, "Worked for 1.0s · 1 tool call"},
		{"mixed", time.Second, 1, 2, "Worked for 1.0s · 1 command · 2 tool calls"},
		{"empty", 0, 0, 0, ""},
	}
	for _, test := range cases {
		if got := WorkedFor(nil, test.duration, test.commands, test.toolCalls, ""); got != test.want {
			t.Errorf("%s: got %q; want %q", test.name, got, test.want)
		}
	}
}

func TestToolMCPHeader(t *testing.T) {
	call := ToolCall{
		Name:     "fake_echo",
		Args:     `{"text":"hi"}`,
		Output:   "echo: hi",
		Duration: 100 * time.Millisecond,
	}
	view := ansi.Strip(Tool(nil, call, 60, false, "ctrl+o"))
	first := strings.Split(view, "\n")[0]
	if !strings.HasPrefix(first, "│ ⚙ fake_echo ") {
		t.Errorf("MCP header = %q", first)
	}
	if !strings.Contains(first, `{"text":"hi"}`) {
		t.Errorf("MCP header lost the arguments: %q", first)
	}
	if strings.Contains(view, "$ ") {
		t.Errorf("MCP header must not use the bash prompt: %q", view)
	}
	if !strings.Contains(view, "└ 0.1s") {
		t.Errorf("MCP status line = %q", view)
	}
}

func TestToolMCPErrorStatus(t *testing.T) {
	view := ansi.Strip(Tool(nil, ToolCall{Name: "fake_fail", Output: "boom", IsError: true}, 60, false, "ctrl+o"))
	if !strings.Contains(view, "└ error") {
		t.Errorf("MCP failure should close with error: %q", view)
	}
	if strings.Contains(view, "exit 0") {
		t.Errorf("MCP failure must not claim exit 0: %q", view)
	}
}

func TestToolMCPEmptyArgs(t *testing.T) {
	view := ansi.Strip(Tool(nil, ToolCall{Name: "fake_ping"}, 60, false, "ctrl+o"))
	first := strings.Split(view, "\n")[0]
	if first != "│ ⚙ fake_ping" {
		t.Errorf("empty arguments should leave just the name: %q", first)
	}
}

func TestToolDisplayBlock(t *testing.T) {
	call := ToolCall{
		Name:         "ask_user_question",
		DisplayTitle: "Ask · Library · Approach",
		DisplayLines: []string{"✓ Beta", "Which library?", "✎ note"},
		Duration:     1500 * time.Millisecond,
	}
	view := Tool(nil, call, 60, false, "ctrl+o")
	plain := ansi.Strip(view)
	for _, want := range []string{"Ask · Library · Approach", "✓ Beta", "Which library?", "✎ note", "└ 1.5s"} {
		if !strings.Contains(plain, want) {
			t.Errorf("display block missing %q: %q", want, plain)
		}
	}
	if strings.Contains(plain, "⚙") {
		t.Errorf("display block must not draw the default header: %q", plain)
	}
	for _, line := range strings.Split(plain, "\n") {
		if !strings.HasPrefix(line, "│ ") && !strings.HasPrefix(line, "└ ") {
			t.Errorf("every display line must sit on the rail: %q", line)
		}
	}
}

func TestToolDisplayFoldsTail(t *testing.T) {
	lines := make([]string, 0, 10)
	for i := 0; i < 10; i++ {
		lines = append(lines, "line "+itoa(i))
	}
	call := ToolCall{Name: "anything", DisplayTitle: "Title", DisplayLines: lines}
	collapsed := ansi.Strip(Tool(nil, call, 60, false, "ctrl+o"))
	if !strings.Contains(collapsed, "7 earlier lines") {
		t.Errorf("collapsed = %q", collapsed)
	}
	if !strings.Contains(collapsed, "line 9") || strings.Contains(collapsed, "line 0") {
		t.Errorf("collapsed must keep the tail: %q", collapsed)
	}
	expanded := ansi.Strip(Tool(nil, call, 60, true, "ctrl+o"))
	for _, want := range lines {
		if !strings.Contains(expanded, want) {
			t.Errorf("expanded display missing %q: %q", want, expanded)
		}
	}
	if strings.Contains(expanded, "earlier lines") {
		t.Errorf("expanded display keeps the folding hint: %q", expanded)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}
