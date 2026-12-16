// Package meter tracks token usage, cost, and the per-turn dashboard line
// (README.md §5.7, Standards.md §7.2).
package meter

import (
	"encoding/json"
	"unicode"

	"github.com/geekjam/ezpi/internal/pi"
)

// Per-message and per-image overheads used by the estimator.
const (
	messageOverhead = 4
	imageTokens     = 800
)

// CountMessages estimates the token count of a message list. The estimate is
// intentionally rough: it only feeds window/compaction decisions.
func CountMessages(messages []pi.Message) int {
	total := 0
	for _, message := range messages {
		total += messageOverhead + Estimate(messageText(message))
		for _, block := range message.Content {
			if block.Type == pi.BlockImage {
				total += imageTokens
			}
		}
	}
	return total
}

// ContextTokens returns the size of the request context in tokens. When the
// provider has reported usage for the latest assistant turn, that report is the
// anchor: the anchor already covers everything the provider saw, so only the
// messages after it are estimated. Without an anchor every message is
// estimated and anchored is false, letting the caller add the request overhead
// (system prompt and tool declarations) that no message carries
// (Standards.md §7.3).
func ContextTokens(messages []pi.Message) (tokens int, anchored bool) {
	for i := len(messages) - 1; i >= 0; i-- {
		message := messages[i]
		if message.Role != pi.RoleAssistant || message.Usage == nil {
			continue
		}
		// An aborted or failed turn reports the tokens of a request that was
		// not part of the conversation (Standards.md §7.1).
		if message.StopReason == pi.StopReasonError || message.StopReason == pi.StopReasonAborted {
			continue
		}
		anchor := message.Usage.ContextTokens()
		if anchor <= 0 {
			continue
		}
		return anchor + CountMessages(messages[i+1:]), true
	}
	return CountMessages(messages), false
}

// Estimate approximates tokens for text: ASCII at 4 characters per token, CJK
// at one token per character, and other scripts at two characters per token.
func Estimate(text string) int {
	ascii, cjk, other := 0, 0, 0
	for _, r := range text {
		switch {
		case r < unicode.MaxASCII:
			ascii++
		case unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) ||
			unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hangul, r):
			cjk++
		default:
			other++
		}
	}
	return (ascii+3)/4 + cjk + (other+1)/2
}

func messageText(message pi.Message) string {
	total := message.TextContent()
	for _, block := range message.Content {
		switch block.Type {
		case pi.BlockThinking:
			total += block.Thinking
		case pi.BlockToolCall:
			if data, err := json.Marshal(block.Arguments); err == nil {
				total += string(data)
			}
		}
	}
	return total
}
