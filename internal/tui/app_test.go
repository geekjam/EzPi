package tui

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/geekjam/ezpi/internal/agent"
	"github.com/geekjam/ezpi/internal/pi"
	"github.com/geekjam/ezpi/internal/tool"
	"github.com/geekjam/ezpi/internal/tui/render"
)

// newTestApp builds just enough App for event handling: no Host and no Runner,
// so nothing touches the disk or the model (Standards.md §9.2).
func newTestApp() *App {
	return &App{
		transcript: NewTranscript(nil),
		spinner:    render.NewSpinner(agent.ActivityWorking),
	}
}

func TestApplyEventShowsActivity(t *testing.T) {
	tests := []struct {
		name  string
		event agent.Event
		want  string
	}{
		{"thinking", agent.Event{Type: agent.EventModelCall, Activity: agent.ActivityThinking}, agent.ActivityThinking},
		{"writing", agent.Event{Type: agent.EventText, Delta: "hi", Activity: agent.ActivityWriting}, agent.ActivityWriting},
		{"tool start", agent.Event{Type: agent.EventToolStart, Activity: "Running ls"}, "Running ls"},
		{"tool end", agent.Event{Type: agent.EventToolEnd, Activity: agent.ActivityWorking}, agent.ActivityWorking},
		{"memory curation", agent.Event{Type: agent.EventMemoryCurateStart, Activity: agent.ActivityCompacting}, agent.ActivityCompacting},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app := newTestApp()
			app.applyEvent(tt.event)
			if got := app.spinner.Message(); got != tt.want {
				t.Fatalf("message = %q; want %q", got, tt.want)
			}
		})
	}
}

func TestApplyEventKeepsActivityWithoutPhrase(t *testing.T) {
	app := newTestApp()
	app.applyEvent(agent.Event{Type: agent.EventText, Delta: "hi", Activity: agent.ActivityWriting})
	app.applyEvent(agent.Event{Type: agent.EventUsage})
	app.applyEvent(agent.Event{Type: agent.EventMemoryCurated})
	if got := app.spinner.Message(); got != agent.ActivityWriting {
		t.Fatalf("events without an activity must keep the phrase, got %q", got)
	}
}

func TestApplyEventMessageAddsUserBubble(t *testing.T) {
	app := newTestApp()
	message := pi.NewUserMessage("a follow-up")
	app.applyEvent(agent.Event{Type: agent.EventMessage, Message: &message, Queued: true})
	if app.transcript.Len() != 1 {
		t.Fatalf("transcript entries = %d, want 1", app.transcript.Len())
	}
	entry := app.transcript.Entry(0)
	if entry == nil || entry.Kind != EntryUser || entry.Text != "a follow-up" {
		t.Errorf("entry = %+v", entry)
	}
}

func TestApplyEventToolStartUsesAgentPhrase(t *testing.T) {
	app := newTestApp()
	call := agent.ToolEvent{Name: "bash", Args: map[string]any{"command": "go test ./..."}}
	app.applyEvent(agent.Event{Type: agent.EventToolStart, Tool: &call, Activity: agent.ActivityForTool(call)})
	if got := app.spinner.Message(); got != "Running go test ./..." {
		t.Fatalf("message = %q", got)
	}
}

func TestJumpHintLayout(t *testing.T) {
	app := &App{transcript: NewTranscript(nil)}
	line, x, w, shown := app.jumpHint(80)
	if !shown {
		t.Fatal("wide terminals must show the hint")
	}
	if x+w != 80 {
		t.Errorf("hint must be right-aligned: x=%d w=%d", x, w)
	}
	if got := lipgloss.Width(line); got != 80 {
		t.Errorf("line width = %d; want 80", got)
	}
	text := stripANSI(line)
	if !strings.Contains(text, "Jump to latest message") || !strings.Contains(text, "ctrl+end") {
		t.Errorf("hint text missing: %q", text)
	}
	if _, _, _, shown := app.jumpHint(10); shown {
		t.Error("narrow terminals must fall back to a plain separator")
	}
}

