package meter

import "github.com/geekjam/ezpi/internal/pi"

// Pricing resolves the per-million-token USD rates for a model. Resolution
// order (README.md §4.4): models.json cost -> built-in table ->
// pricing_per_token override.
type Pricing struct {
	// Model is the cost from models.json, per million tokens.
	Model *pi.Cost
	// Override is pricing_per_token from ezpi.json, converted to per million
	// tokens by the caller.
	Override *pi.Cost
}

// Resolve returns the rates for modelID.
func (p Pricing) Resolve(modelID string) (pi.Cost, bool) {
	if p.Override != nil {
		return normalize(*p.Override), true
	}
	if p.Model != nil {
		return normalize(*p.Model), true
	}
	if cost, ok := builtinPrices[modelID]; ok {
		return cost, true
	}
	return pi.Cost{}, false
}

func normalize(cost pi.Cost) pi.Cost {
	if cost.Total == 0 {
		cost.Total = cost.Input + cost.Output + cost.CacheRead + cost.CacheWrite
	}
	return cost
}

// builtinPrices is the offline fallback table, in USD per million tokens,
// copied from pi's model catalog for models without a models.json cost.
var builtinPrices = map[string]pi.Cost{
	"gpt-5":         {Input: 1.25, Output: 10, CacheRead: 0.125},
	"gpt-5-mini":    {Input: 0.25, Output: 2, CacheRead: 0.025},
	"gpt-5-nano":    {Input: 0.05, Output: 0.4, CacheRead: 0.005},
	"gpt-5-pro":     {Input: 15, Output: 120},
	"gpt-5.1":       {Input: 1.25, Output: 10, CacheRead: 0.125},
	"gpt-5.2":       {Input: 1.75, Output: 14, CacheRead: 0.175},
	"gpt-5.2-pro":   {Input: 21, Output: 168},
	"gpt-5.3-codex": {Input: 1.75, Output: 14, CacheRead: 0.175},
	"gpt-5.4":       {Input: 2.5, Output: 15, CacheRead: 0.25},
	"gpt-5.4-mini":  {Input: 0.75, Output: 4.5, CacheRead: 0.075},
	"gpt-5.4-nano":  {Input: 0.2, Output: 1.25, CacheRead: 0.02},
	"gpt-4.1":       {Input: 2, Output: 8, CacheRead: 0.5},
	"gpt-4.1-mini":  {Input: 0.4, Output: 1.6, CacheRead: 0.1},
	"gpt-4.1-nano":  {Input: 0.1, Output: 0.4, CacheRead: 0.025},
	"gpt-4o":        {Input: 2.5, Output: 10, CacheRead: 1.25},
	"gpt-4o-mini":   {Input: 0.15, Output: 0.6, CacheRead: 0.075},
	"gpt-4-turbo":   {Input: 10, Output: 30},
	"o1":            {Input: 15, Output: 60, CacheRead: 7.5},
	"o3":            {Input: 2, Output: 8, CacheRead: 0.5},
	"o3-mini":       {Input: 1.1, Output: 4.4, CacheRead: 0.55},
	"o4-mini":       {Input: 1.1, Output: 4.4, CacheRead: 0.275},
}
