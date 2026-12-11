package render

import (
	"strings"
	"time"

	bubblespinner "charm.land/bubbles/v2/spinner"
	"charm.land/lipgloss/v2"
)

// DefaultGerunds is the built-in spinner word list, in the spirit of pi's
// working line ("─── ✳ Pondering... ───").
var DefaultGerunds = []string{
	"Pondering", "Noodling", "Percolating", "Mulling", "Cogitating",
	"Ruminating", "Simmering", "Brewing", "Tinkering", "Puttering",
	"Riffing", "Scheming", "Hatching", "Conjuring", "Spelunking",
	"Divining", "Sussing", "Untangling", "Wrangling", "Finagling",
	"Massaging", "Sculpting", "Whittling", "Forging", "Drafting",
	"Sketching", "Composing", "Curating", "Aligning", "Calibrating",
	"Tuning", "Polishing", "Honing", "Sharpening", "Refining",
}

// workingFrames animates the star on the working line. It is a bubbles
// spinner so the cadence matches the rest of the Charm stack.
var workingFrames = bubblespinner.Spinner{
	Frames: []string{"✳", "✢", "✶", "✻", "✽"},
	FPS:    time.Second / 8,
}

// Spinner rotates a gerund and formats the working line. The word list is
// injectable so tests get a deterministic sequence (Standards.md §9.2).
type Spinner struct {
	words []string
	index int
	icon  bubblespinner.Spinner
}

// NewSpinner returns a spinner over the given words. An empty list selects
// DefaultGerunds.
func NewSpinner(words []string) *Spinner {
	if len(words) == 0 {
		words = DefaultGerunds
	}
	return &Spinner{words: append([]string(nil), words...), icon: workingFrames}
}

// Advance moves to the next gerund.
func (s *Spinner) Advance() {
	s.index++
}

// Word returns the current gerund.
func (s *Spinner) Word() string {
	if len(s.words) == 0 {
		return "Working"
	}
	return s.words[s.index%len(s.words)]
}

// Frame returns the current star frame.
func (s *Spinner) Frame() string {
	if len(s.icon.Frames) == 0 {
		return "✳"
	}
	return s.icon.Frames[s.index%len(s.icon.Frames)]
}

// Line formats one full-width working line:
//
//	─── ✳ Pondering... ─────────────── (1.2s)
func (s *Spinner) Line(theme Colors, width int, elapsed time.Duration) string {
	if width < 30 {
		width = 30
	}
	label := "─ " + s.Frame() + " " + s.Word() + "... "
	suffix := " "
	if elapsed > 0 {
		suffix = " (" + FormatDuration(elapsed) + ") "
	}
	remaining := width - lipgloss.Width(label) - lipgloss.Width(suffix)
	if remaining < 3 {
		return fg(theme, "borderMuted", s.Frame()+" "+s.Word()+"...")
	}
	return fg(theme, "borderMuted", label+strings.Repeat("─", remaining)+suffix)
}

// TurnSummary is the collapsed end-of-turn line ("Worked for 2m 10s · 3 commands").
func (s *Spinner) TurnSummary(theme Colors, duration time.Duration, commands int) string {
	return WorkedFor(theme, duration, commands, "")
}