func TestJumpPillLayout(t *testing.T) {
	app := &App{transcript: NewTranscript(nil)}
	pill, x, w, shown := app.jumpPill(80)
	if !shown {
		t.Fatal("wide terminals must show the pill")
	}
	if x+w != 80 {
		t.Errorf("pill must be right-aligned: x=%d w=%d", x, w)
	}
	if got := lipgloss.Width(pill); got != w {
		t.Errorf("pill width = %d; want %d", got, w)
	}
	text := stripANSI(pill)
	if !strings.Contains(text, "Jump to latest message") || !strings.Contains(text, "ctrl+end") {
		t.Errorf("pill text missing: %q", text)
	}
	if _, _, _, shown := app.jumpPill(10); shown {
		t.Error("narrow terminals must hide the pill")
	}
}

func TestSeparatorEmbedsSpinner(t *testing.T) {
	now := time.Unix(0, 0)
	app := &App{
		transcript:    NewTranscript(nil),
		spinner:       render.NewSpinner("Reading"),
		running:       true,
		now:           func() time.Time { return now },
		runStart:      now.Add(-12 * time.Second),
		activityStart: now.Add(-12 * time.Second),
	}

	line, _, _, shown := app.separatorLine(80, false)
	if shown {
		t.Error("a followed transcript must not show the jump pill")
	}
	text := stripANSI(line)
	if !strings.Contains(text, "✳  Reading") || !strings.Contains(text, "(12s)") {
		t.Errorf("followed separator must embed the working line with elapsed: %q", text)
	}
	if got := lipgloss.Width(line); got != 80 {
		t.Errorf("separator width = %d; want 80", got)
	}

	line, x, w, shown := app.separatorLine(80, true)
	if !shown {
		t.Fatal("a detached transcript must show the pill next to the spinner")
	}
	if x+w != 80 {
		t.Errorf("pill must be right-aligned: x=%d w=%d", x, w)
	}
	text = stripANSI(line)
	if !strings.Contains(text, "✳  Reading") || !strings.Contains(text, "Jump to latest message") {
		t.Errorf("detached separator must keep both spinner and pill: %q", text)
	}
	if strings.Contains(text, "(12s)") {
		t.Errorf("the pill must take the elapsed slot: %q", text)
	}
	if got := lipgloss.Width(line); got != 80 {
		t.Errorf("separator width = %d; want 80", got)
	}

	// Too narrow for both: drop the pill and bring the elapsed time back.
	line, _, _, shown = app.separatorLine(50, true)
	if shown {
		t.Error("a narrow separator must drop the pill")
	}
	text = stripANSI(line)
	if !strings.Contains(text, "(12s)") || strings.Contains(text, "Jump to latest") {
		t.Errorf("narrow separator must fall back to the working line: %q", text)
	}
}

// workingApp returns an App whose clock the test moves, with the working line
// already active (Standards.md §9.1).
func workingApp(now *time.Time) *App {
	return &App{
		transcript:    NewTranscript(nil),
		spinner:       render.NewSpinner(agent.ActivityWorking),
		running:       true,
		now:           func() time.Time { return *now },
		activityStart: *now,
	}
}

func workingLine(t *testing.T, app *App) string {
	t.Helper()
	line, _, _, _ := app.separatorLine(80, false)
	return stripANSI(line)
}

func TestWorkingLineElapsedResetsPerActivity(t *testing.T) {
	now := time.Unix(0, 0)
	app := workingApp(&now)

	app.applyEvent(agent.Event{Type: agent.EventModelCall, Activity: agent.ActivityThinking, At: now})
	now = now.Add(10 * time.Second)
	if line := workingLine(t, app); !strings.Contains(line, "(10s)") {
		t.Fatalf("thinking phase = %q; want (10s)", line)
	}

	// Deltas inside a phase keep counting instead of restarting.
	app.applyEvent(agent.Event{Type: agent.EventReasoning, Delta: "hm", Activity: agent.ActivityThinking, At: now})
	now = now.Add(2 * time.Second)
	if line := workingLine(t, app); !strings.Contains(line, "(12s)") {
		t.Fatalf("a reasoning delta must not restart the phase: %q", line)
	}

	// A new phrase restarts the timer.
	app.applyEvent(agent.Event{Type: agent.EventText, Delta: "hi", Activity: agent.ActivityWriting, At: now})
	now = now.Add(3 * time.Second)
	if line := workingLine(t, app); !strings.Contains(line, "(3s)") || strings.Contains(line, "(15s)") {
		t.Fatalf("writing phase = %q; want (3s)", line)
	}

	app.applyEvent(agent.Event{Type: agent.EventToolStart, Activity: "Running go test ./...", At: now})
	now = now.Add(2 * time.Second)
	if line := workingLine(t, app); !strings.Contains(line, "(2s)") {
		t.Fatalf("tool phase = %q; want (2s)", line)
	}

	// The gap after a tool belongs to the next phase, which starts at zero.
	app.applyEvent(agent.Event{Type: agent.EventToolEnd, Activity: agent.ActivityWorking, At: now})
	if line := workingLine(t, app); strings.Contains(line, "(2s)") {
		t.Fatalf("a finished tool must not keep its time: %q", line)
	}
	now = now.Add(4 * time.Second)
	if line := workingLine(t, app); !strings.Contains(line, "(4s)") {
		t.Fatalf("working phase = %q; want (4s)", line)
	}
}

