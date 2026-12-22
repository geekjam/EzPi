package agent

import (
	"context"
	"errors"
	"time"

	ctxstore "github.com/geekjam/ezpi/internal/context"
	"github.com/geekjam/ezpi/internal/log"
	"github.com/geekjam/ezpi/internal/meter"
	"github.com/geekjam/ezpi/internal/pi"
	"github.com/geekjam/ezpi/internal/provider"
	"github.com/geekjam/ezpi/internal/tool"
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

	// SessionFile persists completed entries as pi v3 JSONL. A nil session
	// keeps the run in memory.
	SessionFile *pi.Session
	// SessionSections is written into the first system message of a session.
	SessionSections map[string]string
	// InitialHistory seeds the request history, used when resuming a session.
	InitialHistory []pi.Message
	// Journal records one line per model call. A nil journal disables logging.
	Journal *log.Journal
	// Cleanup releases resources owned by the caller (for example MCP
	// connections) when Close runs. Functions run in reverse order; the
	// first error is returned.
	Cleanup []func() error

	// ContextPath enables file-backed context (README.md §6.4). When empty the
	// agent keeps history in memory as before. The framework is the only
	// writer; the model no longer edits this file.
	ContextPath       string
	ContextBackupPath string
	// ContextInput is the model's input modalities from models.json. It is
	// kept for diagnostics; context.json no longer prunes images by it (task
	// 041): a model without image input gets request-time placeholders.
	ContextInput  []string
	ContextWindow int
	// Images is the images.* settings (auto-resize, block images).
	Images       ImageSettings
	MeterPricing meter.Pricing
	Compaction   ctxstore.CompactionConfig
	ArchiveDir   string
	MemoryDir    string

	MaxTurns   int
	MaxCostUSD *float64
	// Cost is the per-million-token price used for max_cost_usd.
	Cost *pi.Cost

	Retry   RetryPolicy
	Queue   *Queue
	OnEvent func(Event)
	// ExtensionHooks observes and adjusts the run (README.md §7.2). A hook
	// error is reported through Warn and never stops the turn.
	ExtensionHooks ExtensionHooks
	// Warn receives non-fatal problems (failed extension hooks, rejected
	// context edits reported outside events). A nil Warn drops them.
	Warn func(message string)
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
	session    *pi.Session
	journal    *log.Journal

	ctx             *ctxstore.Store
	ctxMeter        *meter.Meter
	compactor       *ctxstore.Compactor
	requestOverhead int
	compacted       bool
	overflowRetried bool
	// curateFailures counts consecutive automatic curation failures;
	// curatePausedUntil is the context size (tokens) that lifts the pause, or
	// 0 while curation is running (task 025).
	curateFailures    int
	curatePausedUntil int
}

// maxConsecutiveCurationFailures is how many automatic curations may fail in a
// row before automatic curation pauses. A single failure is retried at the
// next boundary; two in a row means the model or the provider is the problem
// and retrying every turn only burns money (task 025).
const maxConsecutiveCurationFailures = 2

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
	return &Agent{
		options: options,
		history: append([]pi.Message(nil), options.InitialHistory...),
		queue:   queue,
		now:     now,
		session: options.SessionFile,
		journal: options.Journal,
	}, nil
}

// History returns the messages that will be sent on the next request. Aborted
// and failed turns are not part of it.
func (a *Agent) History() []pi.Message {
	return a.requestMessages()
}

// DisplayHistory returns everything that happened in the session so far,
// including aborted turns, meter lines, and context notes. The TUI uses it when
// a session is loaded; History() stays the next-request projection
// (README.md §6.4).
func (a *Agent) DisplayHistory() []pi.Message {
	if a.session != nil {
		if messages, err := pi.BuildContext(a.session); err == nil {
			return messages
		}
	}
	return a.requestMessages()
}

// Usage returns the accumulated usage of the run so far.
func (a *Agent) Usage() pi.Usage { return a.totalUsage }

// Turn returns the number of model calls made so far.
func (a *Agent) Turn() int { return a.turn }

// Queue returns the steering/follow-up queue.
func (a *Agent) Queue() *Queue { return a.queue }

// ModelLabel returns the "provider/model" label of the active model.
func (a *Agent) ModelLabel() string { return a.modelLabel() }

// ModelID returns the model id of the active model.
func (a *Agent) ModelID() string { return a.options.Model.ID }

// ThinkingLevel returns the active thinking level.
func (a *Agent) ThinkingLevel() provider.ThinkingLevel { return a.options.Thinking }

// Session returns the session descriptor of this run.
func (a *Agent) Session() SessionInfo { return a.options.Session }

// ContextWindow returns the model's context window in tokens (0 when unknown).
func (a *Agent) ContextWindow() int { return a.options.ContextWindow }

// Cwd returns the working directory this run uses.
func (a *Agent) Cwd() string { return a.options.Cwd }

