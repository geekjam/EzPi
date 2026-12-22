package agent

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"path/filepath"
	"strings"
	"testing"

	ctxstore "github.com/geekjam/ezpi/internal/context"
	"github.com/geekjam/ezpi/internal/pi"
	"github.com/geekjam/ezpi/internal/provider"
	"github.com/geekjam/ezpi/internal/provider/fake"
	"github.com/geekjam/ezpi/internal/tool"
)

// pngBase64 encodes a small opaque PNG and returns its base64 and byte length.
func pngBase64(t *testing.T, w, h int) (string, []byte) {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x), G: uint8(y), B: 0x80, A: 0xff})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes()), buf.Bytes()
}

func imageBlocks(message pi.Message) []pi.ContentBlock {
	var blocks []pi.ContentBlock
	for _, block := range message.Content {
		if block.Type == pi.BlockImage {
			blocks = append(blocks, block)
		}
	}
	return blocks
}

func TestRunWithImagesSendsImageBlocks(t *testing.T) {
	p := fake.New(fake.Step{Text: "seen"})
	a, _, _ := newTestAgent(t, p, func(options *Options) {
		options.Model.Input = []string{"text", "image"}
	})
	data, _ := pngBase64(t, 8, 8)
	if _, err := a.RunWithImages(context.Background(), "what is this?", []Image{{Data: data, MimeType: "image/png"}}); err != nil {
		t.Fatalf("RunWithImages: %v", err)
	}
	requests := p.Requests()
	if len(requests) != 1 {
		t.Fatalf("requests = %d", len(requests))
	}
	first := requests[0].Messages[0]
	if first.Role != pi.RoleUser || first.Content[0].Type != pi.BlockText || first.Content[0].Text != "what is this?" {
		t.Fatalf("first message = %+v", first)
	}
	blocks := imageBlocks(first)
	if len(blocks) != 1 || blocks[0].Data != data || blocks[0].MimeType != "image/png" {
		t.Errorf("image blocks = %+v", blocks)
	}
}

func TestRunWithImagesOnlyImages(t *testing.T) {
	p := fake.New(fake.Step{Text: "seen"})
	a, _, _ := newTestAgent(t, p, func(options *Options) {
		options.Model.Input = []string{"text", "image"}
	})
	data, _ := pngBase64(t, 4, 4)
	if _, err := a.RunWithImages(context.Background(), "", []Image{{Data: data, MimeType: "image/png"}}); err != nil {
		t.Fatalf("RunWithImages: %v", err)
	}
	first := p.Requests()[0].Messages[0]
	if first.Role != pi.RoleUser || len(first.Content) != 1 || first.Content[0].Type != pi.BlockImage {
		t.Errorf("first message = %+v", first)
	}
}

