package headless

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/geekjam/ezpi/internal/agent"
	"github.com/geekjam/ezpi/internal/provider"
	"github.com/geekjam/ezpi/internal/provider/fake"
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

func TestPrintWithImages(t *testing.T) {
	p := fake.New(fake.Step{Text: "seen"})
	ag, err := agent.New(agent.Options{
		Provider: p,
		Model:    provider.Model{ID: "fake-model", API: "fake", MaxTokens: 4096, Input: []string{"text", "image"}},
		Session:  agent.SessionInfo{Schema: 1, ID: "s1", Path: "/tmp/s1.jsonl", Version: 3},
		Retry:    agent.RetryPolicy{Enabled: false},
	})
	if err != nil {
		t.Fatalf("agent.New: %v", err)
	}
	var out, errOut bytes.Buffer
	if err := PrintWithImages(context.Background(), ag, "look", []agent.Image{{Data: "aGk=", MimeType: "image/png"}}, &out, &errOut); err != nil {
		t.Fatalf("PrintWithImages: %v", err)
	}
	if out.String() != "seen\n" {
		t.Errorf("stdout = %q", out.String())
	}
	if strings.Contains(out.String()+errOut.String(), "aGk=") {
		t.Errorf("image data leaked into -p output")
	}
}