// ContextPath returns the framework-owned context.json path ("" when
// disabled).
func (a *Agent) ContextPath() string { return a.options.ContextPath }

// MemoryDir returns the curated memory page directory ("" when disabled).
func (a *Agent) MemoryDir() string { return a.options.MemoryDir }

// Cost returns the accumulated cost and whether the pricing is known.
func (a *Agent) Cost() (float64, bool) {
	if a.ctxMeter == nil {
		return 0, false
	}
	return a.ctxMeter.Cost()
}

// Close releases the session file handle and runs the Cleanup functions. It
// is safe to call multiple times.
func (a *Agent) Close() error {
	var first error
	if a.session != nil {
		if err := a.session.Close(); err != nil {
			first = err
		}
	}
	for i := len(a.options.Cleanup) - 1; i >= 0; i-- {
		if err := a.options.Cleanup[i](); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// SetOnEvent replaces the event handler. Call it before Run.
func (a *Agent) SetOnEvent(handler func(Event)) { a.options.OnEvent = handler }

// Run executes the loop until the model stops calling tools, a limit is
// reached, or the context is canceled. The final result event is emitted
// before Run returns, also on failure.
func (a *Agent) Run(ctx context.Context, prompt string) (*ResultEvent, error) {
	return a.RunWithImages(ctx, prompt, nil)
}

// RunWithImages is Run with images attached to the leading user message
// (task 041). The images become image blocks of the first user message next
// to the prompt text; an empty prompt with images still sends the images.
func (a *Agent) RunWithImages(ctx context.Context, prompt string, images []Image) (*ResultEvent, error) {
	a.emit(Event{Type: EventSession, Session: &a.options.Session})
	if err := a.startSession(); err != nil {
		return a.finish("error", "", err)
	}
	if err := a.initContext(); err != nil {
		return a.finish("error", "", err)
	}
	a.runHook(ctx, "session_start", func() error {
		if a.options.ExtensionHooks == nil {
			return nil
		}
		return a.options.ExtensionHooks.SessionStart(ctx)
	})
	if prompt != "" || len(images) > 0 {
		message := userMessage(prompt, images)
		if len(message.Content) > 0 {
			message.Timestamp = a.now().UnixMilli()
			if err := a.addMessage(message); err != nil {
				return a.finish("error", "", err)
			}
			if err := a.appendMessage(message); err != nil {
				return a.finish("error", "", err)
			}
		}
	}
	summary := ""
	for {
		if a.turn > 0 {
			if err := a.drainQueue(); err != nil {
				return a.finish("error", summary, err)
			}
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
		// Curate older turns into a memory page when the threshold is
		// crossed before every request.
		if err := a.refreshContext(ctx); err != nil {
			return a.finish("error", summary, err)
		}
		a.turn++
		a.emit(Event{Type: EventModelCall, Turn: a.turn, Activity: ActivityThinking})
		assistant, retries, duration, err := a.runTurn(ctx)
		a.recordJournal(&assistant, retries, duration, err)
		if err != nil {
			if a.tryOverflowRecovery(ctx, err) {
				continue
			}
			status := "error"
			if ctx.Err() != nil {
				status = "aborted"
				// A canceled turn keeps its partial answer in the session so
				// the interruption is visible, but it is never replayed into
				// the next request (Standards.md §5.2, §7.1).
				if err := a.persistPartial(&assistant); err != nil {
					return a.finish(status, summary, err)
				}
			}
			return a.finish(status, summary, err)
		}
		a.overflowRetried = false
		if err := a.addMessage(assistant); err != nil {
			return a.finish("error", summary, err)
		}
		if err := a.appendMessage(assistant); err != nil {
			return a.finish("error", summary, err)
		}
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
			a.endTurn(ctx)
			return a.finish("ok", summary, nil)
		}
		// A truncated response (StopReason length) may carry tool calls whose
		// arguments were cut off mid-JSON. Never execute them; answer every
		// call with an error result so the model can re-issue it.
		truncated := assistant.StopReason == pi.StopReasonLength
		for _, call := range calls {
			var result pi.Message
			if truncated {
				result = a.skipTool(call)
			} else {
				result = a.runTool(ctx, call)
			}
			if err := a.checkContextAfterTool(result); err != nil {
				return a.finish("error", summary, err)
			}
			if ctx.Err() != nil {
				return a.finish("aborted", summary, ctx.Err())
			}
		}
		a.endTurn(ctx)
	}
}

// endTurn runs the turn_end hook after a completed turn.
func (a *Agent) endTurn(ctx context.Context) {
	a.runHook(ctx, "turn_end", func() error {
		if a.options.ExtensionHooks == nil {
			return nil
		}
		return a.options.ExtensionHooks.TurnEnd(ctx, a.turn)
	})
}

// runHook runs one extension hook and reports its failure as a warning. Hooks
// never abort a turn and never run on a canceled context.
func (a *Agent) runHook(ctx context.Context, name string, fn func() error) {
	if ctx.Err() != nil {
		return
	}
	if err := fn(); err != nil && a.options.Warn != nil {
		a.options.Warn("extension " + name + ": " + err.Error())
	}
}

// persistPartial records an interrupted assistant message in the session only.
// It never reaches the request context, so the next turn starts from the last
// completed message.
func (a *Agent) persistPartial(assistant *pi.Message) error {
	if assistant == nil || len(assistant.Content) == 0 {
		return nil
	}
	partial := *assistant
	partial.StopReason = pi.StopReasonAborted
	if partial.Timestamp == 0 {
		partial.Timestamp = a.now().UnixMilli()
	}
	return a.appendMessage(partial)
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

func (a *Agent) drainQueue() error {
	for {
		message, ok := a.queue.Pop()
		if !ok {
			return nil
		}
		if message.Timestamp == 0 {
			message.Timestamp = a.now().UnixMilli()
		}
		if err := a.addMessage(message); err != nil {
			return err
		}
		if err := a.appendMessage(message); err != nil {
			return err
		}
		a.emit(Event{Type: EventMessage, Message: &message, Queued: true})
	}
}

// startSession writes the leading system message (prompt sections and tool
// declarations) when the session does not have one yet.
func (a *Agent) startSession() error {
	if a.session == nil {
		return nil
	}
	for _, entry := range a.session.Entries() {
		if entry.Type == pi.EntryTypeMessage && entry.Message != nil && entry.Message.Role == pi.RoleSystem {
			return nil
		}
	}
	specs := a.options.Tools.Specs()
	tools := make([]pi.ToolRef, 0, len(specs))
	for _, spec := range specs {
		tools = append(tools, pi.ToolRef{
			Name: spec.Name, Description: spec.Description, Parameters: spec.Parameters,
		})
	}
	message := pi.NewSystemMessage(a.options.SessionSections, tools)
	message.Timestamp = a.now().UnixMilli()
	return a.appendMessage(message)
}

func (a *Agent) appendMessage(message pi.Message) error {
	if a.session == nil {
		return nil
	}
	if message.Timestamp == 0 {
		message.Timestamp = a.now().UnixMilli()
	}
	_, err := a.session.AppendMessage(message)
	return err
}

func (a *Agent) recordJournal(assistant *pi.Message, retries int, duration time.Duration, runErr error) {
	// Accumulate session usage here, before the journal early return: cost and
	// output totals feed the TUI status line and max_cost_usd even when no
	// journal is configured.
	if a.ctxMeter != nil && assistant != nil && assistant.Usage != nil {
		a.ctxMeter.Record(*assistant.Usage)
	}
	if a.journal == nil {
		return
	}
	entry := log.JournalEntry{
		Turn:       a.turn,
		Kind:       "model_call",
		DurationMS: duration.Milliseconds(),
		Retries:    retries,
	}
	if a.options.Provider != nil {
		entry.Provider = a.options.Provider.ID()
	}
	entry.Model = a.options.Model.ID
	if assistant != nil && assistant.Role != "" {
		if assistant.Provider != "" {
			entry.Provider = assistant.Provider
		}
		if assistant.Model != "" {
			entry.Model = assistant.Model
		}
		entry.Usage = assistant.Usage
		entry.StopReason = string(assistant.StopReason)
		if assistant.Usage != nil {
			entry.CostUSD = usageCost(*assistant.Usage, a.options.Cost)
		}
	}
	if runErr != nil {
		entry.Error = runErr.Error()
	}
	// A journal failure must never abort a run.
	_ = a.journal.Append(entry)
}

// CompactNow forces one compaction pass (the /compact command). A manual
// request lifts a curation pause: the user is explicitly asking for another
// attempt (task 025).
func (a *Agent) CompactNow(ctx context.Context) error {
	a.curateFailures = 0
	a.curatePausedUntil = 0
	return a.compact(ctx, "manual")
}

// SetSessionName appends a session_info entry.
func (a *Agent) SetSessionName(name string) error {
	if a.session == nil {
		return nil
	}
	return a.session.SetName(name)
}

// SetModel appends a model_change entry.
func (a *Agent) SetModel(providerID, modelID string) error {
	if a.session == nil {
		return nil
	}
	return a.session.SetModel(providerID, modelID)
}

// SetThinkingLevel appends a thinking_level_change entry.
func (a *Agent) SetThinkingLevel(level provider.ThinkingLevel) error {
	if a.session == nil {
		return nil
	}
	return a.session.SetThinkingLevel(string(level))
}

// emit stamps the event with the agent's clock and hands it to the handler.
// The timestamp is filled here, at the single point every event passes
// through, so consumers can measure phases on the same clock the agent uses
// for tool durations (Event.At).
func (a *Agent) emit(event Event) {
	if event.At.IsZero() {
		event.At = a.now()
	}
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
