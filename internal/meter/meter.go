package meter

import (
	"fmt"
	"math"
	"time"

	"github.com/cnjam/ezpi/internal/pi"
)

// Meter accumulates session usage and formats the dashboard line.
type Meter struct {
	ModelID string
	Pricing Pricing
	Output  int

	cost  float64
	known bool
}

// New returns a meter for one model.
func New(modelID string, pricing Pricing) *Meter {
	return &Meter{ModelID: modelID, Pricing: pricing}
}

// Record adds one model call's usage to the session totals. Reasoning tokens
// are already part of Output, and cache tokens are part of CacheRead/CacheWrite,
// so none of them are added twice (Standards.md §5.2).
func (m *Meter) Record(usage pi.Usage) {
	m.Output += usage.Output
	rates, ok := m.Pricing.Resolve(m.ModelID)
	if !ok {
		return
	}
	m.cost += costOf(usage, rates)
	m.known = true
}

// Cost returns the accumulated cost and whether the model has known prices.
func (m *Meter) Cost() (float64, bool) {
	return m.cost, m.known
}

// Line formats one dashboard line:
//
//	[turn 3 · ctx 42.1k/262k (16%, 220k left) · msgs 12 (cached 12.0k) · out 8.2k · $0.31 · elapsed 4m12s]
//
// The window segment tells the model how much room is left, so it can decide
// whether to trim context.json itself (README.md §5.7, Standards.md §7.2).
// window <= 0 means the window is unknown: the segment is omitted and the line
// keeps the plain "ctx <used>" form. messages is the number of messages in
// context.json; it lets the model cut the file by count without reading it.
func (m *Meter) Line(turn, contextTokens, window, cachedTokens, messages int, elapsed time.Duration) string {
	line := fmt.Sprintf("[turn %d · ctx %s", turn, FormatTokens(contextTokens))
	if window > 0 {
		line += fmt.Sprintf("/%s (%d%%, %s left)", FormatWindowTokens(window),
			percentOf(contextTokens, window), FormatWindowTokens(max(window-contextTokens, 0)))
	}
	if messages > 0 {
		line += fmt.Sprintf(" · msgs %d", messages)
	}
	if cachedTokens > 0 {
		line += fmt.Sprintf(" (cached %s)", FormatTokens(cachedTokens))
	}
	line += fmt.Sprintf(" · out %s · %s · elapsed %s]",
		FormatTokens(m.Output), FormatCost(m.cost, m.known), FormatDuration(elapsed))
	return line
}

// percentOf rounds used/window to whole percent; over-window usage exceeds 100.
func percentOf(used, window int) int {
	if window <= 0 {
		return 0
	}
	return int(math.Round(float64(used) * 100 / float64(window)))
}

// FormatWindowTokens renders a context window or budget without decimals: the
// dashboard stays narrow and the model only needs an order of magnitude
// (262144 → 262k, 1048576 → 1M, 512 → 512).
func FormatWindowTokens(tokens int) string {
	switch {
	case tokens >= 1_000_000:
		return fmt.Sprintf("%.0fM", float64(tokens)/1_000_000)
	case tokens >= 1_000:
		if scaled := math.Round(float64(tokens) / 1_000); scaled >= 1000 {
			return fmt.Sprintf("%.0fM", scaled/1_000)
		}
		return fmt.Sprintf("%.0fk", math.Round(float64(tokens)/1_000))
	default:
		return fmt.Sprintf("%d", tokens)
	}
}

// FormatTokens abbreviates token counts (42.1k, 1.2M).
func FormatTokens(tokens int) string {
	switch {
	case tokens >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(tokens)/1_000_000)
	case tokens >= 1_000:
		return fmt.Sprintf("%.1fk", float64(tokens)/1_000)
	default:
		return fmt.Sprintf("%d", tokens)
	}
}

// FormatCost renders USD, showing "—" when the model has no known price.
func FormatCost(cost float64, known bool) string {
	if !known {
		return "—"
	}
	if cost != 0 && cost < 0.01 {
		return fmt.Sprintf("$%.4f", cost)
	}
	return fmt.Sprintf("$%.2f", cost)
}

// FormatDuration renders elapsed time in Go's compact form (4m12s, 1.5s).
func FormatDuration(duration time.Duration) string {
	if duration < time.Millisecond {
		return "0s"
	}
	return duration.Round(time.Millisecond).String()
}

func costOf(usage pi.Usage, rates pi.Cost) float64 {
	const million = 1_000_000.0
	return (float64(usage.Input)*rates.Input +
		float64(usage.Output)*rates.Output +
		float64(usage.CacheRead)*rates.CacheRead +
		float64(usage.CacheWrite)*rates.CacheWrite) / million
}
