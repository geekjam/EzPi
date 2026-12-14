package pi

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Roles used by pi messages.
const (
	RoleUser       = "user"
	RoleAssistant  = "assistant"
	RoleToolResult = "toolResult"
	RoleSystem     = "system"
	// RoleCustom is a coding-agent message an extension injected. pi renamed
	// this role from "hookMessage" to "custom" in session version 3.
	RoleCustom = "custom"
)

// Content block types used by pi messages.
const (
	BlockText     = "text"
	BlockThinking = "thinking"
	BlockToolCall = "toolCall"
	BlockImage    = "image"
)

// StopReason is the reason a model stopped generating a turn. Only the values
// in Standards.md §4.3 are valid; pi rejects "pending" on disk.
type StopReason string

// Stop reasons written to sessions.
const (
	StopReasonStop     StopReason = "stop"
	StopReasonLength   StopReason = "length"
	StopReasonToolUse  StopReason = "toolUse"
	StopReasonError    StopReason = "error"
	StopReasonAborted  StopReason = "aborted"
	StopReasonDeferred StopReason = "deferred"
)

// Valid reports whether s is one of the documented stop reasons. The empty
// string is valid for messages that are not assistant turns yet.
func (s StopReason) Valid() bool {
	switch s {
	case "", StopReasonStop, StopReasonLength, StopReasonToolUse,
		StopReasonError, StopReasonAborted, StopReasonDeferred:
		return true
	default:
		return false
	}
}

// Cost is the pi usage cost object, in US dollars.
type Cost struct {
	Input      float64
	Output     float64
	CacheRead  float64
	CacheWrite float64
	Total      float64

	extra extras
}

// Usage is pi's normalized token accounting. Reasoning tokens are already part
// of Output and must not be added again.
type Usage struct {
	Input       int
	Output      int
	CacheRead   int
	CacheWrite  int
	TotalTokens int
	Reasoning   int
	Cost        *Cost

	extra extras
}

// ContextTokens is the size of the request context reported by the provider,
// the same quantity pi's calculateContextTokens uses: the turn's total tokens,
// falling back to input plus output plus cache reads and writes. It anchors the
// compaction threshold so a real usage report wins over text estimation
// (Standards.md §7.3).
func (u Usage) ContextTokens() int {
	if u.TotalTokens > 0 {
		return u.TotalTokens
	}
	return u.Input + u.Output + u.CacheRead + u.CacheWrite
}

// Message is a pi agent message: a user prompt, an assistant turn, or a tool
// result. User content is written as a plain string when it is a single text
// block, matching pi's own output.
type Message struct {
	Role       string
	Content    []ContentBlock
	Timestamp  int64
	API        string
	Provider   string
	Model      string
	Usage      *Usage
	StopReason StopReason
	ToolCallID string
	ToolName   string
	IsError    bool

	// system message fields (Standards.md §4.3): the first request of a
	// session persists the prompt sections and tool declarations.
	Sections     map[string]string
	ToolsAdded   []ToolRef
	ToolsRemoved []ToolRef
	sectionsSet  bool

	// custom message fields, used when reading sessions written by pi with
	// extensions installed.
	CustomType string
	Display    *bool
	Details    json.RawMessage

	extra extras
}

// ToolRef is one tool declaration stored in a system message.
type ToolRef struct {
	Name        string
	Description string
	Parameters  map[string]any

	extra extras
}

// NewSystemMessage returns the leading system message of a session: the prompt
// sections and the tool declarations of the first request.
func NewSystemMessage(sections map[string]string, tools []ToolRef) Message {
	return Message{Role: RoleSystem, Sections: sections, ToolsAdded: tools, sectionsSet: true}
}

// SetSections replaces the prompt sections of a system message. A nil map
// clears them.
func (m *Message) SetSections(sections map[string]string) {
	m.Sections = sections
	m.sectionsSet = true
}

// ContentBlock is one item of an assistant or tool result message.
type ContentBlock struct {
	Type string

	// text
	Text string

	// thinking
	Thinking          string
	ThinkingSignature string
	// EncryptedContent carries the openai-responses reasoning item payload so
	// the block can be replayed on the next request.
	EncryptedContent string

	// toolCall and reasoning item identity
	ID        string
	Name      string
	Arguments map[string]any

	// image
	Data     string
	MimeType string

	extra extras
}

// NewTextBlock returns a text content block.
func NewTextBlock(text string) ContentBlock {
	return ContentBlock{Type: BlockText, Text: text}
}

// NewThinkingBlock returns a thinking content block.
func NewThinkingBlock(thinking, signature string) ContentBlock {
	return ContentBlock{Type: BlockThinking, Thinking: thinking, ThinkingSignature: signature}
}

