package headless

import (
	"testing"

	"github.com/geekjam/ezpi/internal/agent"
)

func TestToolLine(t *testing.T) {
	cases := []struct {
		name string
		tool *agent.ToolEvent
		want string
	}{
		{
			name: "bash",
			tool: &agent.ToolEvent{Name: "bash", Args: map[string]any{"command": "go test ./...", "timeout_s": 120}},
			want: "$ go test ./... (timeout 120s)",
		},
		{
			name: "mcp",
			tool: &agent.ToolEvent{Name: "fake_echo", Args: map[string]any{"text": "hi"}},
			want: `⚙ fake_echo {"text":"hi"}`,
		},
		{
			name: "mcp without arguments",
			tool: &agent.ToolEvent{Name: "fake_ping"},
			want: "⚙ fake_ping",
		},
		{
			name: "bash fallback",
			tool: &agent.ToolEvent{Name: "bash"},
			want: "$ bash",
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := toolLine(test.tool); got != test.want {
				t.Errorf("toolLine() = %q; want %q", got, test.want)
			}
		})
	}
}
