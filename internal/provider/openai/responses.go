package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/geekjam/ezpi/internal/pi"
	"github.com/geekjam/ezpi/internal/provider"
)

const (
	defaultBaseURL = "https://api.openai.com"
	defaultIdle    = 5 * time.Minute
	// defaultMaxTokens matches the 385k default in internal/config.
	defaultMaxTokens = 65536
)

// clientConfig holds the shared provider settings for both OpenAI adapters.
type clientConfig struct {
	id          string
	baseURL     string
	apiKey      string
	headers     map[string]string
	httpClient  *http.Client
	idleTimeout time.Duration
}

func newClientConfig(opts provider.Options) (clientConfig, error) {
	if opts.ID == "" {
		return clientConfig{}, errors.New("openai: provider id is required")
	}
	if opts.APIKey == "" {
		return clientConfig{}, fmt.Errorf("%w: provider %q has no API key", pi.ErrNoCredentials, opts.ID)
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
		idle = defaultIdle
	}
	return clientConfig{
		id:          opts.ID,
		baseURL:     strings.TrimRight(baseURL, "/"),
		apiKey:      opts.APIKey,
		headers:     opts.Headers,
		httpClient:  httpClient,
		idleTimeout: idle,
	}, nil
}

// postStream sends an SSE request and returns the response body. Non-2xx
// responses become classified provider errors.
func (c clientConfig) postStream(ctx context.Context, path string, payload any) (io.ReadCloser, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("openai: encode request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("openai: build request: %w", err)
	}
	req.Header.Set("content-type", "application/json")
	req.Header.Set("accept", "text/event-stream")
	req.Header.Set("authorization", "Bearer "+c.apiKey)
	for name, value := range c.headers {
		req.Header.Set(name, value)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, provider.ClassifyTransport(err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		defer resp.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		retryAfter := provider.RetryAfterFrom(resp.Header.Get("retry-after"), time.Now())
		return nil, provider.ClassifyHTTP(resp.StatusCode, string(body), retryAfter)
	}
	return resp.Body, nil
}

// --- openai-responses --------------------------------------------------------

// ResponsesClient implements the openai-responses API.
type ResponsesClient struct {
	cfg clientConfig
}

// NewResponses builds the openai-responses adapter.
func NewResponses(opts provider.Options) (provider.Provider, error) {
	cfg, err := newClientConfig(opts)
	if err != nil {
		return nil, err
	}
	return &ResponsesClient{cfg: cfg}, nil
}

// ID returns the models.json provider key.
func (c *ResponsesClient) ID() string { return c.cfg.id }

// API returns the protocol name.
func (c *ResponsesClient) API() string { return "openai-responses" }

// Stream sends one responses request.
func (c *ResponsesClient) Stream(ctx context.Context, req provider.Request) (provider.Stream, error) {
	body, err := buildResponsesRequest(req)
	if err != nil {
		return nil, err
	}
	raw, err := c.cfg.postStream(ctx, "/v1/responses", body)
	if err != nil {
		return nil, err
	}
	base := newStreamBase(ctx, raw, c.cfg.idleTimeout)
	go runResponsesStream(base)
	return base, nil
}

type responsesBody struct {
	Model           string           `json:"model"`
	Input           []responsesItem  `json:"input"`
	Instructions    string           `json:"instructions,omitempty"`
	Tools           []responsesTool  `json:"tools,omitempty"`
	Stream          bool             `json:"stream"`
	Store           *bool            `json:"store,omitempty"`
	Reasoning       *responsesReason `json:"reasoning,omitempty"`
	MaxOutputTokens *int             `json:"max_output_tokens,omitempty"`
	Include         []string         `json:"include,omitempty"`
}

type responsesReason struct {
	Effort  string `json:"effort,omitempty"`
	Summary string `json:"summary,omitempty"`
}

type responsesTool struct {
	Type        string         `json:"type"`
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Parameters  map[string]any `json:"parameters,omitempty"`
	Strict      *bool          `json:"strict,omitempty"`
}

type responsesItem struct {
	Type      string          `json:"type,omitempty"`
	Role      string          `json:"role,omitempty"`
	Content   []responsesPart `json:"content,omitempty"`
	CallID    string          `json:"call_id,omitempty"`
	Name      string          `json:"name,omitempty"`
	Arguments string          `json:"arguments,omitempty"`
	// Output is a string for a text-only tool result and an array of parts
	// (input_text plus input_image) when the tool returned images. It is `any`
	// so the field is dropped for every other item type but still sent, empty
	// or not, for a tool result: the Responses API rejects a
	// function_call_output that omits it.
	Output           any                `json:"output,omitempty"`
	ID               string             `json:"id,omitempty"`
	Summary          []reasoningSummary `json:"summary,omitempty"`
	EncryptedContent string             `json:"encrypted_content,omitempty"`
	Status           string             `json:"status,omitempty"`
}

type responsesPart struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	ImageURL string `json:"image_url,omitempty"`
	// Detail is "auto" on every input_image, matching pi; the API then picks
	// the resolution instead of the low default.
	Detail string `json:"detail,omitempty"`
}

