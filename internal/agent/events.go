// Package agent runs the model/tool loop. It emits interface-neutral events
// consumed by both the TUI and the headless output modes (Standards.md §10).
package agent

import (
	"time"

	"github.com/geekjam/ezpi/internal/pi"
	"github.com/geekjam/ezpi/internal/tool"
)

// EventType identifies one agent event.
type EventType string

// Event types shared by the TUI and --json output.
const (
	EventSession   EventType = "session"
	EventModelCall EventType = "model_call"
	EventText      EventType = "text"
	EventReasoning EventType = "reasoning"
	EventToolStart EventType = "tool_start"
	// EventToolOutput carries one coalesced chunk of a running tool's output
	// (bash today): Tool.Name names the tool, Delta is the increment. It is a
	// display preview only: it never reaches the model context, the session
	// file, or the tool result; EventToolEnd still carries the authoritative
	// (truncated) result (Standards.md §6 "流式").
	EventToolOutput        EventType = "tool_output"
	EventToolEnd           EventType = "tool_end"
	EventUsage             EventType = "usage"
	EventRetry             EventType = "retry"
	EventMemoryCurateStart EventType = "memory_curate_start"
	EventMemoryCurated     EventType = "memory_curated"
	EventMemoryCurateFail  EventType = "memory_curate_failed"
	EventResult            EventType = "result"
	// EventMessage reports a message injected from the queue (a follow-up).
	EventMessage EventType = "message"
)

// SessionInfo describes the session a run writes to. Task 003 wires the actual
// JSONL writer; until then Path is the location the session will use.
type SessionInfo struct {
	Schema  int
	ID      string
	Path    string
	Version int
	Resumed bool
}

// ToolEvent describes a tool call. Start events fill Name and Args; end events
// fill Result, ExitCode, IsError, and Duration. Display carries the block text a
// tool rendered for the interface (extension tools only); it never reaches the
// model or the --json stream.
type ToolEvent struct {
	Name     string
	Args     map[string]any
	Result   string
	ExitCode int
	IsError  bool
	Detached bool
	LogPath  string
	Duration time.Duration
	Display  *tool.Display
}

// RetryEvent reports one retry attempt.
type RetryEvent struct {
	Reason  string
	Status  int
	WaitS   float64
	Attempt int
}

// CompactionEvent reports memory curation progress. Start events fill Reason
// and EstimatedTokens; success fills TokensBefore/TokensAfter/Summary/Page/
// Archive/Usage; failure fills Reason, Error, the Usage the failed call spent,
// and Paused when the failure paused automatic curation (task 025).
type CompactionEvent struct {
	Reason          string
	EstimatedTokens int
	TokensBefore    int
	TokensAfter     int
	// Summary is the pointer text left in context.json.
	Summary string
	// Page is the memory page that received the offloaded messages.
	Page    string
	Archive string
	// Usage is the tokens a curation call spent, also when the call failed
	// (a failure after the call still costs money).
	Usage *pi.Usage
	Error string
	// Paused reports that automatic curation stopped after repeated failures.
	Paused bool
}

// ResultEvent is the final event of a run.
type ResultEvent struct {
	Status  string
	Summary string
	Session string
	Model   string
	Usage   pi.Usage
}

// Event is one agent event. Only the fields relevant to Type are set.
type Event struct {
	Type    EventType
	Session *SessionInfo
	Turn    int
	Delta   string
	// At is when the run emitted the event; Agent.emit fills it from the
	// agent's clock. The TUI restarts the working line's timer when the
	// activity phrase changes and uses this timestamp as the phase start, so
	// the displayed elapsed time matches the tool durations the agent
	// recorded. It never reaches the --json stream: eventPayload builds each
	// schema-1 object by hand (see internal/headless/json.go).
	At time.Time
	// Activity is a short phrase describing what the run is doing
	// ("Thinking", "Running go test ./..."). The TUI shows it on the working
	// line; an empty value means "keep the current phrase". Headless output
	// ignores it. See activity.go.
	Activity   string
	Tool       *ToolEvent
	Retry      *RetryEvent
	Usage      *pi.Usage
	Compaction *CompactionEvent
	Result     *ResultEvent
	// Message carries a message injected from the queue; Queued marks it as
	// such. The initial prompt is not reported this way.
	Message *pi.Message
	Queued  bool
}
