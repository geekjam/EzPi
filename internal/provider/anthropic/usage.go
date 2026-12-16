package anthropic

import "github.com/geekjam/ezpi/internal/pi"

// wireUsage is the Anthropic usage object. Cache reads and cache writes are
// reported separately from input tokens; they map 1:1 onto pi's Usage fields
// (Standards.md §5.2).
type wireUsage struct {
	InputTokens              int `json:"input_tokens"`
	OutputTokens             int `json:"output_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
}

// toPi converts an Anthropic usage object to pi's normalized form.
func (u wireUsage) toPi() pi.Usage {
	usage := pi.Usage{
		Input:      u.InputTokens,
		Output:     u.OutputTokens,
		CacheRead:  u.CacheReadInputTokens,
		CacheWrite: u.CacheCreationInputTokens,
	}
	usage.TotalTokens = usage.Input + usage.Output + usage.CacheRead + usage.CacheWrite
	return usage
}

// apply merges a later usage object into a pi.Usage value.
func mergeUsage(u *pi.Usage, later wireUsage) {
	if later.InputTokens != 0 {
		u.Input = later.InputTokens
	}
	if later.OutputTokens != 0 {
		u.Output = later.OutputTokens
	}
	if later.CacheReadInputTokens != 0 {
		u.CacheRead = later.CacheReadInputTokens
	}
	if later.CacheCreationInputTokens != 0 {
		u.CacheWrite = later.CacheCreationInputTokens
	}
	u.TotalTokens = u.Input + u.Output + u.CacheRead + u.CacheWrite
}
