// Package log writes ezpi's runtime logs. Every value that leaves the process
// through a log or an export passes through RedactText/RedactValue first
// (Standards.md §11).
package log

import (
	"encoding/json"
	"regexp"
	"strings"
)

// Redacted is the replacement for secret values.
const Redacted = "***"

var (
	skPattern     = regexp.MustCompile(`sk-[A-Za-z0-9_-]{8,}`)
	bearerPattern = regexp.MustCompile(`(?i)bearer\s+[A-Za-z0-9._~+/=-]+`)
)

// SensitiveKey reports whether a field name denotes a secret. The check is
// case-insensitive and understands camelCase and snake_case, so "apiKey",
// "api_key", and "authorization" match while token counters such as
// "totalTokens" and "tokensBefore" do not.
func SensitiveKey(name string) bool {
	for _, word := range splitWords(name) {
		switch word {
		case "key", "token", "secret", "authorization", "password":
			return true
		}
	}
	return false
}

// RedactText masks known secret shapes inside free-form text.
func RedactText(text string) string {
	text = skPattern.ReplaceAllString(text, Redacted)
	return bearerPattern.ReplaceAllString(text, "Bearer "+Redacted)
}

// RedactValue walks maps and slices and redacts secret fields and strings.
func RedactValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, item := range typed {
			if SensitiveKey(key) {
				out[key] = Redacted
				continue
			}
			out[key] = RedactValue(item)
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = RedactValue(item)
		}
		return out
	case string:
		return RedactText(typed)
	default:
		return value
	}
}

// RedactJSON redacts a JSON document.
func RedactJSON(data []byte) ([]byte, error) {
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		return nil, err
	}
	return json.Marshal(RedactValue(value))
}

// splitWords splits a field name into lowercase words on separators and
// camelCase boundaries.
func splitWords(name string) []string {
	var words []string
	var current strings.Builder
	flush := func() {
		if current.Len() > 0 {
			words = append(words, strings.ToLower(current.String()))
			current.Reset()
		}
	}
	var previous rune
	for i, r := range name {
		switch {
		case r == '_' || r == '-' || r == '.' || r == ' ':
			flush()
		case i > 0 && r >= 'A' && r <= 'Z' && (previous >= 'a' && previous <= 'z' || previous >= '0' && previous <= '9'):
			flush()
			current.WriteRune(r)
		default:
			current.WriteRune(r)
		}
		previous = r
	}
	flush()
	return words
}
