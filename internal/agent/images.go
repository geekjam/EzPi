package agent

import (
	"encoding/base64"
	"strings"

	"github.com/geekjam/ezpi/internal/image"
	"github.com/geekjam/ezpi/internal/pi"
	"github.com/geekjam/ezpi/internal/tool"
)

// Image is one base64 image attached to a user prompt or returned by a tool.
type Image struct {
	// Data is the standard base64 encoding of the image bytes.
	Data     string
	MimeType string
}

// ImageSettings mirrors settings.json's images.* keys (task 041). The zero
// value is not a default: the cli fills AutoResize from
// settings.Images.AutoResize, so an Agent built without the cli keeps images
// as they are (no resize).
type ImageSettings struct {
	// AutoResize enables the dimension/payload limits (settings.json
	// images.autoResize, default true).
	AutoResize bool
	// BlockImages replaces every image at the request boundary
	// (settings.json images.blockImages, default false).
	BlockImages bool
}

// imageOptions maps the agent settings onto internal/image options.
func (a *Agent) imageOptions() image.Options {
	opts := image.DefaultOptions()
	opts.AutoResize = a.options.Images.AutoResize
	return opts
}

// userMessage builds the leading user message of a prompt: the text block
// (when non-empty) followed by one image block per attachment.
func userMessage(prompt string, images []Image) pi.Message {
	content := make([]pi.ContentBlock, 0, len(images)+1)
	if prompt != "" {
		content = append(content, pi.NewTextBlock(prompt))
	}
	for _, img := range images {
		if img.Data == "" {
			continue
		}
		content = append(content, pi.NewImageBlock(img.Data, img.MimeType))
	}
	if len(content) == 0 {
		return pi.Message{}
	}
	return pi.Message{Role: pi.RoleUser, Content: content}
}

// normalizeToolImages prepares the images a tool returned: every image goes
// through internal/image (sniff, convert, resize) and becomes an image block;
// hints and omission notices are appended to the result text. A failed image
// never fails the tool call: it becomes an omission notice instead.
func (a *Agent) normalizeToolImages(result *tool.Result) []pi.ContentBlock {
	if result == nil || len(result.Images) == 0 {
		return nil
	}
	opts := a.imageOptions()
	blocks := make([]pi.ContentBlock, 0, len(result.Images))
	notes := make([]string, 0, len(result.Images))
	for _, img := range result.Images {
		data, err := base64.StdEncoding.DecodeString(img.Data)
		if err != nil {
			notes = append(notes, image.OmittedConvertText)
			continue
		}
		prepared, err := image.Process(data, img.MimeType, opts)
		if err != nil {
			notes = append(notes, image.OmittedText(err))
			continue
		}
		blocks = append(blocks, pi.NewImageBlock(base64.StdEncoding.EncodeToString(prepared.Data), prepared.MimeType))
		notes = append(notes, prepared.Hints...)
	}
	result.Text = appendNotes(result.Text, notes)
	return blocks
}

// appendNotes appends hint lines to the tool result text, separated by a
// newline, keeping the existing text.
func appendNotes(text string, notes []string) string {
	if len(notes) == 0 {
		return text
	}
	joined := strings.Join(notes, "\n")
	if strings.TrimSpace(text) == "" {
		return joined
	}
	if strings.HasSuffix(text, "\n") {
		return text + joined
	}
	return text + "\n" + joined
}
