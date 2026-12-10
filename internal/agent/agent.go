package agent

import (
	"context"
	"errors"
	"time"

	"github.com/cnjam/ezpi/internal/pi"
	"github.com/cnjam/ezpi/internal/provider"
	"github.com/cnjam/ezpi/internal/tool"
)

// Options configure one Agent.
type Options struct {
	Provider   provider.Provider
	Tools      *tool.Registry
	Model      provider.Model
	ModelLabel string
	Thinking   provider.ThinkingLevel
	System     string
	Session    SessionInfo
	Cwd        string

	MaxTurns   int
	MaxCostUSD *float64
	// Cost is the per-million-token price used for max_cost_usd.
	Cost *pi.Cost

	Retry   RetryPolicy
	Queue   *Queue
	OnEvent func(Event)
	// Now is injectable for deterministic tests; defaults to time.Now.
	Now func() time.Time
}

// Agent owns the conversation state of one run.
type Agent struct {
	options    Options
	history    []pi.Message
	totalUsage pi.Usage
	turn       int
	queue      *Queue
	now        func() time.Time
}

// New validates options and returns an Agent.
func New(options Options) (*Agent, error) {
	if options.Provider == nil {
		return nil, errors.New("agent: provider is required")
	}
	if options.Tools == nil {
		options.Tools = tool.NewRegistry()
	}
	queue := options.Queue
	if queue == nil {
		queue = NewQueue()
	}
	now := options.Now
	if now == nil {
		now = time.Now
	}
	return &Agent{options: options, queue: queue, now: now}, nil
}

// History returns the messages that will be sent on the next request.
func (a *Agent) History() []pi.Message {
	return append([]pi.Message(nil), a.history...)
}

// Usage returns the accumulated usage of the run so far.
func (a *Agent) Usage() pi.Usage { return a.totalUsage }

// Turn returns the number of model calls made so far.
func (a *Agent) Turn() int { return a.turn }

// Queue returns the steering/follow-up queue.
func (a *Agent) Queue() *Queue { return a.queue }

// SetOnEvent replaces the event handler. Call it before Run.
func (a *Agent) SetOnEvent(handler func(Event)) { a.options.OnEvent = handler }

// Run executes the loop until the model stops calling tools, a limit is
// reached, or the context is canceled. The final result event is emitted
// before Run returns, also on failure.
func (a *Agent) Run(ctx context.Context, prompt string) (*ResultEvent, error) {
	if prompt != "" {
		a.history = append(a.history, pi.NewUserMessage(prompt))
	}
	a.emit(Event{Type: EventSession, Session: &a.options.Session})

	summary := ""
	for {
		if a.turn > 0 {
			a.drainQueue()
		}
		if err := a.checkLimits(); err != nil {
			status := "limit"
			switch {
			case errors.Is(err, ErrMaxTurns):
				status = "max_turns"
			case errors.Is(err, ErrMaxCost):
				status = "max_cost"
			}
			return a.finish(status, summary, err)
		}
		a.turn++
		a.emit(Event{Type: EventModelCall, Turn: a.turn})
		assistant, err := a.runTurn(ctx)
		if err != nil {
			status := "error"
			if ctx.Err() != nil {
				status = "aborted"
			}
			return a.finish(status, summary, err)
		}
		a.history = append(a.history, assistant)
		if assistant.Usage != nil {
			a.totalUsage = addUsage(a.totalUsage, *assistant.Usage)
		}
		a.emit(Event{Type: EventUsage, Turn: a.turn, Usage: assistant.Usage})
		if text := assistant.TextContent(); text != "" {
			summary = text
		}
		if err := a.checkCostLimit(); err != nil {
			return a.finish("max_cost", summary, err)
		}

		calls := assistant.ToolCalls()
		if len(calls) == 0 && a.queue.Len() == 0 {
			return a.finish("ok", summary, nil)
		}
		for _, call := range calls {
			result := a.runTool(ctx, call)
			a.history = append(a.history, result)
			if ctx.Err() != nil {
				return a.finish("aborted", summary, ctx.Err())
			}
		}
	}
}

// finish emits the result event and returns it together with the run error.
func (a *Agent) finish(status, summary string, err error) (*ResultEvent, error) {
	result := &ResultEvent{
		Status:  status,
		Summary: summary,
		Session: a.options.Session.Path,
		Model:   a.modelLabel(),
		Usage:   a.totalUsage,
	}
	a.emit(Event{Type: EventResult, Result: result})
	if err != nil {
		return result, err
	}
	return result, nil
}

func (a *Agent) drainQueue() {
	for {
		message, ok := a.queue.Pop()
		if !ok {
			return
		}
		a.history = append(a.history, message)
	}
}

func (a *Agent) emit(event Event) {
	if a.options.OnEvent != nil {
		a.options.OnEvent(event)
	}
}

func (a *Agent) modelLabel() string {
	if a.options.ModelLabel != "" {
		return a.options.ModelLabel
	}
	return a.options.Model.ID
}
