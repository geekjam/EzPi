package openai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"

	"github.com/geekjam/ezpi/internal/pi"
	"github.com/geekjam/ezpi/internal/provider"
)

// CompletionsClient implements the openai-completions API.
type CompletionsClient struct {
	cfg clientConfig
}

// NewCompletions builds the openai-completions adapter.
func NewCompletions(opts provider.Options) (provider.Provider, error) {
	cfg, err := newClientConfig(opts)
	if err != nil {
		return nil, err
	}
	return &CompletionsClient{cfg: cfg}, nil
}

// ID returns the models.json provider key.
func (c *CompletionsClient) ID() string { return c.cfg.id }

// API returns the protocol name.
func (c *CompletionsClient) API() string { return "openai-completions" }

// Stream sends one chat-completions request.
func (c *CompletionsClient) Stream(ctx context.Context, req provider.Request) (provider.Stream, error) {
	body, err := buildCompletionsRequest(req)
	if err != nil {
		return nil, err
	}
	raw, err := c.cfg.postStream(ctx, "/v1/chat/completions", body)
	if err != nil {
		return nil, err
	}
	base := newStreamBase(ctx, raw, c.cfg.idleTimeout)
	go runCompletionsStream(base)
	return base, nil
}

type completionsBody struct {
	Model               string             `json:"model"`
	Messages            []completionsMsg   `json:"messages"`
	Tools               []completionsTool  `json:"tools,omitempty"`
	Stream              bool               `json:"stream"`
	StreamOptions       *streamOptions     `json:"stream_options,omitempty"`
	ReasoningEffort     string             `json:"reasoning_effort,omitempty"`
	Reasoning           *completionsReason `json:"reasoning,omitempty"`
	Thinking            any                `json:"thinking,omitempty"`
	EnableThinking      *bool              `json:"enable_thinking,omitempty"`
	ChatTemplateKwargs  map[string]any     `json:"chat_template_kwargs,omitempty"`
	MaxTokens           *int               `json:"max_tokens,omitempty"`
	MaxCompletionTokens *int               `json:"max_completion_tokens,omitempty"`
}

type streamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

type completionsReason struct {
	Effort  string `json:"effort,omitempty"`
	Enabled *bool  `json:"enabled,omitempty"`
}

// completionsThinking is the object form of the top-level thinking field
// (zai/deepseek). string-thinking uses the plain string form instead.
type completionsThinking struct {
	Type string `json:"type"`
}

// completionsPart is one part of a multimodal user message (content array).
type completionsPart struct {
	Type     string            `json:"type"`
	Text     string            `json:"text,omitempty"`
	ImageURL *completionsImage `json:"image_url,omitempty"`
}

// completionsImage is the image_url object of an image part.
type completionsImage struct {
	URL string `json:"url"`
}

type completionsMsg struct {
	Role             string                `json:"role"`
	Content          any                   `json:"content"`
	Name             string                `json:"name,omitempty"`
	ToolCalls        []completionsToolCall `json:"tool_calls,omitempty"`
	ToolCallID       string                `json:"tool_call_id,omitempty"`
	ReasoningContent string                `json:"reasoning_content,omitempty"`
}

type completionsTool struct {
	Type     string `json:"type"`
	Function struct {
		Name        string         `json:"name"`
		Description string         `json:"description,omitempty"`
		Parameters  map[string]any `json:"parameters,omitempty"`
	} `json:"function"`
}

type completionsToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

