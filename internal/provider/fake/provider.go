// Package fake provides a scripted provider for tests. It never touches the
// network and records every request it receives.
package fake

import (
	"context"
	"sync"

	"github.com/geekjam/ezpi/internal/pi"
	"github.com/geekjam/ezpi/internal/provider"
)

// Step describes one model call. Events are emitted in this order: thinking,
// tool calls, text, usage, done; StreamErr replaces the done event.
type Step struct {
	Text              string
	Thinking          string
	ThinkingSignature string
	ThinkingItemID    string
	ToolCalls         []provider.ToolCall
	Usage             *pi.Usage
	StopReason        pi.StopReason

	// StreamErr is emitted after the scripted content, simulating a stream
	// that broke midway. The next call uses the next step.
	StreamErr error
	// Err fails the call before any event is emitted.
	Err error
	// Block keeps the stream open until the context is canceled, emitting
	// nothing.
	Block bool
	// BlockAfter emits the scripted content and then waits for the context to
	// be canceled instead of sending usage and done: an interrupted stream
	// that already produced a partial answer.
	BlockAfter bool
}

// Provider is a scripted provider.
type Provider struct {
	mu       sync.Mutex
	steps    []Step
	requests []provider.Request
	calls    int
}

// New returns a provider that plays back steps in order.
func New(steps ...Step) *Provider {
	return &Provider{steps: steps}
}

// ID returns the fake provider id.
func (p *Provider) ID() string { return "fake" }

// API returns the fake api name.
func (p *Provider) API() string { return "fake" }

// Stream plays the next scripted step.
func (p *Provider) Stream(ctx context.Context, req provider.Request) (provider.Stream, error) {
	p.mu.Lock()
	index := p.calls
	p.calls++
	p.requests = append(p.requests, req)
	p.mu.Unlock()

	if index >= len(p.steps) {
		return nil, &provider.Error{
			Kind:    provider.ErrorInvalidRequest,
			Message: "fake: no scripted step left",
		}
	}
	step := p.steps[index]
	if step.Err != nil {
		return nil, step.Err
	}
	return newStream(ctx, step), nil
}

// Requests returns the requests received so far, in call order.
func (p *Provider) Requests() []provider.Request {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]provider.Request(nil), p.requests...)
}

// Calls returns how many times Stream was called.
func (p *Provider) Calls() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

type stream struct {
	events chan provider.Event
	cancel context.CancelFunc
}

func newStream(ctx context.Context, step Step) *stream {
	ctx, cancel := context.WithCancel(ctx)
	s := &stream{events: make(chan provider.Event, 16), cancel: cancel}
	go func() {
		defer close(s.events)
		if step.Block {
			<-ctx.Done()
			return
		}
		emit := func(event provider.Event) bool {
			select {
			case s.events <- event:
				return true
			case <-ctx.Done():
				return false
			}
		}
		if step.Thinking != "" || step.ThinkingSignature != "" || step.ThinkingItemID != "" {
			if !emit(provider.Event{
				Type: provider.EventThinking, Text: step.Thinking,
				Signature: step.ThinkingSignature, ItemID: step.ThinkingItemID,
			}) {
				return
			}
		}
		for _, call := range step.ToolCalls {
			call := call
			if !emit(provider.Event{Type: provider.EventToolCall, ToolCall: &call}) {
				return
			}
		}
		if step.Text != "" {
			if !emit(provider.Event{Type: provider.EventText, Text: step.Text}) {
				return
			}
		}
		if step.StreamErr != nil {
			emit(provider.Event{Type: provider.EventError, Err: step.StreamErr})
			return
		}
		if step.BlockAfter {
			<-ctx.Done()
			return
		}
		usage := step.Usage
		if usage == nil {
			usage = &pi.Usage{}
		}
		stop := step.StopReason
		if stop == "" {
			if len(step.ToolCalls) > 0 {
				stop = pi.StopReasonToolUse
			} else {
				stop = pi.StopReasonStop
			}
		}
		emit(provider.Event{Type: provider.EventUsage, Usage: usage, StopReason: stop})
		emit(provider.Event{Type: provider.EventDone, StopReason: stop})
	}()
	return s
}

func (s *stream) Events() <-chan provider.Event { return s.events }

func (s *stream) Close() error {
	s.cancel()
	return nil
}