func TestWorkingLineResetsOnRepeatedToolStart(t *testing.T) {
	now := time.Unix(0, 0)
	app := workingApp(&now)
	tool := &agent.ToolEvent{Name: "bash", Args: map[string]any{"command": "ls"}}

	app.applyEvent(agent.Event{Type: agent.EventToolStart, Tool: tool, Activity: "Running ls", At: now})
	now = now.Add(5 * time.Second)
	if line := workingLine(t, app); !strings.Contains(line, "(5s)") {
		t.Fatalf("first run = %q; want (5s)", line)
	}

	// The same command again is a new execution although the phrase is equal.
	app.applyEvent(agent.Event{Type: agent.EventToolStart, Tool: tool, Activity: "Running ls", At: now})
	now = now.Add(time.Second)
	if line := workingLine(t, app); !strings.Contains(line, "(1s)") {
		t.Fatalf("second run = %q; want (1s)", line)
	}
}

func TestWorkingLineKeepsTimerAcrossQueuedFollowUp(t *testing.T) {
	now := time.Unix(0, 0)
	app := workingApp(&now)
	app.applyEvent(agent.Event{Type: agent.EventModelCall, Activity: agent.ActivityThinking, At: now})
	now = now.Add(8 * time.Second)

	message := pi.NewUserMessage("and another thing")
	app.applyEvent(agent.Event{Type: agent.EventMessage, Message: &message, Queued: true})
	now = now.Add(time.Second)
	if line := workingLine(t, app); !strings.Contains(line, "(9s)") {
		t.Fatalf("a queued follow-up must not restart the phase: %q", line)
	}
}

func TestActivityElapsedWithoutStart(t *testing.T) {
	app := &App{now: func() time.Time { return time.Unix(0, 0) }}
	if got := app.activityElapsed(); got != 0 {
		t.Errorf("activityElapsed() = %v; want 0", got)
	}
}

func TestJumpHintClickScrollsToBottom(t *testing.T) {
	app := &App{transcript: NewTranscript(nil)}
	app.transcript.SetSize(40, 4)
	for i := 0; i < 10; i++ {
		app.transcript.Add(&Entry{Kind: EntryNote, Text: fmt.Sprintf("entry %d", i)})
	}
	app.transcript.ScrollLines(-6)
	if app.transcript.Follow() {
		t.Fatal("scrolling up must stop following")
	}
	_, x, w, shown := app.jumpHint(80)
	if !shown {
		t.Fatal("hint must be visible")
	}
	app.hintRow, app.hintX, app.hintW, app.hintShown = 12, x, w, shown
	app.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: x + w/2, Y: 11})
	if app.transcript.Follow() {
		t.Fatal("a click outside the hint must not scroll")
	}
	app.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: x + w/2, Y: 12})
	if !app.transcript.Follow() {
		t.Fatal("clicking the hint must jump to the tail")
	}
}

func TestViewShowsJumpHintOnSeparatorRow(t *testing.T) {
	app := &App{transcript: NewTranscript(nil), editor: NewEditor(), width: 60, height: 12}
	app.editor.SetWidth(59)
	app.transcript.SetSize(60, 8)
	for i := 0; i < 30; i++ {
		app.transcript.Add(&Entry{Kind: EntryNote, Text: fmt.Sprintf("entry %d", i)})
	}
	app.transcript.ScrollLines(-6)
	app.View()
	if !app.hintShown {
		t.Fatal("scrolled-up view must show the jump hint")
	}
	if app.hintRow != 10 {
		t.Errorf("hint row = %d; want 10 (separator above the editor)", app.hintRow)
	}
	if app.transcript.Follow() {
		t.Fatal("precondition: the transcript must be scrolled up")
	}
	app.sel = selection{anchor: selPoint{line: 0}, focus: selPoint{line: 0, start: 5, end: 6}}
	app.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: app.hintX + app.hintW/2, Y: app.hintRow})
	if !app.transcript.Follow() {
		t.Fatal("clicking the rendered hint must jump to the tail")
	}
	if app.sel.active() {
		t.Error("clicking the hint must drop the selection")
	}
}