// NewToolCallBlock returns a toolCall content block.
func NewToolCallBlock(id, name string, arguments map[string]any) ContentBlock {
	if arguments == nil {
		arguments = map[string]any{}
	}
	return ContentBlock{Type: BlockToolCall, ID: id, Name: name, Arguments: arguments}
}

// NewImageBlock returns an image content block.
func NewImageBlock(data, mimeType string) ContentBlock {
	return ContentBlock{Type: BlockImage, Data: data, MimeType: mimeType}
}

// NewUserMessage returns a user message with one text block.
func NewUserMessage(text string) Message {
	return Message{Role: RoleUser, Content: []ContentBlock{NewTextBlock(text)}}
}

// NewAssistantMessage returns an assistant message with the given blocks.
func NewAssistantMessage(blocks ...ContentBlock) Message {
	return Message{Role: RoleAssistant, Content: blocks}
}

// NewToolResultMessage returns a tool result message.
func NewToolResultMessage(toolCallID, toolName, text string, isError bool) Message {
	return Message{
		Role:       RoleToolResult,
		ToolCallID: toolCallID,
		ToolName:   toolName,
		Content:    []ContentBlock{NewTextBlock(text)},
		IsError:    isError,
	}
}

// TextContent concatenates the text blocks of a message.
func (m Message) TextContent() string {
	var b strings.Builder
	for _, block := range m.Content {
		if block.Type == BlockText {
			b.WriteString(block.Text)
		}
	}
	return b.String()
}

// ToolCalls returns the tool call blocks of a message.
func (m Message) ToolCalls() []ContentBlock {
	var calls []ContentBlock
	for _, block := range m.Content {
		if block.Type == BlockToolCall {
			calls = append(calls, block)
		}
	}
	return calls
}

// HasToolCalls reports whether the message asks for tool execution.
func (m Message) HasToolCalls() bool {
	for _, block := range m.Content {
		if block.Type == BlockToolCall {
			return true
		}
	}
	return false
}

// Clone returns a deep copy of the message. Extra fields are shared because
// they are never mutated after decoding.
func (m Message) Clone() Message {
	clone := m
	clone.Content = make([]ContentBlock, len(m.Content))
	for i, block := range m.Content {
		clone.Content[i] = block.Clone()
	}
	if m.Usage != nil {
		usage := *m.Usage
		if m.Usage.Cost != nil {
			cost := *m.Usage.Cost
			usage.Cost = &cost
		}
		clone.Usage = &usage
	}
	return clone
}

// Clone returns a deep copy of the content block.
func (b ContentBlock) Clone() ContentBlock {
	clone := b
	if b.Arguments != nil {
		clone.Arguments = make(map[string]any, len(b.Arguments))
		for key, value := range b.Arguments {
			clone.Arguments[key] = value
		}
	}
	return clone
}

// --- JSON encoding ----------------------------------------------------------

// extras stores fields this version of ezpi does not model so that a read and
// write round-trip keeps pi's newer fields intact.
type extras map[string]json.RawMessage

// marshalObject merges known fields and preserved extras. Known fields win;
// encoding/json sorts map keys, so the output is deterministic.
func marshalObject(known map[string]any, extra extras) ([]byte, error) {
	out := make(map[string]json.RawMessage, len(known)+len(extra))
	for key, value := range extra {
		out[key] = value
	}
	for key, value := range known {
		encoded, err := json.Marshal(value)
		if err != nil {
			return nil, fmt.Errorf("field %q: %w", key, err)
		}
		out[key] = encoded
	}
	return json.Marshal(out)
}

func newExtras() extras { return extras{} }

func setExtra(extra extras, key string, value json.RawMessage) {
	if extra != nil {
		extra[key] = value
	}
}

// MarshalJSON implements json.Marshaler.
func (m Message) MarshalJSON() ([]byte, error) {
	known := map[string]any{"role": m.Role}
	if (m.Role == RoleUser || m.Role == RoleSystem) && len(m.Content) == 1 &&
		m.Content[0].Type == BlockText && len(m.Content[0].extra) == 0 {
		known["content"] = m.Content[0].Text
	} else {
		content := m.Content
		if content == nil {
			content = []ContentBlock{}
		}
		known["content"] = content
	}
	if m.Timestamp != 0 {
		known["timestamp"] = m.Timestamp
	}
	if m.API != "" {
		known["api"] = m.API
	}
	if m.Provider != "" {
		known["provider"] = m.Provider
	}
	if m.Model != "" {
		known["model"] = m.Model
	}
	if m.Usage != nil {
		known["usage"] = m.Usage
	}
	if m.StopReason != "" {
		known["stopReason"] = m.StopReason
	}
	if m.ToolCallID != "" {
		known["toolCallId"] = m.ToolCallID
	}
	if m.ToolName != "" {
		known["toolName"] = m.ToolName
	}
	if m.Role == RoleToolResult {
		known["isError"] = m.IsError
	}
	if m.sectionsSet {
		if m.Sections == nil {
			known["sections"] = map[string]any{}
		} else {
			known["sections"] = m.Sections
		}
	}
	if m.ToolsAdded != nil {
		known["toolsAdded"] = m.ToolsAdded
	}
	if m.ToolsRemoved != nil {
		known["toolsRemoved"] = m.ToolsRemoved
	}
	if m.CustomType != "" {
		known["customType"] = m.CustomType
	}
	if m.Display != nil {
		known["display"] = *m.Display
	}
	if m.Details != nil {
		known["details"] = m.Details
	}
	return marshalObject(known, m.extra)
}

