package meter

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/cnjam/ezpi/internal/pi"
)

func TestEstimate(t *testing.T) {
	tests := []struct {
		name string
		text string
		want int
	}{
		{"empty", "", 0},
		{"ascii", "abcdefgh", 2},
		{"ascii rounding", "abcde", 2},
		{"cjk", "你好世界", 4},
		{"mixed", "abcd你好", 3},
	}
	for _, test := range tests {
		if got := Estimate(test.text); got != test.want {
			t.Errorf("%s: Estimate(%q) = %d, want %d", test.name, test.text, got, test.want)
		}
	}
}

func TestCountMessages(t *testing.T) {
	messages := []pi.Message{
		pi.NewUserMessage("abcdefgh"),                                                       // 2 + 4
		pi.NewAssistantMessage(pi.NewToolCallBlock("c1", "bash", nil)),                      // 0 + 4 + 2 ({} json)
		{Role: pi.RoleUser, Content: []pi.ContentBlock{pi.NewImageBlock("x", "image/png")}}, // 0 + 4 + 800
	}
	got := CountMessages(messages)
	if got < 810 || got > 816 {
		t.Errorf("CountMessages = %d", got)
	}
}

func TestPricingResolutionOrder(t *testing.T) {
	model := Pricing{Model: &pi.Cost{Input: 1, Output: 2}}
	override := Pricing{Model: &pi.Cost{Input: 1}, Override: &pi.Cost{Input: 9}}
	builtin := Pricing{}

	rates, ok := model.Resolve("anything")
	if !ok || rates.Input != 1 {
		t.Errorf("model cost = %+v %v", rates, ok)
	}
	rates, ok = override.Resolve("anything")
	if !ok || rates.Input != 9 {
		t.Errorf("override = %+v %v", rates, ok)
	}
	rates, ok = builtin.Resolve("gpt-5")
	if !ok || rates.Input != 1.25 {
		t.Errorf("builtin = %+v %v", rates, ok)
	}
	if _, ok := builtin.Resolve("unknown-model"); ok {
		t.Error("unknown model should not resolve")
	}
}

func TestMeterLineAndCost(t *testing.T) {
	m := New("gpt-5", Pricing{})
	m.Record(pi.Usage{Input: 1_000_000, CacheRead: 1_000_000, Output: 8_200})
	line := m.Line(3, 42_100, 262_144, 12, 12_000, 4*time.Minute+12*time.Second)
	want := "[turn 3 · ctx 42.1k/262k (16%, 220k left) (cached 12.0k) · msgs 12 · out 8.2k · $1.46 · elapsed 4m12s]"
	if line != want {
		t.Fatalf("line = %q, want %q", line, want)
	}
	// 1M input at $1.25 + 1M cache read at $0.125 + 8.2k output at $10 = 1.457 -> $1.46
	cost, known := m.Cost()
	if !known || math.Abs(cost-1.457) > 1e-9 {
		t.Errorf("cost = %.6f known=%v", cost, known)
	}
}

func TestMeterLineWithoutWindow(t *testing.T) {
	m := New("gpt-5", Pricing{})
	m.Record(pi.Usage{Input: 1_200, Output: 34, CacheRead: 100})
	line := m.Line(1, 1_300, 0, 7, 100, time.Second)
	want := "[turn 1 · ctx 1.3k (cached 100) · msgs 7 · out 34 · $0.0019 · elapsed 1s]"
	if line != want {
		t.Fatalf("line = %q, want %q", line, want)
	}
}

func TestMeterLineTreatsOverflowAsZeroLeft(t *testing.T) {
	m := New("m", Pricing{})
	line := m.Line(1, 300_000, 262_144, 5, 0, 0)
	if !strings.Contains(line, "/262k (114%, 0 left, trim context.json)") {
		t.Errorf("line = %q", line)
	}
}

// TestMeterLineAsksToTrimAboveThreshold pins the exact boundary: the line asks
// the model to trim only once it is past TrimPercent of the window.
func TestMeterLineAsksToTrimAboveThreshold(t *testing.T) {
	m := New("m", Pricing{Model: &pi.Cost{Input: 1}})
	window := 100_000
	at := window * TrimPercent / 100
	if line := m.Line(1, at, window, 1, 0, 0); strings.Contains(line, "trim context.json") {
		t.Errorf("at %d%% the line should not ask to trim: %q", TrimPercent, line)
	}
	line := m.Line(1, at+1, window, 1, 0, 0)
	if !strings.Contains(line, ", trim context.json)") {
		t.Errorf("above %d%% the line should ask to trim: %q", TrimPercent, line)
	}
}

// TestMeterLineTrimsBelowCompactionThreshold guards the ordering the prompt
// describes: the dashboard asks for a trim before compaction takes over.
func TestMeterLineTrimsBelowCompactionThreshold(t *testing.T) {
	const window, reserve = 262_144, 32_768
	compactionPercent := (window - reserve) * 100 / window
	if TrimPercent >= compactionPercent {
		t.Errorf("TrimPercent %d must stay below the compaction threshold %d%%",
			TrimPercent, compactionPercent)
	}
}

func TestFormatWindowTokens(t *testing.T) {
	tests := map[int]string{
		0:       "0",
		512:     "512",
		1000:    "1k",
		42100:   "42k",
		220044:  "220k",
		262144:  "262k",
		999999:  "1M",
		1048576: "1M",
		2000000: "2M",
	}
	for tokens, want := range tests {
		if got := FormatWindowTokens(tokens); got != want {
			t.Errorf("FormatWindowTokens(%d) = %q, want %q", tokens, got, want)
		}
	}
}

func TestMeterCacheTokensNotDoubleCharged(t *testing.T) {
	// Cache hits are reported in CacheRead, not Input (Standards.md §5.2).
	m := New("m", Pricing{Model: &pi.Cost{Input: 10, CacheRead: 1}})
	m.Record(pi.Usage{Input: 0, CacheRead: 1_000_000})
	cost, _ := m.Cost()
	if math.Abs(cost-1) > 1e-9 {
		t.Errorf("cost = %v, want 1 (cache read only, not input)", cost)
	}
}

func TestMeterUnknownCost(t *testing.T) {
	m := New("unknown", Pricing{})
	m.Record(pi.Usage{Input: 10, Output: 5})
	line := m.Line(1, 10, 0, 2, 0, 1500*time.Millisecond)
	if !strings.Contains(line, "· — ·") {
		t.Errorf("line = %q", line)
	}
	if strings.Contains(line, "cached") {
		t.Errorf("zero cache should be omitted: %q", line)
	}
}

func TestFormatTokens(t *testing.T) {
	tests := map[int]string{0: "0", 999: "999", 1000: "1.0k", 42_100: "42.1k", 1_200_000: "1.2M"}
	for tokens, want := range tests {
		if got := FormatTokens(tokens); got != want {
			t.Errorf("FormatTokens(%d) = %q, want %q", tokens, got, want)
		}
	}
}

func TestFormatCost(t *testing.T) {
	if got := FormatCost(0.31, true); got != "$0.31" {
		t.Errorf("FormatCost = %q", got)
	}
	if got := FormatCost(0.0042, true); got != "$0.0042" {
		t.Errorf("FormatCost small = %q", got)
	}
	if got := FormatCost(0, false); got != "—" {
		t.Errorf("FormatCost unknown = %q", got)
	}
}