// newSelectionApp builds an App with a real viewport: width/height set through
// resize (like WindowSizeMsg) and one note per line so screen rows map to
// known absolute lines.
func newSelectionApp(t *testing.T, texts ...string) (*App, *stubHost) {
	t.Helper()
	host := &stubHost{}
	app := New(Options{Host: host, Meta: Meta{CopyOnSelect: true}, Theme: testTheme(t)})
	app.resize(40, 12)
	app.transcript = NewTranscript(app.theme) // drop the startup header
	for _, text := range texts {
		app.transcript.Add(&Entry{Kind: EntryNote, Text: text})
	}
	app.View()
	return app, host
}

func selectionLines(n int) []string {
	lines := make([]string, n)
	for i := range lines {
		lines[i] = fmt.Sprintf("line-%02d", i)
	}
	return lines
}

func TestMouseDragSelectsAndCopies(t *testing.T) {
	app, host := newSelectionApp(t, selectionLines(10)...)
	if _, first := app.transcript.VisibleLines(); first != 2 {
		t.Fatalf("precondition: first visible line = %d, want 2", first)
	}
	cached := app.transcript.Entry(2).cache[0]

	app.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: 0, Y: 0})
	app.Update(tea.MouseMotionMsg{Button: tea.MouseLeft, X: 8, Y: 0})
	_, cmd := app.Update(tea.MouseReleaseMsg{Button: tea.MouseLeft, X: 8, Y: 0})
	if cmd == nil {
		t.Fatal("releasing a drag must copy the selection")
	}
	msg, ok := cmd().(selectionCopyMsg)
	if !ok {
		t.Fatalf("copy command returned %T", msg)
	}
	if host.copied != "line-02" {
		t.Errorf("copied = %q; want %q", host.copied, "line-02")
	}
	app.Update(msg)
	if app.status.Notice != "copied 7 chars" {
		t.Errorf("notice = %q", app.status.Notice)
	}
	if !app.sel.active() {
		t.Error("selection must stay highlighted after copying")
	}
	if view := app.View().Content; !strings.Contains(view, selectionReverseOn) {
		t.Error("rendered view must contain the selection highlight")
	}
	if app.transcript.Entry(2).cache[0] != cached {
		t.Error("selection must not mutate the cached transcript line")
	}
}

func TestMouseDoubleClickSelectsWord(t *testing.T) {
	app, host := newSelectionApp(t, "hello world")
	clock := time.Unix(1700000000, 0)
	app.now = func() time.Time { return clock }

	app.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: 2, Y: 0})
	app.Update(tea.MouseReleaseMsg{Button: tea.MouseLeft, X: 2, Y: 0})
	app.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: 2, Y: 0})
	_, cmd := app.Update(tea.MouseReleaseMsg{Button: tea.MouseLeft, X: 2, Y: 0})
	if cmd == nil {
		t.Fatal("double-click must copy the word")
	}
	if msg, ok := cmd().(selectionCopyMsg); !ok {
		t.Fatalf("copy command returned %T", msg)
	}
	if host.copied != "hello" {
		t.Errorf("double-click copied = %q; want %q", host.copied, "hello")
	}
}

func TestMouseTripleClickSelectsLine(t *testing.T) {
	app, host := newSelectionApp(t, "hello world")
	clock := time.Unix(1700000000, 0)
	app.now = func() time.Time { return clock }

	for i := 0; i < 2; i++ {
		app.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: 2, Y: 0})
		app.Update(tea.MouseReleaseMsg{Button: tea.MouseLeft, X: 2, Y: 0})
	}
	app.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: 2, Y: 0})
	_, cmd := app.Update(tea.MouseReleaseMsg{Button: tea.MouseLeft, X: 2, Y: 0})
	if cmd == nil {
		t.Fatal("triple-click must copy the line")
	}
	if msg, ok := cmd().(selectionCopyMsg); !ok {
		t.Fatalf("copy command returned %T", msg)
	}
	if host.copied != "hello world" {
		t.Errorf("triple-click copied = %q; want the whole line", host.copied)
	}
}

