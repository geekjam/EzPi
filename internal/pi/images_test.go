package pi

import (
	"reflect"
	"strings"
	"testing"
)

func imageMessage(role string, sizes ...int) Message {
	content := make([]ContentBlock, 0, len(sizes))
	for _, size := range sizes {
		content = append(content, NewImageBlock(strings.Repeat("a", size), "image/png"))
	}
	return Message{Role: role, Content: content}
}

func TestSanitizeImagesUnsupportedModel(t *testing.T) {
	messages := []Message{
		imageMessage(RoleUser, 8),
		NewAssistantMessage(NewTextBlock("ok")),
		imageMessage(RoleToolResult, 8),
	}
	out := SanitizeImages(messages, ImageSanitizeOptions{AcceptsImages: false})
	if len(out) != 3 {
		t.Fatalf("messages = %d", len(out))
	}
	if out[0].Content[0].Type != BlockText || out[0].Content[0].Text != ImageOmittedUserText {
		t.Errorf("user content = %+v", out[0].Content)
	}
	if out[2].Content[0].Type != BlockText || out[2].Content[0].Text != ImageOmittedToolText {
		t.Errorf("tool content = %+v", out[2].Content)
	}
	// The input is never modified.
	if messages[0].Content[0].Type != BlockImage {
		t.Errorf("input was modified: %+v", messages[0].Content)
	}
}

func TestSanitizeImagesBlockImagesWins(t *testing.T) {
	messages := []Message{
		{Role: RoleUser, Content: []ContentBlock{
			NewTextBlock("look"), NewImageBlock("aGk=", "image/png"), NewImageBlock("aGk=", "image/png"),
		}},
	}
	out := SanitizeImages(messages, ImageSanitizeOptions{AcceptsImages: true, BlockImages: true})
	content := out[0].Content
	if len(content) != 2 || content[0].Text != "look" || content[1].Text != ImageBlockedText {
		t.Errorf("content = %+v", content)
	}
}

func TestSanitizeImagesMergesAdjacentNotices(t *testing.T) {
	messages := []Message{
		{Role: RoleUser, Content: []ContentBlock{
			NewImageBlock("aGk=", "image/png"),
			NewImageBlock("aGQ=", "image/png"),
			NewTextBlock("caption"),
		}},
	}
	out := SanitizeImages(messages, ImageSanitizeOptions{AcceptsImages: false})
	content := out[0].Content
	if len(content) != 2 || content[0].Text != ImageOmittedUserText || content[1].Text != "caption" {
		t.Errorf("content = %+v", content)
	}
}

func TestSanitizeImagesKeepsImagesForVisionModel(t *testing.T) {
	messages := []Message{imageMessage(RoleUser, 8)}
	out := SanitizeImages(messages, ImageSanitizeOptions{AcceptsImages: true})
	if !reflect.DeepEqual(out, messages) {
		t.Errorf("vision model changed messages: %+v", out)
	}
}

func TestSanitizeImagesBudget(t *testing.T) {
	// 20 images of ~1MiB base64 each = 20MiB, under the 25MiB trigger.
	messages := make([]Message, 0, 20)
	chunk := 1 << 20
	for i := 0; i < 20; i++ {
		messages = append(messages, imageMessage(RoleUser, chunk))
	}
	out := SanitizeImages(messages, ImageSanitizeOptions{AcceptsImages: true})
	total := imageBytes(out)
	if total != 20*chunk {
		t.Errorf("under the trigger: %d bytes kept, want all", total)
	}

	// 30 images: 30MiB > 25MiB trigger, so the oldest are removed until the
	// payload fits the 15MiB target.
	messages = make([]Message, 0, 30)
	for i := 0; i < 30; i++ {
		messages = append(messages, imageMessage(RoleUser, chunk))
	}
	out = SanitizeImages(messages, ImageSanitizeOptions{AcceptsImages: true})
	total = imageBytes(out)
	if total > ImageBudgetTargetBytes {
		t.Errorf("payload = %d bytes, want <= %d", total, ImageBudgetTargetBytes)
	}
	removed := 0
	removedIndex := -1
	for index, message := range out {
		for _, block := range message.Content {
			if block.Type == BlockText && block.Text == ImageRemovedText {
				removed++
				if removedIndex < 0 {
					removedIndex = index
				}
			}
		}
	}
	if removed != 15 {
		t.Errorf("removed images = %d, want 15", removed)
	}
	// The oldest images go first: the last messages keep their images.
	if removedIndex != 0 {
		t.Errorf("first replacement at message %d, want 0", removedIndex)
	}
	if out[29].Content[0].Type != BlockImage {
		t.Errorf("newest image was removed: %+v", out[29].Content)
	}
	// The input is untouched and a second pass is a no-op (idempotent).
	if messages[0].Content[0].Type != BlockImage {
		t.Errorf("input was modified")
	}
	again := SanitizeImages(out, ImageSanitizeOptions{AcceptsImages: true})
	if !reflect.DeepEqual(again, out) {
		t.Errorf("SanitizeImages is not idempotent")
	}
	if !reflect.DeepEqual(SanitizeImages(messages, ImageSanitizeOptions{AcceptsImages: true}), out) {
		t.Errorf("SanitizeImages is not deterministic")
	}
}

func TestSanitizeImagesBudgetCustomThresholds(t *testing.T) {
	messages := []Message{imageMessage(RoleUser, 100), imageMessage(RoleUser, 100)}
	out := SanitizeImages(messages, ImageSanitizeOptions{
		AcceptsImages: true, TriggerBytes: 150, TargetBytes: 150,
	})
	if imageBytes(out) > 150 {
		t.Errorf("payload = %d, want <= 150", imageBytes(out))
	}
	if out[0].Content[0].Type != BlockText || out[0].Content[0].Text != ImageRemovedText {
		t.Errorf("oldest image = %+v", out[0].Content)
	}
	if out[1].Content[0].Type != BlockImage {
		t.Errorf("newest image = %+v", out[1].Content)
	}
}

func imageBytes(messages []Message) int {
	total := 0
	for _, message := range messages {
		for _, block := range message.Content {
			if block.Type == BlockImage {
				total += len(block.Data)
			}
		}
	}
	return total
}
