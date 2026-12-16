package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/geekjam/ezpi/internal/keymap"
	"github.com/geekjam/ezpi/internal/text"
)

// dockedTranscriptRows is how many rows of output stay visible above a docked
// component, so a dialog never covers the transcript completely.
const dockedTranscriptRows = 3

// componentLines lays out the message area while a component is mounted: the
// transcript keeps the top of the area and the component is docked at the
// bottom, behind a heading rule. A dialog must not swallow the output the user
// was reading, so a few transcript rows always stay visible above it and the
// transcript remains scrollable, selectable and foldable (Standards.md §9.1).
func (a *App) componentLines(width, height int) []string {
	if height <= 0 || width <= 0 {
		return nil
	}
	heading := a.componentHeading(width)
	headingRows := a.componentHeadingRows()
	block := a.componentBlock(width, height-headingRows)
	transcriptRows := height - headingRows - len(block)
	if transcriptRows < 0 {
		transcriptRows = 0
	}
	a.componentTranscriptRows = transcriptRows

	a.transcript.SetSize(width, max(transcriptRows, 1))

	out := make([]string, 0, height)
	if transcriptRows > 0 {
		visible, first := a.transcript.VisibleLines()
		for i, line := range visible {
			out = append(out, a.highlightLine(line, first+i))
		}
	}
	for len(out) < transcriptRows {
		out = append(out, "")
	}
	if headingRows > 0 {
		out = append(out, heading)
	}
	for _, line := range block {
		out = append(out, text.Truncate(line, width, ""))
	}
	for len(out) < height {
		out = append(out, "")
	}
	return out[:height]
}

// componentBlockBudget is the height a docked component may use inside an area
// of the given height: the area minus the transcript rows it must leave
// visible. The component returns only the lines it needs, so a tall budget
// costs nothing; it only bounds how much of the output a dialog can cover.
func componentBlockBudget(area int) int {
	budget := area - dockedTranscriptRows
	if budget < 1 {
		budget = 1
	}
	return budget
}

// componentBlock renders the docked component. Its lines are cached between
// frames and only refreshed when the width or the budget changes.
func (a *App) componentBlock(width, area int) []string {
	budget := componentBlockBudget(area)
	if lines := a.component.lines; len(lines) > 0 &&
		a.component.width == width && a.component.height == budget {
		return lines
	}
	return a.component.render(a.theme, width, budget)
}

// componentArea is the height available to the message area (transcript plus a
// docked component): everything above the input area minus its separator and
// the status lines.
func (a *App) componentArea() int {
	statusHeight := 0
	if a.showStatus {
		statusHeight = statusLines
	}
	area := a.height - statusHeight - 1
	if area < 1 {
		area = 24
	}
	return area
}

// componentHeadingRows is the one row the heading takes, or zero when the
// component declares no title.
func (a *App) componentHeadingRows() int {
	if strings.TrimSpace(a.component.req.Spec.Title) == "" {
		return 0
	}
	return 1
}

// componentHeading is the rule that separates the transcript from the docked
// component: the component title set into a dim line, so the block reads as a
// dialog rather than as more output.
func (a *App) componentHeading(width int) string {
	label := strings.TrimSpace(a.component.req.Spec.Title)
	if label == "" {
		return ""
	}
	pad := width - text.Width(label) - 4
	if pad < 0 {
		pad = 0
	}
	return a.theme.Fg("borderMuted", "──") +
		a.theme.Fg("borderAccent", " "+label+" ") +
		a.theme.Fg("borderMuted", strings.Repeat("─", pad))
}

// transcriptInteractive reports whether mouse input on the transcript should be
// handled: always, except under a full-screen overlay such as a picker.
func (a *App) transcriptInteractive() bool {
	return a.overlay == overlayNone || a.overlay == overlayComponent
}

// transcriptRow reports whether a screen row belongs to the transcript; while a
// component is docked, the rows of its block are not selectable.
func (a *App) transcriptRow(y int) bool {
	if a.overlay != overlayComponent {
		return true
	}
	return y < a.componentTranscriptRows
}

// handleComponentScroll keeps the output above a docked component scrollable.
// The transcript actions come from the keymap, so a rebound key keeps working;
// they are handled before the component sees the key, so a dialog can never
// swallow the history the user opened it from (Standards.md §9.1).
func (a *App) handleComponentScroll(msg tea.KeyPressMsg) bool {
	if a.keys == nil {
		return false
	}
	for _, action := range a.keys.ActionsFor(msg) {
		switch action {
		case keymap.ActionTranscriptPageUp:
			a.transcript.ScrollPage(-1)
		case keymap.ActionTranscriptPageDown:
			a.transcript.ScrollPage(1)
		case keymap.ActionTranscriptTop:
			a.transcript.ScrollToTop()
		case keymap.ActionTranscriptBottom:
			a.transcript.ScrollToBottom()
		default:
			continue
		}
		return true
	}
	return false
}