func TestMouseSelectionDisabledInOverlay(t *testing.T) {
	app, host := newSelectionApp(t, "hello world")
	app.overlay = overlayHotkeys

	app.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: 0, Y: 0})
	app.Update(tea.MouseMotionMsg{Button: tea.MouseLeft, X: 5, Y: 0})
	_, cmd := app.Update(tea.MouseReleaseMsg{Button: tea.MouseLeft, X: 5, Y: 0})
	if cmd != nil || host.copied != "" {
		t.Errorf("overlay must block selection: copied=%q cmd=%v", host.copied, cmd)
	}
	if app.sel.active() {
		t.Error("overlay must not start a selection")
	}
}

func TestMouseSelectionEdgeAutoScroll(t *testing.T) {
	app, _ := newSelectionApp(t, selectionLines(20)...)
	app.transcript.ScrollLines(-4)
	start := app.transcript.startLine()

	app.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: 0, Y: 0})
	_, cmd := app.Update(tea.MouseMotionMsg{Button: tea.MouseLeft, X: 0, Y: 8})
	if cmd == nil {
		t.Fatal("dragging past the bottom edge must arm auto-scroll")
	}
	if app.sel.autoScroll != 1 {
		t.Fatalf("autoScroll = %d; want 1", app.sel.autoScroll)
	}

	_, tick := app.Update(selectionScrollTickMsg{gen: app.selScrollGen})
	if app.transcript.startLine() != start+1 {
		t.Errorf("start line = %d; want %d", app.transcript.startLine(), start+1)
	}
	visible, first := app.transcript.VisibleLines()
	wantFocus := first + len(visible) - 1
	if app.sel.focus.line != wantFocus {
		t.Errorf("focus line = %d; want %d", app.sel.focus.line, wantFocus)
	}
	if tick == nil {
		t.Error("a still-dragging edge selection must keep ticking")
	}
}

func TestSelectionCopyOnSelectDisabled(t *testing.T) {
	app, host := newSelectionApp(t, "reply text")
	app.copyOnSelect = false

	app.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: 0, Y: 0})
	app.Update(tea.MouseMotionMsg{Button: tea.MouseLeft, X: 7, Y: 0})
	_, cmd := app.Update(tea.MouseReleaseMsg{Button: tea.MouseLeft, X: 7, Y: 0})
	if cmd != nil || host.copied != "" {
		t.Errorf("copy-on-select off must not copy on release: %q %v", host.copied, cmd)
	}
	if !app.sel.active() {
		t.Fatal("selection must survive when copy-on-select is off")
	}

	_, cmd = app.Update(tea.KeyPressMsg{Code: 'x', Mod: tea.ModCtrl})
	if cmd == nil {
		t.Fatal("ctrl+x must copy the active selection")
	}
	if _, ok := cmd().(selectionCopyMsg); !ok {
		t.Fatalf("ctrl+x returned %T", cmd())
	}
	app.Update(cmd())
	if host.copied != "reply" {
		t.Errorf("ctrl+x copied = %q; want %q", host.copied, "reply")
	}

	app.sel = selection{}
	app.lastAssistant = "last reply"
	_, cmd = app.Update(tea.KeyPressMsg{Code: 'x', Mod: tea.ModCtrl})
	if cmd == nil {
		t.Fatal("ctrl+x without a selection must copy the last reply")
	}
	if _, ok := cmd().(copyDoneMsg); !ok {
		t.Fatalf("ctrl+x fallback returned %T", cmd())
	}
	app.Update(cmd())
	if host.copied != "last reply" {
		t.Errorf("fallback copied = %q", host.copied)
	}
}

func TestSelectionEscClears(t *testing.T) {
	app, _ := newSelectionApp(t, "hello world")
	app.copyOnSelect = false
	app.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: 0, Y: 0})
	app.Update(tea.MouseMotionMsg{Button: tea.MouseLeft, X: 5, Y: 0})
	app.Update(tea.MouseReleaseMsg{Button: tea.MouseLeft, X: 5, Y: 0})
	if !app.sel.active() {
		t.Fatal("precondition: drag must select text")
	}
	app.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if app.sel.active() {
		t.Error("esc must clear the selection")
	}
}

