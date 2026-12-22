// Package anthropic implements the anthropic-messages streaming adapter.
package anthropic

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/geekjam/ezpi/internal/pi"
	"github.com/geekjam/ezpi/internal/provider"
	"github.com/geekjam/ezpi/internal/provider/openai"
)

const (
	defaultBaseURL = "https://api.anthropic.com"
	apiVersion     = "2023-06-01"
)

// Client is a configured anthropic-messages provider.
type Client struct {
	id          string
	baseURL     string
	apiKey      string
	headers     map[string]string
	authHeader  bool
	httpClient  *http.Client
	idleTimeout time.Duration
}

// New builds the adapter from models.json provider options.
func New(opts provider.Options) (provider.Provider, error) {
	if opts.ID == "" {
		return nil, errors.New("anthropic: provider id is required")
	}
	if opts.APIKey == "" {
		return nil, fmt.Errorf("%w: provider %q has no API key", pi.ErrNoCredentials, opts.ID)
	}
	baseURL := opts.BaseURL
	if baseURL == "" {
		baseURL = defaultBaseURL
	}
	httpClient := opts.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{}
	}
	idle := opts.IdleTimeout
	if idle <= 0 {
		idle = 5 * time.Minute
	}
	return &Client{
		id:          opts.ID,
		baseURL:     strings.TrimRight(baseURL, "/"),
		apiKey:      opts.APIKey,
		headers:     opts.Headers,
		authHeader:  opts.AuthHeader,
		httpClient:  httpClient,
		idleTimeout: idle,
	}, nil
}

// ID returns the models.json provider key.
func (c *Client) ID() string { return c.id }

// API returns the protocol name.
func (c *Client) API() string { return "anthropic-messages" }

// Stream sends one request and returns the event stream.
func (c *Client) Stream(ctx context.Context, req provider.Request) (provider.Stream, error) {
	body, err := buildRequest(req)
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("anthropic: encode request: %w", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/v1/messages", bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("anthropic: build request: %w", err)
	}
	httpReq.Header.Set("content-type", "application/json")
	httpReq.Header.Set("accept", "text/event-stream")
	httpReq.Header.Set("anthropic-version", apiVersion)
	if c.authHeader {
		httpReq.Header.Set("authorization", "Bearer "+c.apiKey)
	} else {
		httpReq.Header.Set("x-api-key", c.apiKey)
	}
	for name, value := range c.headers {
		httpReq.Header.Set(name, value)
	}

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, provider.ClassifyTransport(err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		defer resp.Body.Close()
		payload, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		retryAfter := provider.RetryAfterFrom(resp.Header.Get("retry-after"), time.Now())
		return nil, provider.ClassifyHTTP(resp.StatusCode, string(payload), retryAfter)
	}
	return newStream(ctx, resp.Body, c.idleTimeout), nil
}

// --- request encoding --------------------------------------------------------

type requestBody struct {
	Model     string     `json:"model"`
	MaxTokens int        `json:"max_tokens"`
	System    string     `json:"system,omitempty"`
	Messages  []wireMsg  `json:"messages"`
	Tools     []wireTool `json:"tools,omitempty"`
	Thinking  *wireThink `json:"thinking,omitempty"`
	Stream    bool       `json:"stream"`
}

type wireMsg struct {
	Role    string      `json:"role"`
	Content []wireBlock `json:"content"`
}

type wireBlock struct {
	Type      string         `json:"type"`
	Text      string         `json:"text,omitempty"`
	Thinking  string         `json:"thinking,omitempty"`
	Signature string         `json:"signature,omitempty"`
	ID        string         `json:"id,omitempty"`
	Name      string         `json:"name,omitempty"`
	Input     map[string]any `json:"input,omitempty"`
	ToolUseID string         `json:"tool_use_id,omitempty"`
	// Content is a string for a text-only tool result and an array of blocks
	// (text plus images) when the tool returned images. It is `any` so the
	// field is dropped for every other block type but still sent, empty or
	// not, for a tool result: a tool_result without its content field loses
	// the block's payload entirely.
	Content any         `json:"content,omitempty"`
	IsError *bool       `json:"is_error,omitempty"`
	Source  *wireSource `json:"source,omitempty"`
}

type wireSource struct {
	Type      string `json:"type"`
	MediaType string `json:"media_type"`
	Data      string `json:"data"`
}

type wireTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	InputSchema map[string]any `json:"input_schema"`
}

type wireThink struct {
	Type         string `json:"type"`
	BudgetTokens int    `json:"budget_tokens,omitempty"`
}

