// Package provider defines the contract between the agent and the model
// protocol adapters: a provider-neutral request, a stream of events, a
// thinking level, and classified errors. Adapters only convert protocols; they
// never retry, compute cost, or persist sessions.
package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/geekjam/ezpi/internal/pi"
)

// ThinkingLevel is the amount of reasoning a model is asked to do.
type ThinkingLevel string

// Thinking levels accepted by settings.json and --thinking.
const (
	ThinkingOff     ThinkingLevel = "off"
	ThinkingMinimal ThinkingLevel = "minimal"
	ThinkingLow     ThinkingLevel = "low"
	ThinkingMedium  ThinkingLevel = "medium"
	ThinkingHigh    ThinkingLevel = "high"
	ThinkingXHigh   ThinkingLevel = "xhigh"
	ThinkingMax     ThinkingLevel = "max"
)

// thinkingLevels lists the valid levels in ascending order.
var thinkingLevels = []ThinkingLevel{
	ThinkingOff, ThinkingMinimal, ThinkingLow, ThinkingMedium,
	ThinkingHigh, ThinkingXHigh, ThinkingMax,
}

// ParseThinkingLevel validates a thinking level name. An empty name means the
// default level, high (README.md §4.3).
func ParseThinkingLevel(name string) (ThinkingLevel, error) {
	if name == "" {
		return ThinkingHigh, nil
	}
	for _, level := range thinkingLevels {
		if string(level) == name {
			return level, nil
		}
	}
	return "", fmt.Errorf("invalid thinking level %q (want one of off, minimal, low, medium, high, xhigh, max)", name)
}

// ThinkingLevels returns the valid levels in ascending order.
func ThinkingLevels() []ThinkingLevel {
	return append([]ThinkingLevel(nil), thinkingLevels...)
}

// Compat holds the models.json compatibility overrides the adapters implement.
// A nil pointer means the field was not configured; adapters then use the
// protocol default (Standards.md §5.3).
type Compat struct {
	SupportsStore                               *bool
	SupportsDeveloperRole                       *bool
	SupportsReasoningEffort                     *bool
	SupportsUsageInStreaming                    *bool
	SupportsFinishReason                        *bool
	MaxTokensField                              string
	RequiresToolResultName                      *bool
	RequiresAssistantAfterToolResult            *bool
	RequiresNonNullAssistantContent             *bool
	RequiresThinkingAsText                      *bool
	RequiresReasoningContentOnAssistantMessages *bool
	ThinkingFormat                              string
	SupportsTemperature                         *bool
	AllowEmptySignature                         *bool
	SupportsCacheControlOnTools                 *bool
	SupportsMaxOutputTokens                     *bool
	SupportsStrictTools                         *bool
}

// Model is the provider-neutral model definition resolved from models.json.
type Model struct {
	ID            string
	Name          string
	API           string
	BaseURL       string
	Reasoning     bool
	Input         []string
	ContextWindow int
	MaxTokens     int
	Cost          *pi.Cost
	Compat        Compat
}

// SupportsImages reports whether the model accepts image input.
func (m Model) SupportsImages() bool {
	for _, input := range m.Input {
		if input == "image" {
			return true
		}
	}
	return false
}

// ToolSpec describes one tool offered to the model.
type ToolSpec struct {
	Name        string
	Description string
	Parameters  map[string]any
}

// Request is one provider-neutral model call.
type Request struct {
	Model     Model
	System    string
	Messages  []pi.Message
	Tools     []ToolSpec
	Thinking  ThinkingLevel
	MaxTokens int
}

// EventType is the kind of event emitted by an adapter stream.
type EventType string

// Adapter event types.
const (
	EventText     EventType = "text"
	EventThinking EventType = "thinking"
	EventToolCall EventType = "toolCall"
	EventUsage    EventType = "usage"
	EventDone     EventType = "done"
	EventError    EventType = "error"
)

// ToolCall is a complete tool invocation. Adapters accumulate streaming
// argument fragments and emit one event when the call is complete.
type ToolCall struct {
	ID        string
	Name      string
	Arguments map[string]any
}

// Event is one item emitted by an adapter stream.
type Event struct {
	Type EventType

	// Text carries text or thinking deltas, or a thinking signature delta.
	Text      string
	Signature string
	// ItemID identifies a reasoning item that must be replayed verbatim
	// (openai-responses).
	ItemID string

	ToolCall   *ToolCall
	Usage      *pi.Usage
	StopReason pi.StopReason
	Err        error
}

// Stream is an in-flight model response. Events is closed when the response
// ends, either with EventDone or EventError.
type Stream interface {
	Events() <-chan Event
	Close() error
}

// Provider is one configured models.json provider.
type Provider interface {
	ID() string
	API() string
	Stream(ctx context.Context, req Request) (Stream, error)
}

// Options build one provider instance from a models.json entry.
type Options struct {
	ID          string
	API         string
	BaseURL     string
	APIKey      string
	Headers     map[string]string
	AuthHeader  bool
	HTTPTimeout time.Duration
	// IdleTimeout bounds the gap between SSE events (settings.httpIdleTimeoutMs).
	IdleTimeout time.Duration
	// HTTPClient overrides the default client (tests).
	HTTPClient *http.Client
}

// ErrorKind classifies a provider failure for retry and reporting decisions
// (Standards.md §5.2).
type ErrorKind string

// Error classifications.
const (
	ErrorAuth            ErrorKind = "auth"
	ErrorQuota           ErrorKind = "quota"
	ErrorInvalidRequest  ErrorKind = "invalid_request"
	ErrorRateLimit       ErrorKind = "rate_limit"
	ErrorTransient       ErrorKind = "transient"
	ErrorNetwork         ErrorKind = "network"
	ErrorContextOverflow ErrorKind = "context_overflow"
)

// Error is a classified provider failure. It wraps the underlying error when
// there is one.
type Error struct {
	Kind       ErrorKind
	Status     int
	Message    string
	RetryAfter time.Duration
	Err        error
}

// Error implements error.
func (e *Error) Error() string {
	switch {
	case e.Message != "" && e.Status != 0:
		return fmt.Sprintf("%s error (HTTP %d): %s", e.Kind, e.Status, e.Message)
	case e.Message != "":
		return fmt.Sprintf("%s error: %s", e.Kind, e.Message)
	case e.Status != 0:
		return fmt.Sprintf("%s error (HTTP %d)", e.Kind, e.Status)
	default:
		return string(e.Kind) + " error"
	}
}

// Unwrap exposes the wrapped error.
func (e *Error) Unwrap() error { return e.Err }

// Retryable reports whether the agent may retry the request.
func (e *Error) Retryable() bool {
	switch e.Kind {
	case ErrorRateLimit, ErrorTransient, ErrorNetwork:
		return true
	default:
		return false
	}
}

// IsKind tests an error's classification.
func IsKind(err error, kind ErrorKind) bool {
	var providerErr *Error
	return errors.As(err, &providerErr) && providerErr.Kind == kind
}
