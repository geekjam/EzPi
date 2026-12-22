package pi

// Request-boundary image sanitization (task 041). Images stay in context.json
// for every model; only the request projection is adjusted:
//
//   - images.blockImages replaces every image with a blocked notice;
//   - a model without image input replaces images with an omitted notice
//     (different wording for user and tool results);
//   - the total inline payload is bounded: when the images of a request exceed
//     ImageBudgetTriggerBytes the oldest ones are replaced by a removed notice
//     until the payload fits ImageBudgetTargetBytes. The trigger/target pair
//     keeps the request prefix stable for the prompt cache (opencode's bound).
//
// Like SanitizeForModel, SanitizeImages never modifies its input and is
// deterministic and idempotent.

// Placeholder texts and the request image budget (task 041).
const (
	ImageOmittedUserText = "(image omitted: model does not support images)"
	ImageOmittedToolText = "(tool image omitted: model does not support images)"
	ImageBlockedText     = "Image reading is disabled."
	ImageRemovedText     = "[This image was removed to reduce the request size and is no longer visible. Do not make claims about its contents from memory. If needed, retrieve it again with an available tool or ask the user to attach it again.]"

	// ImageBudgetTriggerBytes is the total inline image payload (base64
	// length) above which the budget starts replacing images.
	ImageBudgetTriggerBytes = 25 << 20
	// ImageBudgetTargetBytes is the payload the replacement brings the
	// request down to.
	ImageBudgetTargetBytes = 15 << 20
)

// ImageSanitizeOptions configures SanitizeImages.
type ImageSanitizeOptions struct {
	// AcceptsImages reports whether the target model accepts image input.
	AcceptsImages bool
	// BlockImages replaces every image with ImageBlockedText.
	BlockImages bool
	// TriggerBytes and TargetBytes override the budget thresholds; zero uses
	// ImageBudgetTriggerBytes / ImageBudgetTargetBytes.
	TriggerBytes int
	TargetBytes  int
}

// SanitizeImages applies the image rules to a request's messages: blockImages
// first, then the unsupported-model placeholders, then the total size budget.
// Messages that need no change are reused as-is; changed messages are copies.
func SanitizeImages(messages []Message, opts ImageSanitizeOptions) []Message {
	trigger := opts.TriggerBytes
	if trigger <= 0 {
		trigger = ImageBudgetTriggerBytes
	}
	target := opts.TargetBytes
	if target <= 0 {
		target = ImageBudgetTargetBytes
	}

	if opts.BlockImages {
		return replaceImages(messages, func(Message) string { return ImageBlockedText })
	}
	if !opts.AcceptsImages {
		return replaceImages(messages, func(message Message) string {
			if message.Role == RoleToolResult {
				return ImageOmittedToolText
			}
			return ImageOmittedUserText
		})
	}

	total := 0
	for _, message := range messages {
		for _, block := range message.Content {
			if block.Type == BlockImage {
				total += len(block.Data)
			}
		}
	}
	if total <= trigger {
		return messages
	}

	// Replace the oldest images in order until the payload is within target.
	out := make([]Message, 0, len(messages))
	remaining := total
	for _, message := range messages {
		if remaining <= target || !hasImageBlock(message) {
			out = append(out, message)
			continue
		}
		content := make([]ContentBlock, 0, len(message.Content))
		changed := false
		for _, block := range message.Content {
			if block.Type == BlockImage && remaining > target {
				remaining -= len(block.Data)
				changed = true
				appendTextBlock(&content, ImageRemovedText)
				continue
			}
			content = append(content, block)
		}
		if !changed {
			out = append(out, message)
			continue
		}
		message = message.Clone()
		message.Content = content
		out = append(out, message)
	}
	return out
}

// replaceImages rewrites every image block of every message with the notice
// text, merging adjacent identical notices into one text block.
func replaceImages(messages []Message, notice func(Message) string) []Message {
	out := make([]Message, 0, len(messages))
	for _, message := range messages {
		if !hasImageBlock(message) {
			out = append(out, message)
			continue
		}
		text := notice(message)
		content := make([]ContentBlock, 0, len(message.Content))
		for _, block := range message.Content {
			if block.Type == BlockImage {
				appendTextBlock(&content, text)
				continue
			}
			content = append(content, block)
		}
		message = message.Clone()
		message.Content = content
		out = append(out, message)
	}
	return out
}

// appendTextBlock appends a text block, merging it with the previous block
// when that block carries the same text (consecutive images collapse into one
// notice).
func appendTextBlock(content *[]ContentBlock, text string) {
	if n := len(*content); n > 0 {
		last := (*content)[n-1]
		if last.Type == BlockText && last.Text == text {
			return
		}
	}
	*content = append(*content, NewTextBlock(text))
}

func hasImageBlock(message Message) bool {
	for _, block := range message.Content {
		if block.Type == BlockImage {
			return true
		}
	}
	return false
}