// UnmarshalJSON implements json.Unmarshaler.
func (m *Message) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*m = Message{extra: newExtras()}
	for key, value := range raw {
		var err error
		switch key {
		case "role":
			err = json.Unmarshal(value, &m.Role)
		case "content":
			err = unmarshalContent(value, &m.Content)
		case "timestamp":
			err = json.Unmarshal(value, &m.Timestamp)
		case "api":
			err = json.Unmarshal(value, &m.API)
		case "provider":
			err = json.Unmarshal(value, &m.Provider)
		case "model":
			err = json.Unmarshal(value, &m.Model)
		case "usage":
			m.Usage = &Usage{}
			err = json.Unmarshal(value, m.Usage)
		case "stopReason":
			err = json.Unmarshal(value, &m.StopReason)
		case "toolCallId":
			err = json.Unmarshal(value, &m.ToolCallID)
		case "toolName":
			err = json.Unmarshal(value, &m.ToolName)
		case "isError":
			err = json.Unmarshal(value, &m.IsError)
		case "sections":
			m.sectionsSet = true
			if string(value) == "null" {
				m.Sections = nil
			} else {
				err = json.Unmarshal(value, &m.Sections)
			}
		case "toolsAdded":
			err = json.Unmarshal(value, &m.ToolsAdded)
		case "toolsRemoved":
			err = json.Unmarshal(value, &m.ToolsRemoved)
		case "customType":
			err = json.Unmarshal(value, &m.CustomType)
		case "display":
			m.Display = new(bool)
			err = json.Unmarshal(value, m.Display)
		case "details":
			m.Details = append(json.RawMessage(nil), value...)
		default:
			setExtra(m.extra, key, value)
		}
		if err != nil {
			return fmt.Errorf("message field %q: %w", key, err)
		}
	}
	if !m.StopReason.Valid() {
		return fmt.Errorf("message: invalid stopReason %q", m.StopReason)
	}
	return nil
}

func unmarshalContent(data json.RawMessage, target *[]ContentBlock) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		*target = nil
		return nil
	}
	if strings.HasPrefix(trimmed, `"`) {
		var text string
		if err := json.Unmarshal(data, &text); err != nil {
			return err
		}
		*target = []ContentBlock{NewTextBlock(text)}
		return nil
	}
	var blocks []ContentBlock
	if err := json.Unmarshal(data, &blocks); err != nil {
		return err
	}
	*target = blocks
	return nil
}

// MarshalJSON implements json.Marshaler.
func (t ToolRef) MarshalJSON() ([]byte, error) {
	known := map[string]any{"name": t.Name}
	if t.Description != "" {
		known["description"] = t.Description
	}
	if t.Parameters != nil {
		known["parameters"] = t.Parameters
	}
	return marshalObject(known, t.extra)
}

// UnmarshalJSON implements json.Unmarshaler.
func (t *ToolRef) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*t = ToolRef{extra: newExtras()}
	for key, value := range raw {
		var err error
		switch key {
		case "name":
			err = json.Unmarshal(value, &t.Name)
		case "description":
			err = json.Unmarshal(value, &t.Description)
		case "parameters":
			err = json.Unmarshal(value, &t.Parameters)
		default:
			setExtra(t.extra, key, value)
		}
		if err != nil {
			return fmt.Errorf("tool field %q: %w", key, err)
		}
	}
	return nil
}