func buildCompletionsRequest(req provider.Request) (*completionsBody, error) {
	if req.Model.ID == "" {
		return nil, errors.New("openai-completions: request has no model id")
	}
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = req.Model.MaxTokens
	}
	if maxTokens <= 0 {
		maxTokens = defaultMaxTokens
	}
	body := &completionsBody{
		Model:  req.Model.ID,
		Stream: true,
	}

	compat := req.Model.Compat
	includeUsage := compat.SupportsUsageInStreaming == nil || *compat.SupportsUsageInStreaming
	if includeUsage {
		body.StreamOptions = &streamOptions{IncludeUsage: true}
	}
	// An unset supportsReasoningEffort means "the endpoint supports it", which
	// is what pi's detectCompat assumes for OpenAI-compatible providers and
	// what the responses adapter does. Only an explicit false disables it.
	supportsReasoningEffort := compat.SupportsReasoningEffort == nil || *compat.SupportsReasoningEffort
	if req.Model.Reasoning && req.Thinking == provider.ThinkingOff {
		setCompletionsThinkingOff(body, compat.ThinkingFormat)
	} else if req.Model.Reasoning && supportsReasoningEffort {
		switch compat.ThinkingFormat {
		case "openrouter", "reasoning":
			body.Reasoning = &completionsReason{Effort: responsesEffort(req.Thinking)}
		default:
			body.ReasoningEffort = responsesEffort(req.Thinking)
		}
	}
	if compat.MaxTokensField == "max_completion_tokens" {
		body.MaxCompletionTokens = &maxTokens
	} else {
		body.MaxTokens = &maxTokens
	}

	developerRole := compat.SupportsDeveloperRole != nil && *compat.SupportsDeveloperRole
	toolResultName := compat.RequiresToolResultName != nil && *compat.RequiresToolResultName
	nonNullAssistant := compat.RequiresNonNullAssistantContent != nil && *compat.RequiresNonNullAssistantContent
	thinkingAsText := compat.RequiresThinkingAsText != nil && *compat.RequiresThinkingAsText
	reasoningContent := compat.RequiresReasoningContentOnAssistantMessages != nil &&
		*compat.RequiresReasoningContentOnAssistantMessages
	assistantAfterTool := compat.RequiresAssistantAfterToolResult != nil && *compat.RequiresAssistantAfterToolResult

	if req.System != "" {
		role := "system"
		if developerRole {
			role = "developer"
		}
		body.Messages = append(body.Messages, completionsMsg{Role: role, Content: req.System})
	}

	// pendingToolImages collects the images of consecutive tool results; they
	// are sent as one appended user message right after the tool batch (pi's
	// "Attached image(s) from tool result:" shape). The batch is flushed when a
	// non-tool message starts or the loop ends.
	var pendingToolImages []pi.ContentBlock
	flushToolImages := func() {
		if len(pendingToolImages) == 0 {
			return
		}
		parts := make([]completionsPart, 0, len(pendingToolImages)+1)
		parts = append(parts, completionsPart{Type: "text", Text: "Attached image(s) from tool result:"})
		for _, image := range pendingToolImages {
			parts = append(parts, completionsImagePart(image))
		}
		if assistantAfterTool {
			// The compat flag already put an acknowledgement after the last
			// tool message; reuse it for the pi wording instead of stacking a
			// second assistant message in a row.
			if n := len(body.Messages); n > 0 && isToolAck(body.Messages[n-1]) {
				body.Messages[n-1].Content = toolAckText
			} else {
				body.Messages = append(body.Messages, completionsMsg{Role: "assistant", Content: toolAckText})
			}
		}
		body.Messages = append(body.Messages, completionsMsg{Role: "user", Content: parts})
		pendingToolImages = nil
	}

	for _, msg := range req.Messages {
		if msg.Role != pi.RoleToolResult {
			flushToolImages()
		}
		switch msg.Role {
		case pi.RoleUser:
			body.Messages = append(body.Messages, completionsMsg{Role: "user", Content: userContent(msg)})
		case pi.RoleAssistant:
			out := completionsMsg{Role: "assistant"}
			var text strings.Builder
			var reasoning strings.Builder
			for _, block := range msg.Content {
				switch block.Type {
				case pi.BlockText:
					text.WriteString(block.Text)
				case pi.BlockThinking:
					if thinkingAsText {
						text.WriteString(block.Thinking)
					}
					reasoning.WriteString(block.Thinking)
				case pi.BlockToolCall:
					call := completionsToolCall{ID: block.ID, Type: "function"}
					call.Function.Name = block.Name
					arguments, err := json.Marshal(block.Arguments)
					if err != nil {
						arguments = []byte("{}")
					}
					call.Function.Arguments = string(arguments)
					out.ToolCalls = append(out.ToolCalls, call)
				}
			}
			if reasoningContent && reasoning.Len() > 0 {
				out.ReasoningContent = reasoning.String()
			}
			switch {
			case text.Len() > 0:
				out.Content = text.String()
			case len(out.ToolCalls) > 0:
				out.Content = nil
			case nonNullAssistant:
				out.Content = ""
			default:
				continue
			}
			body.Messages = append(body.Messages, out)
		case pi.RoleToolResult:
			images := provider.ImageBlocks(msg)
			item := completionsMsg{
				Role:       "tool",
				Content:    provider.ToolResultTextForImages(msg.TextContent(), len(images) > 0),
				ToolCallID: msg.ToolCallID,
			}
			if toolResultName {
				item.Name = msg.ToolName
			}
			body.Messages = append(body.Messages, item)
			pendingToolImages = append(pendingToolImages, images...)
			if assistantAfterTool {
				// The compat flag inserts a plain assistant acknowledgement
				// after every tool message; the images follow in the appended
				// user message (with one more acknowledgement before it, see
				// flushToolImages).
				content := any("")
				if nonNullAssistant {
					content = " "
				}
				body.Messages = append(body.Messages, completionsMsg{Role: "assistant", Content: content})
			}
		}
	}
	flushToolImages()

	for _, spec := range req.Tools {
		tool := completionsTool{Type: "function"}
		tool.Function.Name = spec.Name
		tool.Function.Description = spec.Description
		tool.Function.Parameters = spec.Parameters
		if tool.Function.Parameters == nil {
			tool.Function.Parameters = map[string]any{"type": "object"}
		}
		body.Tools = append(body.Tools, tool)
	}

	if len(body.Messages) == 0 {
		return nil, errors.New("openai-completions: request has no messages")
	}
	return body, nil
}

