package agent

import (
	"errors"
	"fmt"

	"github.com/geekjam/ezpi/internal/pi"
)

// Sentinel errors for run limits, mapped to exit code 1.
var (
	ErrMaxTurns = errors.New("max turns reached")
	ErrMaxCost  = errors.New("max cost reached")
)

// usageCost converts one usage record into USD using models.json prices, which
// are quoted per million tokens.
func usageCost(usage pi.Usage, rates *pi.Cost) float64 {
	if rates == nil {
		return 0
	}
	const million = 1_000_000.0
	return (float64(usage.Input)*rates.Input +
		float64(usage.Output)*rates.Output +
		float64(usage.CacheRead)*rates.CacheRead +
		float64(usage.CacheWrite)*rates.CacheWrite) / million
}

// addUsage sums the counters of two usage records. Cost is not summed because
// adapters leave it nil and the meter computes it from rates.
func addUsage(total, next pi.Usage) pi.Usage {
	total.Input += next.Input
	total.Output += next.Output
	total.CacheRead += next.CacheRead
	total.CacheWrite += next.CacheWrite
	total.TotalTokens += next.TotalTokens
	total.Reasoning += next.Reasoning
	return total
}

// checkLimits enforces max_turns and max_cost_usd (README.md §4.4).
func (a *Agent) checkLimits() error {
	if err := a.checkTurnLimit(); err != nil {
		return err
	}
	return a.checkCostLimit()
}

// checkTurnLimit stops before starting a model call beyond max_turns.
func (a *Agent) checkTurnLimit() error {
	if a.options.MaxTurns > 0 && a.turn >= a.options.MaxTurns {
		return fmt.Errorf("%w: %d turns", ErrMaxTurns, a.options.MaxTurns)
	}
	return nil
}

// checkCostLimit stops as soon as accumulated usage exceeds max_cost_usd.
func (a *Agent) checkCostLimit() error {
	if a.options.MaxCostUSD == nil {
		return nil
	}
	spent := usageCost(a.totalUsage, a.options.Cost)
	if spent >= *a.options.MaxCostUSD {
		return fmt.Errorf("%w: $%.4f of $%.4f", ErrMaxCost, spent, *a.options.MaxCostUSD)
	}
	return nil
}
