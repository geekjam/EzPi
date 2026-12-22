package mcp

import (
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/geekjam/ezpi/internal/tool"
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

// Parts splits the result for the agent: the text parts (text, resource and
// unknown blocks, image blocks skipped) and the images (image blocks with a
// non-empty, valid base64 payload). An image block whose data is empty or not
// base64 is dropped and noted in the text. Text() keeps the terminal-facing
// flattening (including "[image mime]") for ezpi mcp.
func (r *CallResult) Parts() (string, []tool.Image) {
	if r == nil {
		return "", nil
	}
	var parts []string
	var images []tool.Image
	for _, content := range r.Content {
		switch content.Type {
		case "text":
			parts = append(parts, content.Text)
		case "image":
			data := strings.TrimSpace(content.Data)
			if data == "" {
				parts = append(parts, "[image omitted: no data]")
				continue
			}
			if _, err := base64.StdEncoding.DecodeString(data); err != nil {
				parts = append(parts, "[image omitted: invalid base64 data]")
				continue
			}
			images = append(images, tool.Image{Data: data, MimeType: content.MimeType})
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
	return strings.Join(parts, "\n"), images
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