const (
	minThinkingBudget = 1024
	// defaultMaxTokens is the last-resort output budget when neither the
	// request nor the model entry names one. It matches the 385k default in
	// internal/config so a thinking model cannot eat the whole budget while
	// reasoning.
	defaultMaxTokens = 65536
	thinkingHeadroom = 1024
)

// thinkingBudgets maps ezpi thinking levels to Anthropic thinking budgets.
var thinkingBudgets = map[provider.ThinkingLevel]int{
	provider.ThinkingMinimal: 1024,
	provider.ThinkingLow:     2048,
	provider.ThinkingMedium:  8192,
	provider.ThinkingHigh:    16384,
	provider.ThinkingXHigh:   32768,
	provider.ThinkingMax:     65536,
}

func buildRequest(req provider.Request) (*requestBody, error) {
	if req.Model.ID == "" {
		return nil, errors.New("anthropic: request has no model id")
	}
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = req.Model.MaxTokens
	}
	if maxTokens <= 0 {
		maxTokens = defaultMaxTokens
	}
	// Never ask for more output than the model accepts (task 036): pi clamps
	// the request to the model cap instead of raising it for thinking.
	if req.Model.MaxTokens > 0 && maxTokens > req.Model.MaxTokens {
		maxTokens = req.Model.MaxTokens
	}

	body := &requestBody{
		Model:     req.Model.ID,
		MaxTokens: maxTokens,
		System:    req.System,
		Stream:    true,
	}
	if req.Model.Reasoning {
		if req.Thinking == provider.ThinkingOff {
			// Disabled thinking is an explicit payload for reasoning models, not
			// an omitted field: the API default would still think (task 036).
			body.Thinking = &wireThink{Type: "disabled"}
		} else {
			budget := thinkingBudgets[req.Thinking]
			if budget < minThinkingBudget {
				budget = minThinkingBudget
			}
			// The thinking budget shares max_tokens with the answer: keep at least
			// thinkingHeadroom (1024) tokens for the reply and skip thinking
			// entirely when no legal budget is left (task 036, matching pi's
			// clampThinkingBudgetToAnswerRoom).
			budget = min(budget, max(0, body.MaxTokens-thinkingHeadroom))
			if budget >= minThinkingBudget {
				body.Thinking = &wireThink{Type: "enabled", BudgetTokens: budget}
			}
		}
	}
	for _, spec := range req.Tools {
		schema := spec.Parameters
		if schema == nil {
			schema = map[string]any{"type": "object"}
		}
		body.Tools = append(body.Tools, wireTool{
			Name:        spec.Name,
			Description: spec.Description,
			InputSchema: schema,
		})
	}

	messages, err := convertMessages(req.Messages, req.Model.Compat)
	if err != nil {
		return nil, err
	}
	body.Messages = messages
	return body, nil
}