// toolAckText is pi's acknowledgement between a tool message and the user
// message that carries its images.
const toolAckText = "I have processed the tool results."

// isToolAck reports whether message is the empty acknowledgement the compat
// flag inserts after a tool message.
func isToolAck(message completionsMsg) bool {
	if message.Role != "assistant" {
		return false
	}
	content, ok := message.Content.(string)
	return ok && (content == "" || content == " " || content == toolAckText)
}

// userContent encodes a user message: a plain string when it has no images
// (the long-standing shape), or an array of text and image_url parts when it
// does (task 041). Empty text blocks are dropped; an images-only message has
// no text part.
func userContent(msg pi.Message) any {
	images := provider.ImageBlocks(msg)
	if len(images) == 0 {
		return msg.TextContent()
	}
	parts := make([]completionsPart, 0, len(images)+1)
	if text := msg.TextContent(); text != "" {
		parts = append(parts, completionsPart{Type: "text", Text: text})
	}
	for _, image := range images {
		parts = append(parts, completionsImagePart(image))
	}
	return parts
}

// imagePart encodes one image content block as a completions image_url part.
func completionsImagePart(block pi.ContentBlock) completionsPart {
	return completionsPart{
		Type:     "image_url",
		ImageURL: &completionsImage{URL: "data:" + block.MimeType + ";base64," + block.Data},
	}
}

// setCompletionsThinkingOff writes the payload that actually turns thinking
// off for the given compat.thinkingFormat (task 036, matching pi's
// openai-completions.js). Unknown or unset formats keep the old behavior of
// sending nothing; enabling keeps the existing effort path.
func setCompletionsThinkingOff(body *completionsBody, format string) {
	disabled := false
	switch format {
	case "zai", "deepseek":
		body.Thinking = &completionsThinking{Type: "disabled"}
	case "qwen":
		body.EnableThinking = &disabled
	case "qwen-chat-template":
		body.ChatTemplateKwargs = map[string]any{"enable_thinking": false, "preserve_thinking": true}
	case "openrouter":
		body.Reasoning = &completionsReason{Effort: "none"}
	case "together":
		body.Reasoning = &completionsReason{Enabled: &disabled}
	case "string-thinking":
		body.Thinking = "none"
	}
}

