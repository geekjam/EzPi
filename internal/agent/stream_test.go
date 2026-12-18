package agent

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/geekjam/ezpi/internal/provider"
	"github.com/geekjam/ezpi/internal/provider/fake"
	"github.com/geekjam/ezpi/internal/tool"
)

// collector records every delta a toolStream emits, in order.
type collector struct {
	mu     sync.Mutex
	deltas []string
}

func (c *collector) emit(delta string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.deltas = append(c.deltas, delta)
}

func (c *collector) joined() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return strings.Join(c.deltas, "")
}

func (c *collector) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.deltas)
}

func TestToolStreamCoalescesLargeWrites(t *testing.T) {
	var c collector
	stream := newToolStream("bash", c.emit)
	chunk := []byte(strings.Repeat("a", 1024))
	for i := 0; i < 10; i++ {
		stream.Push(chunk)
	}
	stream.Close()
	// 10 KiB splits into two full 4 KiB chunks plus the 2 KiB remainder.
	if got, want := c.count(), 3; got != want {
		t.Errorf("deltas = %d; want %d (10 KiB in 4 KiB chunks)", got, want)
	}
	for i, delta := range c.deltas {
		if len(delta) > toolStreamChunkSize {
			t.Errorf("delta %d = %d bytes; must not exceed %d", i, len(delta), toolStreamChunkSize)
		}
	}
	if got := len(c.deltas[0]) + len(c.deltas[1]); got != 2*toolStreamChunkSize {
		t.Errorf("first two deltas = %d bytes; want %d", got, 2*toolStreamChunkSize)
	}
	if got := c.joined(); got != strings.Repeat("a", 10*1024) {
		t.Errorf("joined output = %d bytes; want %d", len(got), 10*1024)
	}
}

func TestToolStreamFlushesOnInterval(t *testing.T) {
	var c collector
	stream := newToolStream("bash", c.emit)
	stream.Push([]byte("small"))
	deadline := time.Now().Add(2 * toolStreamInterval)
	for c.count() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	stream.Close()
	if got := c.joined(); got != "small" {
		t.Fatalf("joined = %q; want %q", got, "small")
	}
}

func TestToolStreamKeepsUTF8Intact(t *testing.T) {
	text := "中文🚀done"
	var c collector
	stream := newToolStream("bash", c.emit)
	// Feed the input one byte at a time: every delta must still be valid UTF-8.
	for i := 0; i < len(text); i++ {
		stream.Push([]byte{text[i]})
	}
	stream.Close()
	for i, delta := range c.deltas {
		if !utf8.ValidString(delta) {
			t.Fatalf("delta %d = %q is not valid UTF-8", i, delta)
		}
	}
	if got := c.joined(); got != text {
		t.Fatalf("joined = %q; want %q", got, text)
	}
}

func TestToolStreamKeepsTailWhenFlooded(t *testing.T) {
	// A consumer that stalls lets the pending buffer fill: it must stay
	// bounded, keeping the tail, and the total streamed must stay near the
	// cap once the consumer resumes.
	release := make(chan struct{})
	var c collector
	var first sync.Once
	stream := newToolStream("bash", func(delta string) {
		first.Do(func() { <-release })
		c.emit(delta)
	})
	block := []byte(strings.Repeat("x", 4096))
	for i := 0; i < 64; i++ { // 256 KiB into a 64 KiB buffer
		stream.Push(block)
	}
	if pending := stream.buffered(); pending > toolStreamCap {
		t.Fatalf("pending = %d bytes; must not exceed %d", pending, toolStreamCap)
	}
	close(release)
	stream.Close()
	if total := len(c.joined()); total > toolStreamCap+toolStreamChunkSize {
		t.Fatalf("streamed %d bytes; want at most %d", total, toolStreamCap+toolStreamChunkSize)
	}
	if total := len(c.joined()); total < toolStreamCap/2 {
		t.Fatalf("streamed only %d bytes; the tail was dropped", total)
	}
}

func TestToolStreamDropsAfterClose(t *testing.T) {
	var c collector
	stream := newToolStream("bash", c.emit)
	stream.Push([]byte("kept"))
	stream.Close()
	count := c.count()
	stream.Push([]byte("late"))
	stream.Close() // idempotent
	if got := c.count(); got != count {
		t.Fatalf("deltas after Close = %d; want %d", got, count)
	}
	if strings.Contains(c.joined(), "late") {
		t.Fatal("a chunk pushed after Close reached the emitter")
	}
}

func TestToolStreamPushDoesNotBlock(t *testing.T) {
	// A consumer that never returns must not stop the writer.
	release := make(chan struct{})
	stream := newToolStream("bash", func(string) { <-release })
	done := make(chan struct{})
	go func() {
		defer close(done)
		block := []byte(strings.Repeat("y", 1024))
		for i := 0; i < 256; i++ { // 256 KiB
			stream.Push(block)
		}
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("Push blocked behind a stalled consumer")
	}
	close(release)
	stream.Close()
}

// streamingTool reports output through the context sink the agent installs.
type streamingTool struct {
	chunks []string
	block  bool // wait for ctx cancellation before returning
}