type reasoningSummary struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

func buildResponsesRequest(req provider.Request) (*responsesBody, error) {
	if req.Model.ID == "" {
		return nil, errors.New("openai-responses: request has no model id")
	}
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = req.Model.MaxTokens
	}
	if maxTokens <= 0 {
		maxTokens = defaultMaxTokens
	}
	body := &responsesBody{
		Model:        req.Model.ID,
		Instructions: req.System,
		Stream:       true,
	}

	store := true
	if req.Model.Compat.SupportsStore != nil {
		store = *req.Model.Compat.SupportsStore
	}
	body.Store = &store
	if req.Model.Reasoning && !store {
		body.Include = []string{"reasoning.encrypted_content"}
	}

	if req.Model.Reasoning {
		if req.Thinking == provider.ThinkingOff {
			// Explicitly ask for no reasoning: omitting the field lets a
			// reasoning model use its default effort (task 036, matching pi's
			// openai-responses.js).
			body.Reasoning = &responsesReason{Effort: "none"}
		} else {
			supported := req.Model.Compat.SupportsReasoningEffort == nil || *req.Model.Compat.SupportsReasoningEffort
			if supported {
				body.Reasoning = &responsesReason{
					Effort:  responsesEffort(req.Thinking),
					Summary: "auto",
				}
			}
		}
	}

	maxSupported := req.Model.Compat.SupportsMaxOutputTokens == nil || *req.Model.Compat.SupportsMaxOutputTokens
	if maxSupported {
		body.MaxOutputTokens = &maxTokens
	}

	for _, spec := range req.Tools {
		parameters := spec.Parameters
		if parameters == nil {
			parameters = map[string]any{"type": "object"}
		}
		tool := responsesTool{
			Type:        "function",
			Name:        spec.Name,
			Description: spec.Description,
			Parameters:  parameters,
		}
		if req.Model.Compat.SupportsStrictTools != nil && *req.Model.Compat.SupportsStrictTools {
			strict := true
			tool.Strict = &strict
		}
		body.Tools = append(body.Tools, tool)
	}

	body.Input = responsesInput(req.Messages)
	if len(body.Input) == 0 {
		return nil, errors.New("openai-responses: request has no messages")
	}
	return body, nil
}

func responsesEffort(level provider.ThinkingLevel) string {
	switch level {
	case provider.ThinkingMinimal:
		return "minimal"
	case provider.ThinkingLow:
		return "low"
	case provider.ThinkingMedium:
		return "medium"
	default:
		return "high"
	}
}

func responsesInput(messages []pi.Message) []responsesItem {
	var items []responsesItem
	for _, msg := range messages {
		switch msg.Role {
		case pi.RoleUser:
			var parts []responsesPart
			hasText := false
			for _, block := range msg.Content {
				switch block.Type {
				case pi.BlockText:
					if block.Text != "" {
						hasText = true
						parts = append(parts, responsesPart{Type: "input_text", Text: block.Text})
					}
				case pi.BlockImage:
					if block.Data != "" {
						parts = append(parts, imagePart(block))
					}
				}
			}
			switch {
			case len(parts) == 0:
				parts = append(parts, responsesPart{Type: "input_text", Text: "(empty message)"})
			case !hasText:
				// Images alone: pi prefixes the same note so the message is not
				// an image-only part list.
				parts = append([]responsesPart{{Type: "input_text", Text: provider.SeeAttachedImageText}}, parts...)
			}
			items = append(items, responsesItem{Role: "user", Content: parts})
		case pi.RoleAssistant:
			var text []responsesPart
			flushText := func() {
				if len(text) == 0 {
					return
				}
				items = append(items, responsesItem{Role: "assistant", Content: text})
				text = nil
			}
			for _, block := range msg.Content {
				switch block.Type {
				case pi.BlockText:
					if block.Text != "" {
						text = append(text, responsesPart{Type: "output_text", Text: block.Text})
					}
				case pi.BlockThinking:
					if block.EncryptedContent == "" && block.ID == "" {
						continue
					}
					flushText()
					var summary []reasoningSummary
					if block.Thinking != "" {
						summary = append(summary, reasoningSummary{Type: "summary_text", Text: block.Thinking})
					}
					items = append(items, responsesItem{
						Type:             "reasoning",
						ID:               block.ID,
						Summary:          summary,
						EncryptedContent: block.EncryptedContent,
					})
				case pi.BlockToolCall:
					flushText()
					arguments, err := json.Marshal(block.Arguments)
					if err != nil {
						arguments = []byte("{}")
					}
					items = append(items, responsesItem{
						Type: "function_call", CallID: block.ID, Name: block.Name,
						Arguments: string(arguments),
					})
				}
			}
			flushText()
		case pi.RoleToolResult:
			items = append(items, responsesItem{
				Type:   "function_call_output",
				CallID: msg.ToolCallID,
				Output: toolResultOutput(msg),
			})
		}
	}
	return items
}

