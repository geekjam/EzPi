package tui

import (
	"context"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/geekjam/ezpi/internal/text"
)

// ComponentSpec is one generic overlay component mounted by an extension
// through pi.ui.custom. The TUI knows nothing about what the component means:
// it renders the lines, forwards keys verbatim, and closes when a callback
// says so (Standards.md §9.1).
type ComponentSpec struct {
	Title     string
	Attention bool
	Render    func(width, height int) ([]string, error)
	// OnKey and OnPaste report whether the component should close.
	OnKey   func(key string) (bool, error)
	OnPaste func(text string) (bool, error)
}

// Components bridges the extension host to the running App. The host blocks in
// Run while the App renders the component; the App finishes the request when
// the component closes.
type Components struct {
	requests chan *ComponentRequest
	notices  chan string
}

// NewComponents returns a bridge with one pending request slot.
func NewComponents() *Components {
	return &Components{requests: make(chan *ComponentRequest, 1), notices: make(chan string, 8)}
}

// Notify implements the extension host's notice channel (pi.ui.notify). The
// App drains it and shows the text as a transcript note.
func (c *Components) Notify(text string) {
	if c == nil || text == "" {
		return
	}
	select {
	case c.notices <- text:
	default:
		// Drop notices rather than block an extension; the next frame is not
		// worth stalling a tool call for.
	}
}

// notify drains pending notices as one message.
type notifyMsg struct{ text string }

func (c *Components) nextNotice() tea.Cmd {
	if c == nil {
		return nil
	}
	return func() tea.Msg {
		text, ok := <-c.notices
		if !ok {
			return nil
		}
		return notifyMsg{text: text}
	}
}

// Run implements the extension host's presenter. It returns when the component
// closes or the context ends; the component itself decides the outcome
// (pi.ui.custom resolves inside the host).
func (c *Components) Run(ctx context.Context, spec ComponentSpec) error {
	if c == nil {
		return fmt.Errorf("components are not available in this run")
	}
	req := &ComponentRequest{Spec: spec, done: make(chan struct{})}
	select {
	case c.requests <- req:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case <-req.done:
		return req.err
	case <-ctx.Done():
		req.cancel()
		return ctx.Err()
	}
}

// next returns a command that waits for the next component request.
func (c *Components) next() tea.Cmd {
	if c == nil {
		return nil
	}
	return func() tea.Msg {
		req, ok := <-c.requests
		if !ok {
			return nil
		}
		return componentMsg{req: req}
	}
}

// ComponentRequest is one mounted component awaiting its close.
type ComponentRequest struct {
	Spec ComponentSpec

	done    chan struct{}
	err     error
	closed  bool
	canceld bool
}

// finish completes the request; later calls are ignored.
func (r *ComponentRequest) finish(err error) {
	if r == nil || r.closed {
		return
	}
	r.closed = true
	r.err = err
	close(r.done)
}

// cancel marks the request abandoned; the App dismisses it without finishing.
func (r *ComponentRequest) cancel() {
	if r == nil || r.canceld {
		return
	}
	r.canceld = true
	close(r.done)
}

// finished reports whether the request already returned or was abandoned.
func (r *ComponentRequest) finished() bool {
	select {
	case <-r.done:
		return true
	default:
		return false
	}
}

// componentMsg carries one component into the event loop.
type componentMsg struct{ req *ComponentRequest }

// componentOverlay holds the mounted request and the last render.
type componentOverlay struct {
	req      *ComponentRequest
	width    int
	height   int
	lines    []string
	rendered bool
}

// render draws the component at the given size, clipping it to the available
// height and adding a scroll hint when content is hidden.
func (c *componentOverlay) render(theme *Theme, width, height int) []string {
	c.width, c.height = width, height
	if width <= 0 || height <= 0 {
		return nil
	}
	lines, err := c.req.Spec.Render(width, height)
	if err != nil {
		lines = []string{theme.Fg("error", "component error: "+err.Error())}
	}
	c.lines = clipLines(theme, clampLines(lines, width), height)
	c.rendered = true
	return c.lines
}

