package log

import (
	"reflect"
	"testing"
)

func TestSensitiveKey(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		{"key", true},
		{"apiKey", true},
		{"api_key", true},
		{"accessToken", true},
		{"token", true},
		{"authorization", true},
		{"Authorization", true},
		{"password", true},
		{"clientSecret", true},
		{"secret", true},
		{"totalTokens", false},
		{"tokensBefore", false},
		{"monkey", false},
		{"model", false},
		{"cacheRead", false},
	}
	for _, test := range tests {
		if got := SensitiveKey(test.name); got != test.want {
			t.Errorf("SensitiveKey(%q) = %v, want %v", test.name, got, test.want)
		}
	}
}

func TestRedactText(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"openai key", "failed with sk-abc123def456ghi789", "failed with ***"},
		{"anthropic key", "key=sk-ant-api03-abcdefghijklmnop", "key=***"},
		{"bearer", "Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.payload", "Authorization: Bearer ***"},
		{"bearer lower", "sent bearer abc.def-ghi", "sent Bearer ***"},
		{"plain", "no secrets here", "no secrets here"},
		{"short sk", "sk-short", "sk-short"},
	}
	for _, test := range tests {
		if got := RedactText(test.in); got != test.want {
			t.Errorf("%s: RedactText(%q) = %q, want %q", test.name, test.in, got, test.want)
		}
	}
}

func TestRedactValue(t *testing.T) {
	input := map[string]any{
		"provider":    "anthropic",
		"apiKey":      "literal-key",
		"nested":      map[string]any{"password": "hunter2", "model": "claude"},
		"list":        []any{map[string]any{"token": "abc"}, "sk-abcdefghijkl"},
		"usage":       map[string]any{"totalTokens": 42, "input": 7},
		"description": "Bearer abcdefghijkl",
	}
	got := RedactValue(input)
	want := map[string]any{
		"provider":    "anthropic",
		"apiKey":      "***",
		"nested":      map[string]any{"password": "***", "model": "claude"},
		"list":        []any{map[string]any{"token": "***"}, "***"},
		"usage":       map[string]any{"totalTokens": 42, "input": 7},
		"description": "Bearer ***",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("RedactValue = %#v, want %#v", got, want)
	}
}
