package tui

import (
	"strings"
	"testing"

	"github.com/geekjam/ezpi/internal/pi"
)

func TestStatusLine(t *testing.T) {
	theme := testTheme(t)
	status := Status{
		Usage:         pi.Usage{Input: 14000, Output: 206, CacheRead: 1400},
		ContextTokens: 14000,
		ContextWindow: 136000,
		Cost:          0.076,
		CostKnown:     true,
		Provider:      "anthropic-proxy",
		Model:         "claude-sonnet-5",
		Thinking:      "high",
	}
	line := FormatStatus(status, 100, theme)
	plain := stripANSI(line)
	for _, want := range []string{"↑15.4k", "↓206", "R1.4k", "CH10.3%", "$0.08", "(anthropic-proxy) claude-sonnet-5 • high"} {
		if !strings.Contains(plain, want) {
			t.Errorf("status line missing %q:\n%s", want, plain)
		}
	}
	if width := visibleWidth(line); width > 100 {
		t.Errorf("status line is %d cells wide, want <= 100", width)
	}
}

func TestFormatStatusNotice(t *testing.T) {
	status := Status{
		Usage:  pi.Usage{Input: 100, Output: 20},
		Model:  "claude-sonnet-5",
		Notice: "copied 12 chars",
	}
	line := FormatStatus(status, 80, testTheme(t))
	plain := stripANSI(line)
	if !strings.Contains(plain, "copied 12 chars") {
		t.Errorf("notice missing: %q", plain)
	}
	if strings.Contains(plain, "claude-sonnet-5") {
		t.Errorf("notice must replace the model label: %q", plain)
	}
	if w := visibleWidth(line); w != 80 {
		t.Errorf("line is %d cells, want 80", w)
	}
}

func TestStatusLineUnknownCost(t *testing.T) {
	line := FormatStatus(Status{Usage: pi.Usage{Input: 5, Output: 1}}, 80, testTheme(t))
	if !strings.Contains(stripANSI(line), "—") {
		t.Errorf("unknown pricing must render an em dash:\n%s", stripANSI(line))
	}
	if strings.Contains(stripANSI(line), "CH") {
		t.Errorf("no context window means no CH metric:\n%s", stripANSI(line))
	}
}

func TestStatusLineNarrow(t *testing.T) {
	status := Status{Usage: pi.Usage{Input: 100, Output: 2, CacheRead: 1}, ContextWindow: 1000, ContextTokens: 250,
		Provider: "p", Model: "m", Thinking: "low"}
	line := FormatStatus(status, 30, testTheme(t))
	if w := visibleWidth(line); w > 30 {
		t.Errorf("line is %d cells, want <= 30: %q", w, stripANSI(line))
	}
}

func TestStatusLineNoThinkingWhenOff(t *testing.T) {
	line := FormatStatus(Status{Model: "m", Thinking: "off"}, 60, testTheme(t))
	if strings.Contains(stripANSI(line), "•") {
		t.Errorf("thinking=off should not add a bullet: %q", stripANSI(line))
	}
}

func TestFormatCwd(t *testing.T) {
	cwd := `E:\MyWork\textkit`
	line := FormatCwd(Status{Cwd: cwd}, 80, testTheme(t))
	if stripANSI(line) != cwd {
		t.Errorf("cwd = %q", stripANSI(line))
	}
	narrow := FormatCwd(Status{Cwd: cwd}, 8, testTheme(t))
	if w := visibleWidth(narrow); w > 8 {
		t.Errorf("narrow cwd is %d cells: %q", w, stripANSI(narrow))
	}
	if !strings.HasPrefix(stripANSI(narrow), "…") {
		t.Errorf("narrow cwd should be elided on the left: %q", stripANSI(narrow))
	}
}
