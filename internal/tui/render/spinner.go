package render

import (
	"strings"
	"time"

	"github.com/geekjam/ezpi/internal/text"
)

// FrameInterval is how fast the working line's star animates. It is the only
// cadence source for that line: the TUI ticks at this rate, while the message
// changes only when the run reports a new activity (Standards.md §9.2).
const FrameInterval = 125 * time.Millisecond

// DefaultActivity is the phrase the working line shows until the run reports
// one. The TUI passes agent.ActivityWorking; this value is the fallback for
// callers that do not.
const DefaultActivity = "Working"

// maxActivityWidth bounds the activity phrase so a long command cannot push the
// dashes and the elapsed time around; longer phrases are cut with "…".
const maxActivityWidth = 44

// workingFrames animates the star on the working line. Only the frame moves on
// a timer, in the spirit of pi's loader.
var workingFrames = []string{"✳", "✢", "✶", "✻", "✽"}

// Spinner formats the working line and animates its star. The activity phrase
// is set from agent events, so the text stays put while the star turns
// ("─── ✳  Running go test ./... ─────── (12s)").
type Spinner struct {
	defaultMessage string
	message        string
	frame          int
}

// NewSpinner returns a spinner whose phrase starts as defaultMessage. An empty
// default selects DefaultActivity.
func NewSpinner(defaultMessage string) *Spinner {
	if defaultMessage == "" {
		defaultMessage = DefaultActivity
	}
	defaultMessage = text.SanitizeLine(defaultMessage)
	return &Spinner{defaultMessage: defaultMessage, message: defaultMessage}
}

// SetMessage replaces the activity phrase. The phrase is a bash command in the
// worst case, so it is sanitized before it reaches the frame; an empty message
// falls back to the default, and repeating the current phrase is a no-op.
func (s *Spinner) SetMessage(message string) {
	if message == "" {
		message = s.defaultMessage
	}
	message = text.SanitizeLine(message)
	if message == s.message {
		return
	}
	s.message = message
}

// Message returns the current activity phrase.
func (s *Spinner) Message() string {
	if s.message == "" {
		return s.defaultMessage
	}
	return s.message
}

// Advance moves to the next star frame. The phrase is untouched.
func (s *Spinner) Advance() {
	s.frame++
}

// Frame returns the current star frame.
func (s *Spinner) Frame() string {
	if len(workingFrames) == 0 {
		return "✳"
	}
	return workingFrames[s.frame%len(workingFrames)]
}

// Line formats one full-width working line:
//
//	─── ✳  Running go test ./... ──────────────── (12s)
//
// The star is followed by two spaces so the frame does not crowd the phrase.
// With elapsed <= 0 the suffix is just a space: that is the mode the input
// border uses to leave room for the caller to append a right-aligned pill
// (the "jump to latest" hint), so no elapsed time is shown there.
func (s *Spinner) Line(theme Colors, width int, elapsed time.Duration) string {
	if width < 1 {
		width = 1
	}
	message := s.Message() + "..."
	if text.Width(message) > maxActivityWidth {
		// Truncate the phrase with its ellipsis so a cut command does not end
		// in both "…" and "...".
		message = TruncateActivity(message)
	}
	label := "─── " + s.Frame() + "  " + message + " "
	suffix := " "
	if elapsed > 0 {
		suffix = " (" + FormatElapsed(elapsed) + ") "
	}
	remaining := width - text.Width(label) - text.Width(suffix)
	if remaining < 3 {
		// Too narrow for the dashes: keep the phrase but never overflow.
		line := s.Frame() + "  " + message
		return fg(theme, "borderMuted", text.Truncate(line, width, ""))
	}
	return fg(theme, "borderMuted", label+strings.Repeat("─", remaining)+suffix)
}

// TruncateActivity cuts an activity phrase to maxActivityWidth columns, adding
// "…" when it does not fit.
func TruncateActivity(message string) string {
	if text.Width(message) <= maxActivityWidth {
		return message
	}
	return text.Truncate(message, maxActivityWidth, "…")
}