// imagePart encodes one image content block as a Responses input_image part
// with detail "auto" (matching pi).
func imagePart(block pi.ContentBlock) responsesPart {
	return responsesPart{
		Type:     "input_image",
		ImageURL: "data:" + block.MimeType + ";base64," + block.Data,
		Detail:   "auto",
	}
}

// toolResultOutput is the output field of a function_call_output item: a plain
// string for a text-only result, or an array of an input_text part plus
// input_image parts when the tool returned images (task 041). The text is the
// result text, or the "(see attached image)" note when the result is images
// only.
func toolResultOutput(msg pi.Message) any {
	images := provider.ImageBlocks(msg)
	text := provider.ToolResultTextForImages(msg.TextContent(), len(images) > 0)
	if len(images) == 0 {
		return text
	}
	parts := make([]responsesPart, 0, len(images)+1)
	parts = append(parts, responsesPart{Type: "input_text", Text: text})
	for _, image := range images {
		parts = append(parts, imagePart(image))
	}
	return parts
}

type responsesEvent struct {
	Type     string             `json:"type"`
	Delta    string             `json:"delta"`
	ItemID   string             `json:"item_id"`
	Item     *responsesItem     `json:"item"`
	Response *responsesResponse `json:"response"`
	Error    *responsesError    `json:"error"`
}

type responsesResponse struct {
	Status            string `json:"status"`
	IncompleteDetails *struct {
		Reason string `json:"reason"`
	} `json:"incomplete_details"`
	Usage  *responsesUsage `json:"usage"`
	Error  *responsesError `json:"error"`
	Output []responsesItem `json:"output"`
}

type responsesUsage struct {
	InputTokens        int `json:"input_tokens"`
	OutputTokens       int `json:"output_tokens"`
	InputTokensDetails struct {
		CachedTokens int `json:"cached_tokens"`
	} `json:"input_tokens_details"`
	OutputTokensDetails struct {
		ReasoningTokens int `json:"reasoning_tokens"`
	} `json:"output_tokens_details"`
}

type responsesError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Type    string `json:"type"`
}

type pendingResponseCall struct {
	call *provider.ToolCall
	args strings.Builder
}