type completionsChunk struct {
	Choices []struct {
		Index int `json:"index"`
		Delta struct {
			Content          string `json:"content"`
			ReasoningContent string `json:"reasoning_content"`
			Reasoning        string `json:"reasoning"`
			ToolCalls        []struct {
				Index    int    `json:"index"`
				ID       string `json:"id"`
				Type     string `json:"type"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *completionsUsage `json:"usage"`
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
		Code    any    `json:"code"`
	} `json:"error"`
}

type completionsUsage struct {
	PromptTokens        int `json:"prompt_tokens"`
	CompletionTokens    int `json:"completion_tokens"`
	PromptTokensDetails struct {
		CachedTokens int `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
	CompletionTokensDetails struct {
		ReasoningTokens int `json:"reasoning_tokens"`
	} `json:"completion_tokens_details"`
}

type pendingCompletion struct {
	id   string
	name string
	args strings.Builder
}

func runCompletionsStream(s *streamBase) {
	defer close(s.events)
	defer s.Close()

	pending := map[int]*pendingCompletion{}
	var usage pi.Usage
	usageSeen := false
	stopReason := pi.StopReasonStop
	sawFinish := false

	emitToolCalls := func() bool {
		indexes := make([]int, 0, len(pending))
		for index := range pending {
			indexes = append(indexes, index)
		}
		sort.Ints(indexes)
		for _, index := range indexes {
			call := pending[index]
			arguments := map[string]any{}
			if text := strings.TrimSpace(call.args.String()); text != "" {
				if err := json.Unmarshal([]byte(text), &arguments); err != nil {
					arguments = map[string]any{"_raw": text}
				}
			}
			if !s.emit(provider.Event{Type: provider.EventToolCall, ToolCall: &provider.ToolCall{
				ID: call.id, Name: call.name, Arguments: arguments,
			}}) {
				return false
			}
		}
		pending = map[int]*pendingCompletion{}
		return true
	}

	finish := func() {
		emitToolCalls()
		s.emit(provider.Event{Type: provider.EventUsage, Usage: &usage, StopReason: stopReason})
		s.emit(provider.Event{Type: provider.EventDone, StopReason: stopReason})
	}

	for {
		event, err := s.reader.Next()
		if err != nil {
			if errors.Is(err, io.EOF) && (sawFinish || usageSeen) {
				finish()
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
		if event.Data == "[DONE]" {
			finish()
			return
		}
		var chunk completionsChunk
		if err := json.Unmarshal([]byte(event.Data), &chunk); err != nil {
			continue
		}
		if chunk.Error != nil {
			s.emit(provider.Event{Type: provider.EventError, Err: &provider.Error{
				Kind:    classifyCompletionsError(chunk.Error.Message),
				Message: chunk.Error.Message,
			}})
			return
		}
		if chunk.Usage != nil {
			usage = chunk.Usage.toPi()
			usageSeen = true
		}
		for _, choice := range chunk.Choices {
			if choice.Delta.Content != "" {
				if !s.emit(provider.Event{Type: provider.EventText, Text: choice.Delta.Content}) {
					return
				}
			}
			reasoning := choice.Delta.ReasoningContent
			if reasoning == "" {
				reasoning = choice.Delta.Reasoning
			}
			if reasoning != "" {
				if !s.emit(provider.Event{Type: provider.EventThinking, Text: reasoning}) {
					return
				}
			}
			for _, delta := range choice.Delta.ToolCalls {
				call, ok := pending[delta.Index]
				if !ok {
					call = &pendingCompletion{}
					pending[delta.Index] = call
				}
				if delta.ID != "" {
					call.id = delta.ID
				}
				if delta.Function.Name != "" {
					call.name = delta.Function.Name
				}
				call.args.WriteString(delta.Function.Arguments)
			}
			if choice.FinishReason != nil && *choice.FinishReason != "" {
				stopReason = mapCompletionStopReason(*choice.FinishReason)
				sawFinish = true
			}
		}
		if sawFinish && !emitToolCalls() {
			return
		}
	}
}

func (u completionsUsage) toPi() pi.Usage {
	usage := pi.Usage{
		Input:     u.PromptTokens,
		Output:    u.CompletionTokens,
		CacheRead: u.PromptTokensDetails.CachedTokens,
		Reasoning: u.CompletionTokensDetails.ReasoningTokens,
	}
	if usage.CacheRead > 0 {
		usage.Input -= usage.CacheRead
		if usage.Input < 0 {
			usage.Input = 0
		}
	}
	usage.TotalTokens = usage.Input + usage.Output + usage.CacheRead
	return usage
}

func mapCompletionStopReason(reason string) pi.StopReason {
	switch reason {
	case "length":
		return pi.StopReasonLength
	case "tool_calls", "function_call":
		return pi.StopReasonToolUse
	default:
		return pi.StopReasonStop
	}
}

func classifyCompletionsError(message string) provider.ErrorKind {
	lower := strings.ToLower(message)
	switch {
	case provider.ContextOverflowText(lower):
		return provider.ErrorContextOverflow
	case strings.Contains(lower, "rate limit"), strings.Contains(lower, "too many requests"):
		return provider.ErrorRateLimit
	case strings.Contains(lower, "quota"):
		return provider.ErrorQuota
	case strings.Contains(lower, "api key"), strings.Contains(lower, "unauthorized"):
		return provider.ErrorAuth
	case strings.Contains(lower, "invalid"):
		return provider.ErrorInvalidRequest
	default:
		return provider.ErrorTransient
	}
}