func (s *streamingTool) Name() string        { return "stream" }
func (s *streamingTool) Description() string { return "streams output" }
func (s *streamingTool) InputSchema() map[string]any {
	return map[string]any{"type": "object"}
}

func (s *streamingTool) Call(ctx context.Context, _ map[string]any) (tool.Result, error) {
	sink := tool.OutputSinkFrom(ctx)
	if sink == nil {
		return tool.Result{Text: "no sink"}, nil
	}
	var out strings.Builder
	for _, chunk := range s.chunks {
		sink([]byte(chunk))
		out.WriteString(chunk)
		if s.block {
			select {
			case <-ctx.Done():
				return tool.Result{Text: out.String(), IsError: true, ExitCode: -1}, nil
			case <-time.After(2 * time.Millisecond):
			}
		}
	}
	return tool.Result{Text: out.String()}, nil
}

func TestRunToolEmitsToolOutputBetweenStartAndEnd(t *testing.T) {
	stream := &streamingTool{chunks: []string{"hello ", "world\n"}}
	echo := &echoTool{}
	var events []Event
	options := Options{
		Provider: fake.New(
			fake.Step{ToolCalls: []provider.ToolCall{
				{ID: "call_1", Name: "stream", Arguments: map[string]any{}},
				{ID: "call_2", Name: "echo", Arguments: map[string]any{"value": "x"}},
			}},
			fake.Step{Text: "done"},
		),
		Tools:    tool.NewRegistry(stream, echo),
		Model:    provider.Model{ID: "fake-model", API: "fake", MaxTokens: 4096},
		Thinking: provider.ThinkingOff,
		Retry:    RetryPolicy{BaseDelay: time.Millisecond, MaxDelay: 5 * time.Millisecond},
		OnEvent:  func(event Event) { events = append(events, event) },
	}
	a, err := New(options)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := a.Run(context.Background(), "go"); err != nil {
		t.Fatalf("Run: %v", err)
	}

	// The tool_output events must all sit between the stream tool's own
	// tool_start and tool_end — never after tool_end, never in the echo call.
	var sequence []EventType
	var deltas strings.Builder
	var result string
	var inStream bool
	for _, event := range events {
		switch event.Type {
		case EventToolStart:
			sequence = append(sequence, event.Type)
			if event.Tool != nil && event.Tool.Name == "stream" {
				inStream = true
			}
		case EventToolOutput:
			if !inStream {
				t.Fatalf("tool_output outside the stream tool call: %+v", event)
			}
			if event.Tool == nil || event.Tool.Name != "stream" {
				t.Fatalf("tool_output name = %+v", event.Tool)
			}
			deltas.WriteString(event.Delta)
			sequence = append(sequence, event.Type)
		case EventToolEnd:
			sequence = append(sequence, event.Type)
			if event.Tool != nil && event.Tool.Name == "stream" {
				if !inStream {
					t.Fatal("tool_output leaked into the next tool call")
				}
				inStream = false
				result = event.Tool.Result
			}
		}
	}
	var want strings.Builder
	want.WriteString(string(EventToolStart))
	if deltas.String() != "hello world\n" {
		t.Errorf("deltas = %q; want %q", deltas.String(), "hello world\n")
	}
	if result != "hello world\n" {
		t.Errorf("tool_end result = %q", result)
	}
	// The first events after the model step are: start, output..., end.
	var toolEvents []string
	for _, typ := range sequence {
		toolEvents = append(toolEvents, string(typ))
	}
	joined := strings.Join(toolEvents, ",")
	if !strings.HasPrefix(joined, "tool_start,tool_output") {
		t.Errorf("sequence = %s", joined)
	}
	if !strings.Contains(joined, "tool_output,tool_end") {
		t.Errorf("sequence = %s", joined)
	}
	if strings.Contains(joined, "tool_end,tool_output") {
		t.Errorf("tool_output after tool_end: %s", joined)
	}
}

func TestRunToolOutputStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	stream := &streamingTool{chunks: []string{strings.Repeat("a", 2048), "b", "c"}, block: true}
	var mu sync.Mutex
	var events []Event
	options := Options{
		Provider: fake.New(fake.Step{ToolCalls: []provider.ToolCall{
			{ID: "call_1", Name: "stream", Arguments: map[string]any{}},
		}}),
		Tools:    tool.NewRegistry(stream),
		Model:    provider.Model{ID: "fake-model", API: "fake", MaxTokens: 4096},
		Thinking: provider.ThinkingOff,
		Retry:    RetryPolicy{BaseDelay: time.Millisecond, MaxDelay: 5 * time.Millisecond},
		OnEvent: func(event Event) {
			mu.Lock()
			events = append(events, event)
			mu.Unlock()
		},
	}
	a, err := New(options)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()
	if _, err := a.Run(ctx, "go"); err == nil {
		t.Fatal("Run succeeded on a canceled context")
	}
	mu.Lock()
	defer mu.Unlock()
	seenEnd := false
	for _, event := range events {
		if event.Type == EventToolEnd {
			seenEnd = true
			continue
		}
		if event.Type == EventToolOutput && seenEnd {
			t.Fatalf("tool_output after tool_end: %+v", event)
		}
	}
}
