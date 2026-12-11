// Package meter tracks token usage, cost, and the per-turn dashboard line
// (README.md §5.7, Standards.md §7.2).
package meter

import (
	"encoding/json"
	"unicode"

	"github.com/cnjam/ezpi/internal/pi"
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
