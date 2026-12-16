package openai

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/geekjam/ezpi/internal/pi"
	"github.com/geekjam/ezpi/internal/provider"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "providers", "openai", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return data
}

func newServer(t *testing.T, body []byte, handler func(r *http.Request, payload []byte)) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if handler != nil {
			handler(r, raw)
		}
		w.Header().Set("content-type", "text/event-stream")
		_, _ = w.Write(body)
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func collect(t *testing.T, stream provider.Stream) []provider.Event {
	t.Helper()
	defer stream.Close()
	var events []provider.Event
	for event := range stream.Events() {
		events = append(events, event)
	}
	return events
}

func testResponsesRequest() provider.Request {
	return provider.Request{
		Model: provider.Model{
			ID: "gpt-5", API: "openai-responses", Reasoning: true, MaxTokens: 4096,
		},
		System:   "you are ezpi",
		Messages: []pi.Message{pi.NewUserMessage("hi")},
		Thinking: provider.ThinkingHigh,
		Tools: []provider.ToolSpec{{
			Name: "bash", Description: "run a command",
			Parameters: map[string]any{"type": "object"},
		}},
	}
}

func testCompletionsRequest() provider.Request {
	compat := provider.Compat{
		SupportsReasoningEffort: boolPtr(true),
		MaxTokensField:          "max_tokens",
	}
	return provider.Request{
		Model: provider.Model{
			ID: "deepseek-chat", API: "openai-completions", Reasoning: true,
			MaxTokens: 4096, Compat: compat,
		},
		System:   "you are ezpi",
		Messages: []pi.Message{pi.NewUserMessage("hi")},
		Thinking: provider.ThinkingHigh,
		Tools: []provider.ToolSpec{{
			Name: "bash", Description: "run a command",
			Parameters: map[string]any{"type": "object"},
		}},
	}
}

func boolPtr(v bool) *bool { return &v }