// key forwards one keystroke and reports whether the component closed.
func (c *componentOverlay) key(keystroke string) bool {
	if c.req.Spec.OnKey == nil {
		return false
	}
	closed, err := c.req.Spec.OnKey(keystroke)
	if err != nil {
		return true
	}
	return closed
}

// paste forwards pasted text and reports whether the component closed.
func (c *componentOverlay) paste(text string) bool {
	if c.req.Spec.OnPaste == nil {
		return false
	}
	closed, err := c.req.Spec.OnPaste(text)
	if err != nil {
		return true
	}
	return closed
}

// clampLines truncates every line to width cells; a component must never break
// the layout by handing back a line wider than the terminal. The lines are also
// sanitized (SGR color survives): the JS side is not trusted to leave the
// terminal alone (Standards.md §9.2).
func clampLines(lines []string, width int) []string {
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = truncateCells(text.SanitizeStyledLine(line), width)
	}
	return out
}

// clipLines cuts lines to height, reserving the last row for a scroll hint
// when content is hidden below.
func clipLines(theme *Theme, lines []string, height int) []string {
	if height <= 0 {
		return nil
	}
	if len(lines) <= height {
		return lines
	}
	visible := append([]string(nil), lines[:height-1]...)
	hint := fmt.Sprintf("↓ %d more lines", len(lines)-height+1)
	return append(visible, theme.Fg("dim", hint))
}

// truncateCells cuts text to width cells. It understands the ANSI styling a
// component already applied, so the cut never lands inside an escape.
func truncateCells(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if text.Width(s) <= width {
		return s
	}
	return text.Truncate(s, width, "…")
}

// keyText returns the keystroke a component sees: bubbletea's canonical
// spelling ("a", "enter", "shift+enter", "ctrl+]", "esc", "up", "tab").
func keyText(msg tea.KeyPressMsg) string {
	return msg.Key().Keystroke()
}

// componentTitle renders the overlay heading, or "" when the component has no
// title.
func componentTitle(spec ComponentSpec, theme *Theme) string {
	if strings.TrimSpace(spec.Title) == "" {
		return ""
	}
	return theme.Fg("borderAccent", spec.Title)
}

// mountComponent installs a component request as the active overlay and renders
// its first frame.
func (a *App) mountComponent(req *ComponentRequest) bool {
	a.componentPrev = a.overlay
	a.component = &componentOverlay{req: req}
	a.overlay = overlayComponent
	// The slash menu would float over the docked block; the editor is hidden
	// while a component is mounted, so its completion has no meaning (§9.1).
	a.completion = nil
	a.renderComponent()
	return req.Spec.Attention
}

// renderComponent refreshes the mounted component at the current size.
func (a *App) renderComponent() {
	if a.component == nil {
		return
	}
	width := a.width
	if width <= 0 {
		width = 80
	}
	// Render eagerly: a keystroke changed the component's state and the cached
	// frame is stale (Standards.md §9.1).
	a.component.render(a.theme, width, componentBlockBudget(a.componentArea()-a.componentHeadingRows()))
}

// handleComponentKey forwards one keystroke to the mounted component and
// re-renders it, because a key changes the component's state and the overlay
// must show the new frame (Standards.md §9.1).
func (a *App) handleComponentKey(msg tea.KeyPressMsg) tea.Cmd {
	if a.component == nil {
		a.overlay = overlayNone
		return nil
	}
	if a.component.req.finished() {
		a.finishComponent()
		return nil
	}
	keystroke := keyText(msg)
	if keystroke == "" {
		return nil
	}
	// Scrolling the output above the dialog stays available while it is open
	// and never reaches the component (Standards.md §9.1).
	if a.handleComponentScroll(msg) {
		return nil
	}
	if a.component.key(keystroke) {
		a.finishComponent()
		return nil
	}
	a.renderComponent()
	return nil
}

// finishComponent completes the request and dismisses the overlay, returning to
// whatever overlay was mounted before (the startup trust prompt, for instance).
func (a *App) finishComponent() {
	if a.component == nil {
		return
	}
	a.component.req.finish(nil)
	a.component = nil
	a.overlay = a.componentPrev
	if a.overlay == overlayComponent {
		a.overlay = overlayNone
	}
	a.componentPrev = overlayNone
	a.componentTranscriptRows = 0
}
