// Package agent runs the model/tool loop. It emits interface-neutral events
// consumed by both the TUI and the headless output modes (Standards.md §10).
package agent

import (
	"time"

	"github.com/cnjam/ezpi/internal/pi"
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
	EventToolEnd   EventType = "tool_end"
	EventUsage     EventType = "usage"
	EventRetry     EventType = "retry"
	EventResult    EventType = "result"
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
// fill Result, ExitCode, IsError, and Duration.
type ToolEvent struct {
	Name     string
	Args     map[string]any
	Result   string
	ExitCode int
	IsError  bool
	Detached bool
	LogPath  string
	Duration time.Duration
}

// RetryEvent reports one retry attempt.
type RetryEvent struct {
	Reason  string
	Status  int
	WaitS   float64
	Attempt int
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
	Tool    *ToolEvent
	Retry   *RetryEvent
	Usage   *pi.Usage
	Result  *ResultEvent
}
