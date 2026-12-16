package meter

import (
	"fmt"

	"github.com/geekjam/ezpi/internal/pi"
)

// Meter accumulates session usage and cost. It never formats text for the
// model: usage is reported to the interface (TUI status line, --json events),
// not injected into the conversation (README.md §5.7).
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

func costOf(usage pi.Usage, rates pi.Cost) float64 {
	const million = 1_000_000.0
	return (float64(usage.Input)*rates.Input +
		float64(usage.Output)*rates.Output +
		float64(usage.CacheRead)*rates.CacheRead +
		float64(usage.CacheWrite)*rates.CacheWrite) / million
}