func TestSelectionCopyNotice(t *testing.T) {
	app, _ := newSelectionApp(t)
	_, cmd := app.Update(selectionCopyMsg{chars: 12})
	if app.status.Notice != "copied 12 chars" {
		t.Errorf("notice = %q", app.status.Notice)
	}
	if cmd == nil {
		t.Fatal("a copy notice must schedule its expiry")
	}
	app.Update(copyNoticeClearMsg{gen: app.copyNoticeGen - 1})
	if app.status.Notice == "" {
		t.Error("a stale notice tick must not clear the new notice")
	}
	app.Update(copyNoticeClearMsg{gen: app.copyNoticeGen})
	if app.status.Notice != "" {
		t.Errorf("notice = %q; want cleared", app.status.Notice)
	}
}

func TestSelectionCopyError(t *testing.T) {
	app, _ := newSelectionApp(t)
	before := app.transcript.Len()
	_, cmd := app.Update(selectionCopyMsg{err: errors.New("boom")})
	if cmd != nil {
		t.Error("a failed copy must not schedule a notice")
	}
	if app.transcript.Len() != before+1 {
		t.Fatalf("transcript entries = %d; want %d", app.transcript.Len(), before+1)
	}
	entry := app.transcript.Entry(app.transcript.Len() - 1)
	if entry == nil || !strings.Contains(entry.Text, "copy failed") {
		t.Errorf("missing failure note: %+v", entry)
	}
}

// newBlockApp builds an App from real transcript entries with a viewport tall
// enough to keep every rendered line visible, so screen rows map directly to
// transcript lines in the click tests.
func newBlockApp(t *testing.T, entries ...*Entry) (*App, *stubHost) {
	t.Helper()
	host := &stubHost{}
	app := New(Options{Host: host, Meta: Meta{CopyOnSelect: true}, Theme: testTheme(t)})
	app.resize(60, 20)
	app.transcript = NewTranscript(app.theme) // drop the startup header
	for _, entry := range entries {
		app.transcript.Add(entry)
	}
	app.View()
	return app, host
}

// clickAt presses and releases the left button without moving, the way a
// single click reaches mouseReleaseSelection.
func clickAt(app *App, x, y int) tea.Cmd {
	app.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: x, Y: y})
	_, cmd := app.Update(tea.MouseReleaseMsg{Button: tea.MouseLeft, X: x, Y: y})
	return cmd
}

func TestClickToolToggles(t *testing.T) {
	app, host := newBlockApp(t, &Entry{Kind: EntryTool, Tool: render.ToolCall{Command: "ls", Output: "1\n2\n3\n4\n5\n6"}})
	if app.transcript.Expanded(0) {
		t.Fatal("precondition: tool calls start collapsed")
	}

	if cmd := clickAt(app, 0, 0); cmd != nil {
		t.Fatalf("toggling must not copy, got %v", cmd)
	}
	if !app.transcript.Expanded(0) {
		t.Error("clicking a collapsed tool block must expand it")
	}
	if app.sel.active() {
		t.Error("a toggle click must not leave a selection")
	}

	if cmd := clickAt(app, 4, 2); cmd != nil {
		t.Fatalf("second toggle must not copy, got %v", cmd)
	}
	if app.transcript.Expanded(0) {
		t.Error("clicking inside an expanded tool block must collapse it")
	}
	if host.copied != "" {
		t.Errorf("copied = %q; want nothing", host.copied)
	}
}

func TestClickThinkingToggles(t *testing.T) {
	app, _ := newBlockApp(t, &Entry{Kind: EntryThinking, Text: "why"})
	if app.transcript.Expanded(0) {
		t.Fatal("precondition: thinking starts collapsed")
	}
	if cmd := clickAt(app, 2, 0); cmd != nil {
		t.Fatalf("toggling must not copy, got %v", cmd)
	}
	if !app.transcript.Expanded(0) {
		t.Error("clicking a collapsed thinking block must expand it")
	}
	if cmd := clickAt(app, 2, 1); cmd != nil {
		t.Fatalf("second toggle must not copy, got %v", cmd)
	}
	if app.transcript.Expanded(0) {
		t.Error("clicking the expanded reasoning must collapse it")
	}
	if app.sel.active() {
		t.Error("thinking toggles must not leave a selection")
	}
}