// TestNonVisionModelGetsRequestPlaceholders pins task 041 R2: context.json
// keeps the image, the request carries the placeholder, and switching back to
// a vision model restores the image.
func TestNonVisionModelGetsRequestPlaceholders(t *testing.T) {
	dir := t.TempDir()
	contextPath := filepath.Join(dir, "context.json")
	data, _ := pngBase64(t, 8, 8)

	textOnly := fake.New(fake.Step{Text: "first"})
	ag, _ := contextAgent(t, textOnly, dir, contextPath, func(options *Options) {
		options.Model.Input = []string{"text"}
	})
	if _, err := ag.RunWithImages(context.Background(), "look", []Image{{Data: data, MimeType: "image/png"}}); err != nil {
		t.Fatalf("RunWithImages: %v", err)
	}
	request := textOnly.Requests()[0]
	first := request.Messages[0]
	if len(imageBlocks(first)) != 0 {
		t.Errorf("non-vision request still carries images: %+v", first.Content)
	}
	if !strings.Contains(first.TextContent(), pi.ImageOmittedUserText) {
		t.Errorf("request text = %q, want the omitted placeholder", first.TextContent())
	}

	stored, err := ctxstore.Load(contextPath)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(imageBlocks(stored.Messages[0])) != 1 {
		t.Errorf("context.json lost the image: %+v", stored.Messages[0].Content)
	}
	if strings.Contains(stored.Messages[0].TextContent(), pi.ImageOmittedUserText) {
		t.Errorf("context.json holds the placeholder: %+v", stored.Messages[0].Content)
	}

	// The same context addressed to a vision model gets the image back.
	vision := fake.New(fake.Step{Text: "second"})
	ag2, _ := contextAgent(t, vision, dir, contextPath, func(options *Options) {
		options.Model.Input = []string{"text", "image"}
		options.InitialHistory = stored.Messages
	})
	if _, err := ag2.Run(context.Background(), "again"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	restored := vision.Requests()[0].Messages[0]
	if len(imageBlocks(restored)) != 1 {
		t.Errorf("vision model request lost the image: %+v", restored.Content)
	}
}

func TestBlockImagesSettingReplacesImages(t *testing.T) {
	p := fake.New(fake.Step{Text: "ok"})
	a, _, _ := newTestAgent(t, p, func(options *Options) {
		options.Model.Input = []string{"text", "image"}
		options.Images.BlockImages = true
	})
	data, _ := pngBase64(t, 4, 4)
	if _, err := a.RunWithImages(context.Background(), "look", []Image{{Data: data, MimeType: "image/png"}}); err != nil {
		t.Fatalf("RunWithImages: %v", err)
	}
	first := p.Requests()[0].Messages[0]
	if len(imageBlocks(first)) != 0 || !strings.Contains(first.TextContent(), pi.ImageBlockedText) {
		t.Errorf("request = %+v", first.Content)
	}
}

func TestQueuePushWithImages(t *testing.T) {
	queue := NewQueue()
	data, _ := pngBase64(t, 4, 4)
	queue.PushWithImages("queued", []Image{{Data: data, MimeType: "image/png"}})
	queue.Push("")
	message, ok := queue.Pop()
	if !ok {
		t.Fatal("queue is empty")
	}
	if message.Role != pi.RoleUser || len(imageBlocks(message)) != 1 || message.TextContent() != "queued" {
		t.Errorf("queued message = %+v", message)
	}
	if _, ok := queue.Pop(); ok {
		t.Errorf("empty text was queued")
	}
}

// imageTool returns one image and optional text from a tool call.
type imageTool struct {
	result tool.Result
}

func (i *imageTool) Name() string                { return "shot" }
func (i *imageTool) Description() string         { return "returns an image" }
func (i *imageTool) InputSchema() map[string]any { return map[string]any{"type": "object"} }
func (i *imageTool) Call(context.Context, map[string]any) (tool.Result, error) {
	return i.result, nil
}

func TestToolResultImagesBecomeBlocks(t *testing.T) {
	data, _ := pngBase64(t, 6, 6)
	shot := &imageTool{result: tool.Result{Text: "screenshot", Images: []tool.Image{{Data: data, MimeType: "image/png"}}}}
	p := fake.New(
		fake.Step{ToolCalls: []provider.ToolCall{{ID: "call_1", Name: "shot"}}},
		fake.Step{Text: "done"},
	)
	a, _, _ := newTestAgent(t, p, func(options *Options) {
		options.Tools = tool.NewRegistry(shot)
		options.Model.Input = []string{"text", "image"}
	})
	if _, err := a.Run(context.Background(), "take a shot"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	requests := p.Requests()
	if len(requests) != 2 {
		t.Fatalf("requests = %d", len(requests))
	}
	var result pi.Message
	for _, message := range requests[1].Messages {
		if message.Role == pi.RoleToolResult {
			result = message
		}
	}
	if result.TextContent() != "screenshot" {
		t.Errorf("tool text = %q", result.TextContent())
	}
	blocks := imageBlocks(result)
	if len(blocks) != 1 || blocks[0].Data != data || blocks[0].MimeType != "image/png" {
		t.Errorf("tool image blocks = %+v", blocks)
	}
}

func TestToolResultImageOnlyAndInvalid(t *testing.T) {
	data, _ := pngBase64(t, 6, 6)
	// An image-only result: the text is empty, the placeholder keeps the block
	// legal in the adapters.
	shot := &imageTool{result: tool.Result{Images: []tool.Image{{Data: data, MimeType: "image/png"}}}}
	p := fake.New(
		fake.Step{ToolCalls: []provider.ToolCall{{ID: "call_1", Name: "shot"}}},
		fake.Step{Text: "done"},
	)
	a, _, _ := newTestAgent(t, p, func(options *Options) {
		options.Tools = tool.NewRegistry(shot)
		options.Model.Input = []string{"text", "image"}
	})
	if _, err := a.Run(context.Background(), "take a shot"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	var result pi.Message
	for _, message := range p.Requests()[1].Messages {
		if message.Role == pi.RoleToolResult {
			result = message
		}
	}
	if len(imageBlocks(result)) != 1 {
		t.Errorf("image-only result lost its image: %+v", result.Content)
	}
	if result.TextContent() != "" {
		t.Errorf("image-only text = %q, want empty", result.TextContent())
	}

	// An invalid base64 image becomes an omission notice and no image block.
	bad := &imageTool{result: tool.Result{Text: "text", Images: []tool.Image{{Data: "!!!", MimeType: "image/png"}}}}
	p = fake.New(
		fake.Step{ToolCalls: []provider.ToolCall{{ID: "call_1", Name: "shot"}}},
		fake.Step{Text: "done"},
	)
	a, _, _ = newTestAgent(t, p, func(options *Options) {
		options.Tools = tool.NewRegistry(bad)
		options.Model.Input = []string{"text", "image"}
	})
	if _, err := a.Run(context.Background(), "take a shot"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	for _, message := range p.Requests()[1].Messages {
		if message.Role != pi.RoleToolResult {
			continue
		}
		if len(imageBlocks(message)) != 0 {
			t.Errorf("invalid image produced a block: %+v", message.Content)
		}
		if !strings.Contains(message.TextContent(), "Image omitted") {
			t.Errorf("text = %q, want an omission notice", message.TextContent())
		}
	}
}

func TestToolImageHintAppended(t *testing.T) {
	// A large image is resized and the dimension hint is appended to the text.
	big, _ := pngBase64(t, 3000, 10)
	shot := &imageTool{result: tool.Result{Text: "shot", Images: []tool.Image{{Data: big, MimeType: "image/png"}}}}
	p := fake.New(
		fake.Step{ToolCalls: []provider.ToolCall{{ID: "call_1", Name: "shot"}}},
		fake.Step{Text: "done"},
	)
	a, _, _ := newTestAgent(t, p, func(options *Options) {
		options.Tools = tool.NewRegistry(shot)
		options.Model.Input = []string{"text", "image"}
		options.Images.AutoResize = true
	})
	if _, err := a.Run(context.Background(), "take a shot"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	for _, message := range p.Requests()[1].Messages {
		if message.Role != pi.RoleToolResult {
			continue
		}
		if !strings.Contains(message.TextContent(), "[Image: original 3000x10") {
			t.Errorf("text = %q, want the dimension hint", message.TextContent())
		}
	}
}