func convertMessages(messages []pi.Message, compat provider.Compat) ([]wireMsg, error) {
	out := make([]wireMsg, 0, len(messages))
	for _, msg := range messages {
		switch msg.Role {
		case pi.RoleUser:
			blocks := make([]wireBlock, 0, len(msg.Content))
			hasText := false
			for _, block := range msg.Content {
				switch block.Type {
				case pi.BlockText:
					if block.Text != "" {
						hasText = true
						blocks = append(blocks, wireBlock{Type: "text", Text: block.Text})
					}
				case pi.BlockImage:
					blocks = append(blocks, imageWireBlock(block))
				}
			}
			switch {
			case len(blocks) == 0:
				blocks = append(blocks, wireBlock{Type: "text", Text: "(empty message)"})
			case !hasText:
				// Images alone: pi prefixes the same note so the message is not
				// an image-only block list.
				blocks = append([]wireBlock{{Type: "text", Text: provider.SeeAttachedImageText}}, blocks...)
			}
			out = append(out, wireMsg{Role: "user", Content: blocks})
		case pi.RoleAssistant:
			blocks := assistantBlocks(msg, compat)
			if len(blocks) == 0 {
				continue
			}
			out = append(out, wireMsg{Role: "assistant", Content: blocks})
		case pi.RoleToolResult:
			isError := msg.IsError
			block := wireBlock{
				Type:      "tool_result",
				ToolUseID: msg.ToolCallID,
				Content:   toolResultContent(msg),
				IsError:   &isError,
			}
			// Consecutive tool results share one user message.
			if n := len(out); n > 0 && out[n-1].Role == "user" && isToolResults(out[n-1].Content) {
				out[n-1].Content = append(out[n-1].Content, block)
			} else {
				out = append(out, wireMsg{Role: "user", Content: []wireBlock{block}})
			}
		default:
			return nil, fmt.Errorf("anthropic: unsupported message role %q", msg.Role)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("anthropic: request has no messages")
	}
	return out, nil
}

// imageWireBlock encodes one image content block as an Anthropic image block.
func imageWireBlock(block pi.ContentBlock) wireBlock {
	return wireBlock{Type: "image", Source: &wireSource{
		Type: "base64", MediaType: block.MimeType, Data: block.Data,
	}}
}

// toolResultContent is the content field of a tool_result block: a plain
// string for a text-only result, or an array of a text block plus image blocks
// when the tool returned images (task 041). The text is the result text, or
// the "(see attached image)" note when the result is images only.
func toolResultContent(msg pi.Message) any {
	images := provider.ImageBlocks(msg)
	text := provider.ToolResultTextForImages(msg.TextContent(), len(images) > 0)
	if len(images) == 0 {
		return text
	}
	blocks := make([]wireBlock, 0, len(images)+1)
	blocks = append(blocks, wireBlock{Type: "text", Text: text})
	for _, image := range images {
		blocks = append(blocks, imageWireBlock(image))
	}
	return blocks
}

func isToolResults(blocks []wireBlock) bool {
	for _, block := range blocks {
		if block.Type != "tool_result" {
			return false
		}
	}
	return len(blocks) > 0
}

func assistantBlocks(msg pi.Message, compat provider.Compat) []wireBlock {
	allowEmptySignature := compat.AllowEmptySignature != nil && *compat.AllowEmptySignature
	blocks := make([]wireBlock, 0, len(msg.Content))
	for _, block := range msg.Content {
		switch block.Type {
		case pi.BlockText:
			if block.Text != "" {
				blocks = append(blocks, wireBlock{Type: "text", Text: block.Text})
			}
		case pi.BlockThinking:
			// Thinking blocks without a signature are rejected on replay, so
			// drop them unless the compat flag says otherwise.
			if block.ThinkingSignature == "" && !allowEmptySignature {
				continue
			}
			blocks = append(blocks, wireBlock{
				Type:      "thinking",
				Thinking:  block.Thinking,
				Signature: block.ThinkingSignature,
			})
		case pi.BlockToolCall:
			input := block.Arguments
			if input == nil {
				input = map[string]any{}
			}
			blocks = append(blocks, wireBlock{
				Type: "tool_use", ID: block.ID, Name: block.Name, Input: input,
			})
		}
	}
	return blocks
}

// --- stream parsing ----------------------------------------------------------

type stream struct {
	ctx       context.Context
	events    chan provider.Event
	reader    *openai.SSEReader
	body      io.ReadCloser
	closeOnce sync.Once
}

func newStream(ctx context.Context, body io.ReadCloser, idle time.Duration) *stream {
	s := &stream{
		ctx:    ctx,
		events: make(chan provider.Event, 32),
		body:   body,
	}
	s.reader = openai.NewSSEReader(ctx, body, idle)
	go s.run()
	return s
}

func (s *stream) Events() <-chan provider.Event { return s.events }

func (s *stream) Close() error {
	s.closeOnce.Do(func() {
		_ = s.reader.Close()
		_ = s.body.Close()
	})
	return nil
}

func (s *stream) emit(event provider.Event) bool {
	select {
	case s.events <- event:
		return true
	case <-s.ctx.Done():
		return false
	}
}

type wireEvent struct {
	Type    string `json:"type"`
	Index   int    `json:"index"`
	Message *struct {
		Usage wireUsage `json:"usage"`
	} `json:"message"`
	ContentBlock *struct {
		Type string `json:"type"`
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"content_block"`
	Delta *struct {
		Type        string `json:"type"`
		Text        string `json:"text"`
		Thinking    string `json:"thinking"`
		Signature   string `json:"signature"`
		PartialJSON string `json:"partial_json"`
		StopReason  string `json:"stop_reason"`
	} `json:"delta"`
	Usage *wireUsage `json:"usage"`
	Error *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

type pendingCall struct {
	id   string
	name string
	args strings.Builder
}

func (s *stream) run() {
	defer close(s.events)
	defer s.Close()

	var usage pi.Usage
	var stopReason pi.StopReason
	sawStop := false
	pending := map[int]*pendingCall{}

	for {
		event, err := s.reader.Next()
		if err != nil {
			if errors.Is(err, io.EOF) && sawStop {
				s.finish(&usage, stopReason)
				return
			}
			if s.ctx.Err() != nil {
				return
			}
			s.emit(provider.Event{Type: provider.EventError, Err: provider.ClassifyTransport(err)})
			return
		}
		if event.Data == "" {
			continue
		}
		var parsed wireEvent
		if err := json.Unmarshal([]byte(event.Data), &parsed); err != nil {
			continue
		}
		switch parsed.Type {
		case "message_start":
			if parsed.Message != nil {
				usage = parsed.Message.Usage.toPi()
			}
		case "content_block_start":
			if parsed.ContentBlock != nil && parsed.ContentBlock.Type == "tool_use" {
				// The id and name arrive here; arguments stream as deltas.
				pending[parsed.Index] = &pendingCall{
					id:   parsed.ContentBlock.ID,
					name: parsed.ContentBlock.Name,
				}
			}
		case "content_block_delta":
			if parsed.Delta == nil {
				continue
			}
			switch parsed.Delta.Type {
			case "text_delta":
				if parsed.Delta.Text != "" {
					if !s.emit(provider.Event{Type: provider.EventText, Text: parsed.Delta.Text}) {
						return
					}
				}
			case "thinking_delta":
				if parsed.Delta.Thinking != "" {
					if !s.emit(provider.Event{Type: provider.EventThinking, Text: parsed.Delta.Thinking}) {
						return
					}
				}
			case "signature_delta":
				if parsed.Delta.Signature != "" {
					if !s.emit(provider.Event{Type: provider.EventThinking, Signature: parsed.Delta.Signature}) {
						return
					}
				}
			case "input_json_delta":
				if call, ok := pending[parsed.Index]; ok {
					call.args.WriteString(parsed.Delta.PartialJSON)
				}
			}
		case "content_block_stop":
			if call, ok := pending[parsed.Index]; ok {
				delete(pending, parsed.Index)
				arguments := map[string]any{}
				if text := strings.TrimSpace(call.args.String()); text != "" {
					if err := json.Unmarshal([]byte(text), &arguments); err != nil {
						// The arguments were cut off (usually by max_tokens).
						// Salvage the raw text so the agent can answer the call
						// with an error instead of failing the whole turn,
						// matching the openai providers.
						arguments = map[string]any{"_raw": text}
					}
				}
				if !s.emit(provider.Event{Type: provider.EventToolCall, ToolCall: &provider.ToolCall{
					ID: call.id, Name: call.name, Arguments: arguments,
				}}) {
					return
				}
			}
		case "message_delta":
			if parsed.Delta != nil && parsed.Delta.StopReason != "" {
				stopReason = mapStopReason(parsed.Delta.StopReason)
				sawStop = true
			}
			if parsed.Usage != nil {
				mergeUsage(&usage, *parsed.Usage)
			}
		case "message_stop":
			s.finish(&usage, stopReason)
			return
		case "error":
			kind, message := provider.ErrorTransient, "stream error"
			if parsed.Error != nil {
				kind = classifyErrorType(parsed.Error.Type, parsed.Error.Message)
				message = parsed.Error.Message
			}
			s.emit(provider.Event{Type: provider.EventError, Err: &provider.Error{Kind: kind, Message: message}})
			return
		}
	}
}

func (s *stream) finish(usage *pi.Usage, stopReason pi.StopReason) {
	s.emit(provider.Event{Type: provider.EventUsage, Usage: usage, StopReason: stopReason})
	s.emit(provider.Event{Type: provider.EventDone, StopReason: stopReason})
}

func mapStopReason(reason string) pi.StopReason {
	switch reason {
	case "max_tokens":
		return pi.StopReasonLength
	case "tool_use":
		return pi.StopReasonToolUse
	case "pause_turn":
		return pi.StopReasonDeferred
	case "refusal":
		return pi.StopReasonStop
	default:
		return pi.StopReasonStop
	}
}

func classifyErrorType(eventType, message string) provider.ErrorKind {
	switch eventType {
	case "overloaded_error":
		return provider.ErrorTransient
	case "rate_limit_error":
		return provider.ErrorRateLimit
	case "authentication_error", "permission_error":
		return provider.ErrorAuth
	case "invalid_request_error":
		if provider.ContextOverflowText(message) {
			return provider.ErrorContextOverflow
		}
		return provider.ErrorInvalidRequest
	default:
		if provider.ContextOverflowText(message) {
			return provider.ErrorContextOverflow
		}
		return provider.ErrorTransient
	}
}