func TestClickHiddenThinkingIgnored(t *testing.T) {
	app, host := newBlockApp(t, &Entry{Kind: EntryThinking, Text: "why"})
	app.meta.HideThinking = true
	app.transcript.SetHideThinking(true)
	if !strings.Contains(stripANSI(app.View().Content), "Thinking") {
		t.Fatal("precondition: the hidden hint line must render")
	}

	if cmd := clickAt(app, 2, 0); cmd != nil {
		t.Fatalf("an ignored click must not copy, got %v", cmd)
	}
	if app.transcript.Expanded(0) {
		t.Error("hideThinkingBlock must make thinking clicks inert")
	}
	if app.transcript.Entry(0).expanded != nil {
		t.Error("an ignored click must not record a per-entry override")
	}
	if host.copied != "" {
		t.Errorf("copied = %q; want nothing", host.copied)
	}
}

func TestFoldableDoubleClickTogglesNotSelects(t *testing.T) {
	app, host := newBlockApp(t, &Entry{Kind: EntryTool, Tool: render.ToolCall{Command: "ls", Output: "1\n2\n3\n4\n5\n6"}})
	clock := time.Unix(1700000000, 0)
	app.now = func() time.Time { return clock }

	clickAt(app, 0, 0)
	if !app.transcript.Expanded(0) {
		t.Fatal("the first click must expand the block")
	}
	if cmd := clickAt(app, 0, 0); cmd != nil {
		t.Fatalf("a double-click on a foldable block must not copy, got %v", cmd)
	}
	if app.transcript.Expanded(0) {
		t.Error("the second click must toggle the block back, not select a word")
	}
	if app.sel.active() {
		t.Error("a double-click on a foldable block must not leave a selection")
	}
	if host.copied != "" {
		t.Errorf("copied = %q; want nothing", host.copied)
	}
}

func TestDragInFoldableStillCopies(t *testing.T) {
	app, host := newBlockApp(t, &Entry{Kind: EntryTool, Tool: render.ToolCall{Command: "ls", Output: "1\n2\n3\n4\n5\n6"}})
	app.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: 0, Y: 0})
	app.Update(tea.MouseMotionMsg{Button: tea.MouseLeft, X: 4, Y: 1})
	_, cmd := app.Update(tea.MouseReleaseMsg{Button: tea.MouseLeft, X: 4, Y: 1})
	if cmd == nil {
		t.Fatal("dragging inside a foldable block must still copy")
	}
	if _, ok := cmd().(selectionCopyMsg); !ok {
		t.Fatalf("copy command returned %T", cmd())
	}
	if app.transcript.Expanded(0) {
		t.Error("a drag must not toggle the block")
	}
	if host.copied == "" {
		t.Error("a drag inside a foldable block must copy the selected text")
	}
}

func TestApplyEventToolStartMCP(t *testing.T) {
	app := newTestApp()
	call := agent.ToolEvent{Name: "fake_echo", Args: map[string]any{"text": "hi", "n": 2}}
	app.applyEvent(agent.Event{Type: agent.EventToolStart, Tool: &call, Activity: agent.ActivityForTool(call)})
	entry := app.transcript.Entry(app.transcript.Len() - 1)
	if entry == nil || entry.Kind != EntryTool {
		t.Fatalf("entry = %+v", entry)
	}
	if entry.Tool.Name != "fake_echo" {
		t.Errorf("name = %q", entry.Tool.Name)
	}
	if entry.Tool.Args != `{"n":2,"text":"hi"}` {
		t.Errorf("args = %q", entry.Tool.Args)
	}
	if entry.Tool.Command != "" {
		t.Errorf("MCP tool must not carry a bash command: %q", entry.Tool.Command)
	}
	if got := app.spinner.Message(); got != "fake_echo" {
		t.Errorf("activity = %q", got)
	}
}

func TestHistoryEntriesMCPTool(t *testing.T) {
	assistant := pi.NewAssistantMessage(pi.NewToolCallBlock("call_1", "fake_echo", map[string]any{"text": "hi"}))
	result := pi.NewToolResultMessage("call_1", "fake_echo", "echo: hi", false)
	entries := historyEntries([]pi.Message{assistant, result})
	if len(entries) != 1 || entries[0].Kind != EntryTool {
		t.Fatalf("entries = %+v", entries)
	}
	if entries[0].Tool.Name != "fake_echo" || entries[0].Tool.Args != `{"text":"hi"}` {
		t.Errorf("tool = %+v", entries[0].Tool)
	}
	if entries[0].Tool.Output != "echo: hi" {
		t.Errorf("output = %q", entries[0].Tool.Output)
	}
}

