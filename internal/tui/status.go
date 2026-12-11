package tui

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/cnjam/ezpi/internal/meter"
	"github.com/cnjam/ezpi/internal/pi"
)

// Status is the data behind the two bottom lines: the working directory and
// the metrics/model line (README.md §3.2).
type Status struct {
	Usage         pi.Usage
	ContextTokens int
	ContextWindow int
	Cost          float64
	CostKnown     bool
	Provider      string
	Model         string
	Thinking      string
	Cwd           string

	// Notice replaces the model label with a transient message (copy feedback).
	Notice string
}

// FormatCwd renders the working directory hint above the status line.
func FormatCwd(status Status, width int, theme *Theme) string {
	cwd := status.Cwd
	if cwd == "" {
		return ""
	}
	if width > 0 && lipgloss.Width(cwd) > width {
		cwd = truncateLeft(cwd, width)
	}
	return theme.Fg("dim", cwd)
}

// FormatStatus renders the metrics line: "↑14k ↓206 R1.4k CH10.3% $0.076"
// on the left and "(provider) model • thinking" on the right.
func FormatStatus(status Status, width int, theme *Theme) string {
	left := statusLeft(status)
	right := statusRight(status)
	if width <= 0 {
		return left + " " + right
	}
	gap := width - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		// Drop the model label before dropping metrics; terminals are narrow
		// but the numbers matter more.
		if lipgloss.Width(right) > 0 && width-lipgloss.Width(left) > lipgloss.Width(right)/2 {
			right = ""
			gap = width - lipgloss.Width(left)
		} else {
			return truncateRight(left, width)
		}
	}
	if gap < 1 {
		gap = 1
	}
	return theme.Fg("muted", left) + strings.Repeat(" ", gap) + theme.Fg("dim", right)
}

func statusLeft(status Status) string {
	parts := []string{"↑" + meter.FormatTokens(status.Usage.Input+status.Usage.CacheRead+status.Usage.CacheWrite)}
	parts = append(parts, "↓"+meter.FormatTokens(status.Usage.Output))
	if status.Usage.CacheRead > 0 {
		parts = append(parts, "R"+meter.FormatTokens(status.Usage.CacheRead))
	}
	if status.ContextWindow > 0 {
		percent := float64(status.ContextTokens) / float64(status.ContextWindow) * 100
		parts = append(parts, fmt.Sprintf("CH%.1f%%", percent))
	}
	parts = append(parts, meter.FormatCost(status.Cost, status.CostKnown))
	return strings.Join(parts, " ")
}

func statusRight(status Status) string {
	if status.Notice != "" {
		return status.Notice
	}
	model := status.Model
	if model == "" && status.Provider == "" {
		return ""
	}
	if status.Provider != "" {
		model = "(" + status.Provider + ") " + model
	}
	if status.Thinking != "" && status.Thinking != "off" {
		model += " • " + status.Thinking
	}
	return model
}

func truncateRight(text string, width int) string {
	if lipgloss.Width(text) <= width {
		return text
	}
	runes := []rune(text)
	for len(runes) > 0 && lipgloss.Width(string(runes)) > width {
		runes = runes[:len(runes)-1]
	}
	return string(runes)
}

func truncateLeft(text string, width int) string {
	if width <= 0 {
		return ""
	}
	all := []rune(text)
	runes := all
	for len(runes) > 0 && lipgloss.Width(string(runes))+1 > width {
		runes = runes[1:]
	}
	if len(runes) == len(all) {
		return text
	}
	return "…" + string(runes)
}
