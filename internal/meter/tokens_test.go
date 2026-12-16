package meter

import (
	"strings"
	"testing"

	"github.com/geekjam/ezpi/internal/pi"
)

func TestContextTokensUsesLatestUsageAnchor(t *testing.T) {
	messages := []pi.Message{
		pi.NewUserMessage(strings.Repeat("a", 400)), // 4 + 100
		{
			Role:       pi.RoleAssistant,
			Content:    []pi.ContentBlock{pi.NewTextBlock("first answer")},
			Usage:      &pi.Usage{Input: 900, Output: 50, TotalTokens: 950},
			StopReason: pi.StopReasonStop,
		},
		pi.NewUserMessage(strings.Repeat("b", 40)), // 4 + 10
		{
			Role:       pi.RoleAssistant,
			Content:    []pi.ContentBlock{pi.NewTextBlock("second answer")},
			Usage:      &pi.Usage{Input: 1000, Output: 60, TotalTokens: 1060},
			StopReason: pi.StopReasonToolUse,
		},
		pi.NewUserMessage(strings.Repeat("c", 8)), // 4 + 2
	}
	got, anchored := ContextTokens(messages)
	want := 1060 + CountMessages(messages[4:])
	if !anchored {
		t.Fatal("anchored = false, want true")
	}
	if got != want {
		t.Errorf("ContextTokens = %d, want %d", got, want)
	}
}

func TestContextTokensSkipsUnusableUsage(t *testing.T) {
	messages := []pi.Message{
		{
			Role:       pi.RoleAssistant,
			Content:    []pi.ContentBlock{pi.NewTextBlock("good")},
			Usage:      &pi.Usage{Input: 100, Output: 10, TotalTokens: 110},
			StopReason: pi.StopReasonStop,
		},
		{
			Role:       pi.RoleAssistant,
			Content:    []pi.ContentBlock{pi.NewTextBlock("aborted")},
			Usage:      &pi.Usage{Input: 9999, Output: 9999, TotalTokens: 19998},
			StopReason: pi.StopReasonAborted,
		},
		{
			Role:       pi.RoleAssistant,
			Content:    []pi.ContentBlock{pi.NewTextBlock("failed")},
			Usage:      &pi.Usage{Input: 8888, Output: 8888, TotalTokens: 17776},
			StopReason: pi.StopReasonError,
		},
		{
			Role:       pi.RoleAssistant,
			Content:    []pi.ContentBlock{pi.NewTextBlock("empty usage")},
			Usage:      &pi.Usage{},
			StopReason: pi.StopReasonStop,
		},
		pi.NewUserMessage("tail"),
	}
	got, anchored := ContextTokens(messages)
	want := 110 + CountMessages(messages[1:])
	if !anchored {
		t.Fatal("anchored = false, want true")
	}
	if got != want {
		t.Errorf("ContextTokens = %d, want %d", got, want)
	}
}

func TestContextTokensWithoutAnchor(t *testing.T) {
	messages := []pi.Message{
		pi.NewUserMessage("hello"),
		pi.NewAssistantMessage(pi.NewTextBlock("hi")),
		{Role: pi.RoleAssistant, Content: []pi.ContentBlock{pi.NewTextBlock("no usage")}},
	}
	got, anchored := ContextTokens(messages)
	if anchored {
		t.Error("anchored = true, want false")
	}
	if want := CountMessages(messages); got != want {
		t.Errorf("ContextTokens = %d, want %d", got, want)
	}
}

func TestContextTokensFallsBackToUsageParts(t *testing.T) {
	messages := []pi.Message{
		{
			Role:       pi.RoleAssistant,
			Content:    []pi.ContentBlock{pi.NewTextBlock("answer")},
			Usage:      &pi.Usage{Input: 7, Output: 3, CacheRead: 5, CacheWrite: 1},
			StopReason: pi.StopReasonStop,
		},
	}
	got, anchored := ContextTokens(messages)
	if !anchored || got != 16 {
		t.Errorf("ContextTokens = %d, anchored = %v, want 16, true", got, anchored)
	}
}
