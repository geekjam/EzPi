package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/geekjam/ezpi/internal/pi"
)

// Builder creates a provider for one models.json entry.
type Builder func(Options) (Provider, error)

// Registry maps models.json api names to adapter builders. The agent and CLI
// register the three supported adapters at startup; the provider package
// itself does not import them, which keeps the dependency direction clean.
type Registry struct {
	builders map[string]Builder
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry {
	return &Registry{builders: map[string]Builder{}}
}

// Register adds one adapter. Registering the same api twice is an error.
func (r *Registry) Register(api string, builder Builder) error {
	if api == "" {
		return errors.New("provider: api must not be empty")
	}
	if builder == nil {
		return fmt.Errorf("provider: builder for api %q is nil", api)
	}
	if r.builders == nil {
		r.builders = map[string]Builder{}
	}
	if _, exists := r.builders[api]; exists {
		return fmt.Errorf("provider: api %q is already registered", api)
	}
	r.builders[api] = builder
	return nil
}

// APIs returns the registered api names sorted alphabetically.
func (r *Registry) APIs() []string {
	apis := make([]string, 0, len(r.builders))
	for api := range r.builders {
		apis = append(apis, api)
	}
	sort.Strings(apis)
	return apis
}

// Has reports whether api has a registered adapter.
func (r *Registry) Has(api string) bool {
	_, ok := r.builders[api]
	return ok
}

// Build creates the provider described by opts. An unknown api fails with
// pi.ErrUnsupportedAPI naming the provider and the supported apis.
func (r *Registry) Build(opts Options) (Provider, error) {
	builder, ok := r.builders[opts.API]
	if !ok {
		return nil, fmt.Errorf("%w: provider %q uses api %q (supported: %s)",
			pi.ErrUnsupportedAPI, opts.ID, opts.API, strings.Join(r.APIs(), ", "))
	}
	return builder(opts)
}

// RetryAfterFrom parses a Retry-After header value, which is either a number
// of seconds or an HTTP date. It returns zero when the value is absent or
// already in the past.
func RetryAfterFrom(value string, now time.Time) time.Duration {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	if seconds, err := strconv.Atoi(value); err == nil {
		if seconds <= 0 {
			return 0
		}
		return time.Duration(seconds) * time.Second
	}
	if when, err := http.ParseTime(value); err == nil {
		if delay := when.Sub(now); delay > 0 {
			return delay
		}
	}
	return 0
}

// ClassifyHTTP maps a non-2xx HTTP response to a classified provider error.
func ClassifyHTTP(status int, body string, retryAfter time.Duration) *Error {
	message := summarizeBody(body)
	return &Error{
		Kind:       classifyStatus(status, message),
		Status:     status,
		Message:    message,
		RetryAfter: retryAfter,
	}
}

// ClassifyTransport maps a network or read failure to a provider error.
func ClassifyTransport(err error) *Error {
	if err == nil {
		return nil
	}
	var classified *Error
	if errors.As(err, &classified) {
		return classified
	}
	kind := ErrorNetwork
	if errors.Is(err, context.DeadlineExceeded) {
		kind = ErrorTransient
	}
	return &Error{Kind: kind, Message: err.Error(), Err: err}
}

// EmptyToolResultText is what adapters send when a tool result carries no text.
//
// Every protocol drops empty strings: Anthropic's `content` and the Responses
// API's `output` are optional on the wire, so an empty result would ship a tool
// result block without any payload — and the Responses API rejects
// `function_call_output` without `output` with a 400, which ends the run because
// invalid_request is not retryable. pi sends the same placeholder, so the model
// sees identical context from both clients.
const EmptyToolResultText = "(no tool output)"

// ToolResultText returns the text an adapter should send for a tool result,
// substituting EmptyToolResultText when the result carries nothing but
// whitespace. Results that only have images reach this as empty text; the
// adapters keep the image blocks and this placeholder keeps the block legal.
func ToolResultText(text string) string {
	if strings.TrimSpace(text) == "" {
		return EmptyToolResultText
	}
	return text
}

// SeeAttachedImageText is the text the adapters send next to images when the
// message has none of its own: a tool result that carries only images, or a
// user message made of images alone. pi sends the same wording, so the model
// sees identical context from both clients.
const SeeAttachedImageText = "(see attached image)"

// ToolResultTextForImages returns the text of a tool result that carries
// images: its own text when non-empty, SeeAttachedImageText otherwise. A tool
// result without images uses ToolResultText (EmptyToolResultText when empty).
func ToolResultTextForImages(text string, hasImages bool) string {
	if hasImages {
		if strings.TrimSpace(text) == "" {
			return SeeAttachedImageText
		}
		return text
	}
	return ToolResultText(text)
}

// ImageBlocks returns the image blocks of a message, in order. A block with an
// empty payload is skipped (the request boundary already replaced or kept it,
// an empty image would only make the provider reject the request).
func ImageBlocks(message pi.Message) []pi.ContentBlock {
	var images []pi.ContentBlock
	for _, block := range message.Content {
		if block.Type == pi.BlockImage && block.Data != "" {
			images = append(images, block)
		}
	}
	return images
}

// ContextOverflowText reports whether an error body describes a context
// window overflow rather than a generic bad request.
func ContextOverflowText(text string) bool {
	lower := strings.ToLower(text)
	for _, needle := range []string{
		"context length",
		"context_length_exceeded",
		"prompt is too long",
		"maximum context",
		"too many tokens",
		"context window",
		"request too large",
		"exceeds the maximum",
	} {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}

func classifyStatus(status int, body string) ErrorKind {
	lower := strings.ToLower(body)
	switch {
	case status == 401 || status == 403:
		return ErrorAuth
	case status == 402:
		return ErrorQuota
	case status == 429:
		return ErrorRateLimit
	case ContextOverflowText(lower):
		return ErrorContextOverflow
	case status == 408 || status >= 500:
		return ErrorTransient
	case strings.Contains(lower, "insufficient_quota"), strings.Contains(lower, "quota exceeded"):
		return ErrorQuota
	case status >= 400:
		return ErrorInvalidRequest
	default:
		return ErrorTransient
	}
}

func summarizeBody(body string) string {
	body = strings.TrimSpace(body)
	if body == "" {
		return ""
	}
	var payload struct {
		Error struct {
			Message string `json:"message"`
			Type    string `json:"type"`
		} `json:"error"`
		Message string `json:"message"`
		Type    string `json:"type"`
	}
	if json.Unmarshal([]byte(body), &payload) == nil {
		if payload.Error.Message != "" {
			return truncate(payload.Error.Message, 500)
		}
		if payload.Message != "" {
			return truncate(payload.Message, 500)
		}
	}
	return truncate(body, 500)
}

func truncate(text string, max int) string {
	if len(text) <= max {
		return text
	}
	return text[:max] + "…"
}