// MarshalJSON implements json.Marshaler.
func (b ContentBlock) MarshalJSON() ([]byte, error) {
	known := map[string]any{"type": b.Type}
	switch b.Type {
	case BlockText:
		known["text"] = b.Text
	case BlockThinking:
		known["thinking"] = b.Thinking
		if b.ThinkingSignature != "" {
			known["thinkingSignature"] = b.ThinkingSignature
		}
		if b.EncryptedContent != "" {
			known["encryptedContent"] = b.EncryptedContent
		}
		if b.ID != "" {
			known["id"] = b.ID
		}
	case BlockToolCall:
		known["id"] = b.ID
		known["name"] = b.Name
		if b.Arguments == nil {
			known["arguments"] = map[string]any{}
		} else {
			known["arguments"] = b.Arguments
		}
	case BlockImage:
		known["data"] = b.Data
		known["mimeType"] = b.MimeType
	}
	return marshalObject(known, b.extra)
}

// UnmarshalJSON implements json.Unmarshaler.
func (b *ContentBlock) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*b = ContentBlock{extra: newExtras()}
	for key, value := range raw {
		var err error
		switch key {
		case "type":
			err = json.Unmarshal(value, &b.Type)
		case "text":
			err = json.Unmarshal(value, &b.Text)
		case "thinking":
			err = json.Unmarshal(value, &b.Thinking)
		case "thinkingSignature":
			err = json.Unmarshal(value, &b.ThinkingSignature)
		case "encryptedContent":
			err = json.Unmarshal(value, &b.EncryptedContent)
		case "id":
			err = json.Unmarshal(value, &b.ID)
		case "name":
			err = json.Unmarshal(value, &b.Name)
		case "arguments":
			err = unmarshalArguments(value, &b.Arguments)
		case "data":
			err = json.Unmarshal(value, &b.Data)
		case "mimeType":
			err = json.Unmarshal(value, &b.MimeType)
		default:
			setExtra(b.extra, key, value)
		}
		if err != nil {
			return fmt.Errorf("content block field %q: %w", key, err)
		}
	}
	return nil
}

func unmarshalArguments(data json.RawMessage, target *map[string]any) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		*target = nil
		return nil
	}
	if strings.HasPrefix(trimmed, `"`) {
		// Some pi versions store tool arguments as a JSON string.
		var inner string
		if err := json.Unmarshal(data, &inner); err != nil {
			return err
		}
		if strings.TrimSpace(inner) == "" {
			*target = nil
			return nil
		}
		return json.Unmarshal([]byte(inner), target)
	}
	return json.Unmarshal(data, target)
}

// MarshalJSON implements json.Marshaler.
func (u Usage) MarshalJSON() ([]byte, error) {
	known := map[string]any{
		"input":       u.Input,
		"output":      u.Output,
		"cacheRead":   u.CacheRead,
		"cacheWrite":  u.CacheWrite,
		"totalTokens": u.TotalTokens,
	}
	if u.Reasoning != 0 {
		known["reasoning"] = u.Reasoning
	}
	if u.Cost != nil {
		known["cost"] = u.Cost
	}
	return marshalObject(known, u.extra)
}

// UnmarshalJSON implements json.Unmarshaler.
func (u *Usage) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*u = Usage{extra: newExtras()}
	for key, value := range raw {
		var err error
		switch key {
		case "input":
			err = json.Unmarshal(value, &u.Input)
		case "output":
			err = json.Unmarshal(value, &u.Output)
		case "cacheRead":
			err = json.Unmarshal(value, &u.CacheRead)
		case "cacheWrite":
			err = json.Unmarshal(value, &u.CacheWrite)
		case "totalTokens":
			err = json.Unmarshal(value, &u.TotalTokens)
		case "reasoning":
			err = json.Unmarshal(value, &u.Reasoning)
		case "cost":
			u.Cost = &Cost{}
			err = json.Unmarshal(value, u.Cost)
		default:
			setExtra(u.extra, key, value)
		}
		if err != nil {
			return fmt.Errorf("usage field %q: %w", key, err)
		}
	}
	return nil
}

// MarshalJSON implements json.Marshaler.
func (c Cost) MarshalJSON() ([]byte, error) {
	return marshalObject(map[string]any{
		"input":      c.Input,
		"output":     c.Output,
		"cacheRead":  c.CacheRead,
		"cacheWrite": c.CacheWrite,
		"total":      c.Total,
	}, c.extra)
}

// UnmarshalJSON implements json.Unmarshaler.
func (c *Cost) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*c = Cost{extra: newExtras()}
	for key, value := range raw {
		var err error
		switch key {
		case "input":
			err = json.Unmarshal(value, &c.Input)
		case "output":
			err = json.Unmarshal(value, &c.Output)
		case "cacheRead":
			err = json.Unmarshal(value, &c.CacheRead)
		case "cacheWrite":
			err = json.Unmarshal(value, &c.CacheWrite)
		case "total":
			err = json.Unmarshal(value, &c.Total)
		default:
			setExtra(c.extra, key, value)
		}
		if err != nil {
			return fmt.Errorf("cost field %q: %w", key, err)
		}
	}
	return nil
}
