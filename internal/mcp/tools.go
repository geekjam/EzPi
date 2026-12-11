package mcp

import (
	"fmt"
	"strings"
)

// Tool is one MCP tool description.
type Tool struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	InputSchema any    `json:"inputSchema,omitempty"`
}

// Content is one block of a tool call result.
type Content struct {
	Type     string `json:"type"`
	Text     string `json:"text"`
	Data     string `json:"data"`
	MimeType string `json:"mimeType"`
}

// CallResult is the outcome of tools/call.
type CallResult struct {
	Content []Content `json:"content"`
	IsError bool      `json:"isError"`
}

// Text flattens the result content for terminal output. Binary blocks are
// described instead of dumped so a terminal is never flooded with bytes.
func (r *CallResult) Text() string {
	if r == nil {
		return ""
	}
	var parts []string
	for _, content := range r.Content {
		switch content.Type {
		case "text":
			parts = append(parts, content.Text)
		case "image":
			parts = append(parts, fmt.Sprintf("[image %s]", content.MimeType))
		case "resource":
			parts = append(parts, "[resource]")
		default:
			if content.Text != "" {
				parts = append(parts, content.Text)
			} else {
				parts = append(parts, "["+content.Type+"]")
			}
		}
	}
	return strings.Join(parts, "\n")
}

// Error reports a tool-level failure (isError) with the returned text.
func (r *CallResult) Error() error {
	if r == nil || !r.IsError {
		return nil
	}
	text := strings.TrimSpace(r.Text())
	if text == "" {
		text = "tool returned an error"
	}
	return fmt.Errorf("%s", text)
}
