package agent

import "testing"

func TestActivityForTool(t *testing.T) {
	tests := []struct {
		name string
		tool ToolEvent
		want string
	}{
		{"bash command", ToolEvent{Name: "bash", Args: map[string]any{"command": "go test ./..."}}, "Running go test ./..."},
		{"multi-line command", ToolEvent{Name: "bash", Args: map[string]any{"command": "set -e\n\tgo vet ./...\n"}}, "Running set -e go vet ./..."},
		{"missing command", ToolEvent{Name: "bash"}, ActivityWorking},
		{"non-string command", ToolEvent{Name: "bash", Args: map[string]any{"command": 42}}, ActivityWorking},
		{"other tool", ToolEvent{Name: "mcp__fs__read"}, "mcp__fs__read"},
		{"empty name", ToolEvent{}, ActivityWorking},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ActivityForTool(tt.tool); got != tt.want {
				t.Fatalf("ActivityForTool(%q) = %q; want %q", tt.tool.Name, got, tt.want)
			}
		})
	}
}

func TestActivityForRetry(t *testing.T) {
	got := activityForRetry(RetryEvent{WaitS: 3.2, Attempt: 2})
	if want := "Retrying in 3s (attempt 2)"; got != want {
		t.Fatalf("activityForRetry = %q; want %q", got, want)
	}
}