func TestToolCountsForSummary(t *testing.T) {
	app := newTestApp()
	app.applyEvent(agent.Event{Type: agent.EventToolStart, Tool: &agent.ToolEvent{
		Name: "bash", Args: map[string]any{"command": "ls"},
	}})
	app.applyEvent(agent.Event{Type: agent.EventToolStart, Tool: &agent.ToolEvent{
		Name: "fake_echo", Args: map[string]any{"text": "hi"},
	}})
	app.applyEvent(agent.Event{Type: agent.EventToolStart, Tool: &agent.ToolEvent{Name: "fake_fail"}})
	if app.bashCalls != 1 || app.toolCalls != 2 {
		t.Errorf("counts = %d bash, %d tools; want 1, 2", app.bashCalls, app.toolCalls)
	}
}

func TestToolCallFromEventCarriesDisplay(t *testing.T) {
	call := toolCallFromEvent(&agent.ToolEvent{
		Name:    "ask_user_question",
		Args:    map[string]any{"questions": []any{}},
		Display: &tool.Display{Title: "Ask · Library", Lines: []string{"✓ Beta"}},
	})
	if call.DisplayTitle != "Ask · Library" {
		t.Fatalf("title = %q", call.DisplayTitle)
	}
	if len(call.DisplayLines) != 1 || call.DisplayLines[0] != "✓ Beta" {
		t.Fatalf("lines = %v", call.DisplayLines)
	}
	// Without a display the default header data stays in place.
	plain := toolCallFromEvent(&agent.ToolEvent{Name: "mcp_tool", Args: map[string]any{"a": 1}})
	if plain.DisplayTitle != "" || plain.Args != `{"a":1}` {
		t.Fatalf("plain = %+v", plain)
	}
}

func TestApplyToolEventUsesDisplay(t *testing.T) {
	app := newTestApp()
	app.applyEvent(agent.Event{Type: agent.EventToolStart, Tool: &agent.ToolEvent{
		Name:    "ask_user_question",
		Args:    map[string]any{"questions": []any{}},
		Display: &tool.Display{Title: "Ask", Lines: []string{"pending"}},
	}})
	app.applyEvent(agent.Event{Type: agent.EventToolEnd, Tool: &agent.ToolEvent{
		Name:    "ask_user_question",
		Args:    map[string]any{"questions": []any{}},
		Result:  "User has answered your questions: ...",
		Display: &tool.Display{Title: "✓ Beta", Lines: []string{"Which library?"}},
	}})
	index := app.lastToolIndex()
	if index < 0 {
		t.Fatal("no tool entry")
	}
	entry := app.transcript.Entry(index)
	if entry.Tool.DisplayTitle != "✓ Beta" || len(entry.Tool.DisplayLines) != 1 {
		t.Fatalf("tool entry = %+v", entry.Tool)
	}
}

func TestApplyEventToolOutputStreamsIntoLastTool(t *testing.T) {
	app := newTestApp()
	start := &agent.ToolEvent{Name: "bash", Args: map[string]any{"command": "seq 1 9"}}
	app.applyEvent(agent.Event{Type: agent.EventToolStart, Tool: start})
	app.applyEvent(agent.Event{Type: agent.EventToolOutput, Delta: "1\n",
		Tool: &agent.ToolEvent{Name: "bash"}})
	app.applyEvent(agent.Event{Type: agent.EventToolOutput, Delta: "2\n",
		Tool: &agent.ToolEvent{Name: "bash"}})
	entry := app.transcript.Entry(app.lastToolIndex())
	if entry == nil || entry.Tool.Output != "1\n2\n" {
		t.Fatalf("streamed output = %+v", entry)
	}
	end := &agent.ToolEvent{Name: "bash", Args: start.Args, Result: "1\n2\n3\n", ExitCode: 0}
	app.applyEvent(agent.Event{Type: agent.EventToolEnd, Tool: end})
	entry = app.transcript.Entry(app.lastToolIndex())
	if entry == nil || entry.Tool.Output != "1\n2\n3\n" {
		t.Fatalf("tool_end must replace the preview: %+v", entry)
	}
}

func TestApplyEventToolOutputWithoutToolEntry(t *testing.T) {
	app := newTestApp()
	app.applyEvent(agent.Event{Type: agent.EventToolOutput, Delta: "orphan",
		Tool: &agent.ToolEvent{Name: "bash"}})
	if app.transcript.Len() != 0 {
		t.Fatalf("transcript entries = %d; want 0", app.transcript.Len())
	}
}
