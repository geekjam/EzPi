package test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geekjam/ezpi/internal/cli"
	"github.com/geekjam/ezpi/internal/headless"
	"github.com/geekjam/ezpi/internal/provider"
	"github.com/geekjam/ezpi/internal/provider/fake"
)

func TestHeadlessJSONAndPrint(t *testing.T) {
	shell := resolveTestShell(t)
	dir := t.TempDir()
	steps := []fake.Step{
		{ToolCalls: []provider.ToolCall{{
			ID: "call_1", Name: "bash",
			Arguments: map[string]any{"command": "echo e2e > artifact.txt && cat artifact.txt"},
		}}},
		{Text: "created artifact.txt"},
	}

	p := fake.New(steps...)
	ag := newTestAgent(t, p, dir, shell)
	var stdout, stderr bytes.Buffer
	if err := headless.JSON(context.Background(), ag, "create artifact", &stdout); err != nil {
		t.Fatalf("JSON: %v", err)
	}
	lines := nonEmptyLines(stdout.String())
	if len(lines) < 4 {
		t.Fatalf("event lines = %d:\n%s", len(lines), stdout.String())
	}
	var first, last map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &first); err != nil {
		t.Fatalf("first line: %v", err)
	}
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &last); err != nil {
		t.Fatalf("last line: %v", err)
	}
	if first["type"] != "session" || last["type"] != "result" {
		t.Fatalf("first/last = %v/%v", first["type"], last["type"])
	}
	if last["status"] != "ok" || last["summary"] != "created artifact.txt" {
		t.Errorf("result = %#v", last)
	}
	toolResult := ""
	for _, line := range lines {
		var event map[string]any
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("event line: %v", err)
		}
		if event["type"] == "tool_end" {
			toolResult, _ = event["result"].(string)
		}
	}
	if !strings.Contains(toolResult, "e2e") {
		t.Errorf("tool result = %q", toolResult)
	}
	data, err := os.ReadFile(filepath.Join(dir, "artifact.txt"))
	if err != nil {
		t.Fatalf("artifact: %v", err)
	}
	if strings.TrimSpace(string(data)) != "e2e" {
		t.Errorf("artifact = %q", data)
	}

	p2 := fake.New(steps...)
	ag2 := newTestAgent(t, p2, dir, shell)
	stdout.Reset()
	stderr.Reset()
	if err := headless.Print(context.Background(), ag2, "create artifact", &stdout, &stderr); err != nil {
		t.Fatalf("Print: %v", err)
	}
	if stdout.String() != "created artifact.txt\n" {
		t.Errorf("stdout = %q", stdout.String())
	}
	if !strings.Contains(stderr.String(), "$ echo e2e > artifact.txt") {
		t.Errorf("stderr = %q", stderr.String())
	}
	if strings.Contains(stderr.String(), "created artifact.txt") {
		t.Errorf("final summary leaked into stderr: %q", stderr.String())
	}
}

func TestExitCodes(t *testing.T) {
	cases := []struct {
		err  error
		want int
	}{
		{nil, 0},
		{errors.New("runtime failure"), 1},
		{cli.ErrUsage, 2},
		{cli.ErrConfig, 2},
		{cli.ErrNotImplemented, 2},
		{context.Canceled, 130},
	}
	for _, test := range cases {
		if got := cli.ExitCode(test.err); got != test.want {
			t.Errorf("ExitCode(%v) = %d, want %d", test.err, got, test.want)
		}
	}
}

func nonEmptyLines(text string) []string {
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, line)
		}
	}
	return lines
}