func runResponsesStream(s *streamBase) {
	defer close(s.events)
	defer s.Close()

	pending := map[string]*pendingResponseCall{}
	var usage pi.Usage
	stopReason := pi.StopReasonStop
	sawFinal := false

	for {
		event, err := s.reader.Next()
		if err != nil {
			if errors.Is(err, io.EOF) && sawFinal {
				s.emit(provider.Event{Type: provider.EventUsage, Usage: &usage, StopReason: stopReason})
				s.emit(provider.Event{Type: provider.EventDone, StopReason: stopReason})
				return
			}
			if s.ctx.Err() != nil {
				return
			}
			s.emit(provider.Event{Type: provider.EventError, Err: provider.ClassifyTransport(err)})
			return
		}
		if event.Data == "" || event.Data == "[DONE]" {
			continue
		}
		var parsed responsesEvent
		if err := json.Unmarshal([]byte(event.Data), &parsed); err != nil {
			continue
		}
		switch parsed.Type {
		case "response.output_text.delta":
			if parsed.Delta != "" && !s.emit(provider.Event{Type: provider.EventText, Text: parsed.Delta}) {
				return
			}
		case "response.reasoning_summary_text.delta", "response.reasoning_text.delta":
			if parsed.Delta != "" && !s.emit(provider.Event{Type: provider.EventThinking, Text: parsed.Delta}) {
				return
			}
		case "response.output_item.added":
			if parsed.Item != nil && parsed.Item.Type == "function_call" {
				pending[parsed.Item.ID] = &pendingResponseCall{call: &provider.ToolCall{
					ID: parsed.Item.CallID, Name: parsed.Item.Name, Arguments: map[string]any{},
				}}
			}
		case "response.function_call_arguments.delta":
			if call, ok := pending[parsed.ItemID]; ok {
				call.args.WriteString(parsed.Delta)
			}
		case "response.output_item.done":
			if parsed.Item == nil {
				continue
			}
			switch parsed.Item.Type {
			case "function_call":
				call, ok := pending[parsed.Item.ID]
				if !ok {
					call = &pendingResponseCall{call: &provider.ToolCall{
						ID: parsed.Item.CallID, Name: parsed.Item.Name,
					}}
				}
				delete(pending, parsed.Item.ID)
				arguments := strings.TrimSpace(parsed.Item.Arguments)
				if arguments == "" {
					arguments = strings.TrimSpace(call.args.String())
				}
				call.call.Arguments = map[string]any{}
				if arguments != "" {
					if err := json.Unmarshal([]byte(arguments), &call.call.Arguments); err != nil {
						call.call.Arguments = map[string]any{"_raw": arguments}
					}
				}
				if !s.emit(provider.Event{Type: provider.EventToolCall, ToolCall: call.call}) {
					return
				}
			case "reasoning":
				// Summary deltas already produced EventThinking text; the item
				// adds the encrypted payload needed for replay.
				if parsed.Item.EncryptedContent != "" || parsed.Item.ID != "" {
					if !s.emit(provider.Event{
						Type:      provider.EventThinking,
						ItemID:    parsed.Item.ID,
						Signature: parsed.Item.EncryptedContent,
					}) {
						return
					}
				}
			}
		case "response.completed", "response.incomplete":
			if parsed.Response != nil {
				if parsed.Response.Usage != nil {
					usage = parsed.Response.Usage.toPi()
				}
				if parsed.Response.IncompleteDetails != nil &&
					parsed.Response.IncompleteDetails.Reason == "max_output_tokens" {
					stopReason = pi.StopReasonLength
				}
			}
			sawFinal = true
		case "response.failed", "response.error", "error":
			payload := parsed.Error
			if payload == nil && parsed.Response != nil {
				payload = parsed.Response.Error
			}
			message := "request failed"
			code := ""
			if payload != nil {
				message = payload.Message
				code = payload.Code
			}
			s.emit(provider.Event{Type: provider.EventError, Err: &provider.Error{
				Kind:    classifyResponsesError(code, message),
				Message: message,
			}})
			return
		}
	}
}

func (u responsesUsage) toPi() pi.Usage {
	usage := pi.Usage{
		Input:     u.InputTokens,
		Output:    u.OutputTokens,
		CacheRead: u.InputTokensDetails.CachedTokens,
		Reasoning: u.OutputTokensDetails.ReasoningTokens,
	}
	// OpenAI's input_tokens includes cached tokens; pi reports them separately
	// so that input + cacheRead + cacheWrite + output is the real total.
	if usage.CacheRead > 0 {
		usage.Input -= usage.CacheRead
		if usage.Input < 0 {
			usage.Input = 0
		}
	}
	usage.TotalTokens = usage.Input + usage.Output + usage.CacheRead + usage.CacheWrite
	return usage
}

func classifyResponsesError(code, message string) provider.ErrorKind {
	lowerCode := strings.ToLower(code)
	lowerMessage := strings.ToLower(message)
	switch {
	case provider.ContextOverflowText(lowerCode + " " + lowerMessage):
		return provider.ErrorContextOverflow
	case strings.Contains(lowerCode, "rate_limit"), strings.Contains(lowerMessage, "rate limit"):
		return provider.ErrorRateLimit
	case strings.Contains(lowerCode, "quota"), strings.Contains(lowerMessage, "quota"):
		return provider.ErrorQuota
	case strings.Contains(lowerCode, "auth"), strings.Contains(lowerCode, "api_key"):
		return provider.ErrorAuth
	case strings.Contains(lowerCode, "invalid"):
		return provider.ErrorInvalidRequest
	default:
		return provider.ErrorTransient
	}
}
