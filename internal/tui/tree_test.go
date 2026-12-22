package tui

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/geekjam/ezpi/internal/agent"
	"github.com/geekjam/ezpi/internal/pi"
	"github.com/geekjam/ezpi/internal/provider"
)

// stubRunner implements Runner with canned tree data so /tree behaviour is
// testable without an agent, a provider, or disk IO.
type stubRunner struct {
	mu        sync.Mutex
	runPrompt string
	runImages []agent.Image
	ran       chan struct{}

	data      agent.TreeData
	navigated []string
	curated   []bool
	labelIDs  []string
	labelText []string
	navErr    error
	navResult agent.NavigateResult
	history   []pi.Message
}

func (r *stubRunner) Run(ctx context.Context, prompt string) (*agent.ResultEvent, error) {
	return &agent.ResultEvent{}, nil
}
func (r *stubRunner) RunWithImages(ctx context.Context, prompt string, images []agent.Image) (*agent.ResultEvent, error) {
	r.mu.Lock()
	r.runPrompt = prompt
	r.runImages = images
	r.mu.Unlock()
	if r.ran != nil {
		select {
		case r.ran <- struct{}{}:
		default:
		}
	}
	return &agent.ResultEvent{}, nil
}

// lastRun returns the prompt and images of the most recent RunWithImages.
func (r *stubRunner) lastRun() (string, []agent.Image) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.runPrompt, r.runImages
}
func (r *stubRunner) SetOnEvent(func(agent.Event))          {}
func (r *stubRunner) Usage() pi.Usage                       { return pi.Usage{} }
func (r *stubRunner) Cost() (float64, bool)                 { return 0, false }
func (r *stubRunner) Turn() int                             { return 0 }
func (r *stubRunner) ContextWindow() int                    { return 0 }
func (r *stubRunner) ModelLabel() string                    { return "fake/model" }
func (r *stubRunner) ModelID() string                       { return "model" }
func (r *stubRunner) ThinkingLevel() provider.ThinkingLevel { return provider.ThinkingOff }
func (r *stubRunner) Session() agent.SessionInfo            { return agent.SessionInfo{ID: "s1"} }
func (r *stubRunner) Queue() *agent.Queue                   { return agent.NewQueue() }
func (r *stubRunner) SetSessionName(name string) error      { return nil }
func (r *stubRunner) Close() error                          { return nil }
func (r *stubRunner) DisplayHistory() []pi.Message          { return r.history }
func (r *stubRunner) Tree() agent.TreeData                  { return r.data }
func (r *stubRunner) SetLabel(targetID, label string) error {
	r.labelIDs = append(r.labelIDs, targetID)
	r.labelText = append(r.labelText, label)
	return nil
}
func (r *stubRunner) NavigateTree(ctx context.Context, targetID string, curate bool) (agent.NavigateResult, error) {
	r.navigated = append(r.navigated, targetID)
	r.curated = append(r.curated, curate)
	if r.navErr != nil {
		return agent.NavigateResult{}, r.navErr
	}
	return r.navResult, nil
}

// treeRunnerData builds a two-turn tree: user1 -> assistant1 -> user2 -> assistant2.
func treeRunnerData(leaf string) agent.TreeData {
	mk := func(id, parent, role, text string) *pi.Entry {
		var message pi.Message
		if role == pi.RoleUser {
			message = pi.NewUserMessage(text)
		} else {
			message = pi.NewAssistantMessage(pi.NewTextBlock(text))
			message.StopReason = pi.StopReasonStop
		}
		entry := pi.NewMessageEntry(message)
		entry.ID = id
		if parent != "" {
			p := parent
			entry.ParentID = &p
		}
		return entry
	}
	return agent.TreeData{
		Entries: []*pi.Entry{
			mk("a1", "", pi.RoleUser, "first question"),
			mk("a2", "a1", pi.RoleAssistant, "first answer"),
			mk("a3", "a2", pi.RoleUser, "second question"),
			mk("a4", "a3", pi.RoleAssistant, "second answer"),
		},
		LeafID: leaf,
		Labels: map[string]string{},
	}
}

func newTreeApp(t *testing.T, data agent.TreeData, filter string) (*App, *stubRunner) {
	t.Helper()
	runner := &stubRunner{data: data}
	app := New(Options{
		Host:  &stubHost{},
		Theme: testTheme(t),
		Meta:  Meta{Provider: "fake", Model: "model", Thinking: "off", TreeFilterMode: filter},
	})
	app.runner = runner
	app.width, app.height = 100, 30
	return app, runner
}

func TestTreeCommandOpensOverlay(t *testing.T) {
	app, _ := newTreeApp(t, treeRunnerData("a4"), "default")
	app.executeCommand("tree", "")
	if app.overlay != overlayTree {
		t.Fatalf("overlay = %v, want overlayTree", app.overlay)
	}
	if app.tree == nil {
		t.Fatal("no tree built")
	}
	selected, ok := app.tree.Selected()
	if !ok || selected.ID != "a4" {
		t.Errorf("initial selection = %+v, want the current leaf", selected)
	}
}

func TestTreeRefusesWhileRunning(t *testing.T) {
	app, _ := newTreeApp(t, treeRunnerData("a4"), "default")
	app.running = true
	app.executeCommand("tree", "")
	if app.overlay == overlayTree {
		t.Fatal("the tree must not open during a run")
	}
	last := app.transcript.Entry(app.transcript.Len() - 1)
	if last == nil || !strings.Contains(last.Text, "wait for the current response to finish") {
		t.Errorf("note = %+v", last)
	}
}

func TestTreeEnterAsksThenNavigates(t *testing.T) {
	app, runner := newTreeApp(t, treeRunnerData("a4"), "default")
	app.executeCommand("tree", "")
	for i := 0; i < 3; i++ {
		app.handleKey(tea.KeyPressMsg{Code: tea.KeyUp})
	}
	selected, _ := app.tree.Selected()
	if selected.ID != "a1" {
		t.Fatalf("selection = %s, want a1", selected.ID)
	}
	if cmd := app.handleKey(tea.KeyPressMsg{Code: tea.KeyEnter}); cmd != nil {
		t.Fatal("enter must only ask, not navigate")
	}
	if app.overlay != overlayTreeSummary {
		t.Fatalf("overlay = %v, want the summary question", app.overlay)
	}
	if app.treeSummary == nil {
		t.Fatal("no question list")
	}
	item, _ := app.treeSummary.Selected()
	if item.ID != "none" || !strings.Contains(item.Label, "No summary") {
		t.Errorf("first option = %+v", item)
	}
	runner.navResult = agent.NavigateResult{EditorText: "first question"}
	runner.history = []pi.Message{
		pi.NewUserMessage("first question"),
		pi.NewAssistantMessage(pi.NewTextBlock("first answer")),
	}
	cmd := app.handleKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("confirming must start the navigation")
	}
	msg, ok := cmd().(treeNavigateMsg)
	if !ok {
		t.Fatalf("command returned %T", msg)
	}
	if len(runner.navigated) != 1 || runner.navigated[0] != "a1" || runner.curated[0] {
		t.Errorf("navigated = %v curated = %v", runner.navigated, runner.curated)
	}
	app.Update(msg)
	if app.overlay != overlayNone {
		t.Errorf("overlay after navigation = %v", app.overlay)
	}
	if got := app.editor.Text(); got != "first question" {
		t.Errorf("editor = %q, want the selected user text", got)
	}
	var rebuilt []string
	for i := 0; i < app.transcript.Len(); i++ {
		if entry := app.transcript.Entry(i); entry != nil {
			rebuilt = append(rebuilt, entry.Text)
		}
	}
	joined := strings.Join(rebuilt, "\n")
	if !strings.Contains(joined, "first question") || !strings.Contains(joined, "first answer") {
		t.Errorf("transcript = %v", rebuilt)
	}
	if strings.Contains(joined, "second question") {
		t.Errorf("abandoned branch survived the rebuild: %v", rebuilt)
	}
	last := app.transcript.Entry(app.transcript.Len() - 1)
	if last == nil || !strings.Contains(last.Text, "moved to selected point") {
		t.Errorf("note = %+v", last)
	}
}

func TestTreeKeepsExistingDraftOnNavigate(t *testing.T) {
	app, runner := newTreeApp(t, treeRunnerData("a4"), "default")
	app.editor.SetText("my draft")
	app.executeCommand("tree", "")
	app.handleKey(tea.KeyPressMsg{Code: tea.KeyUp})
	app.handleKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	runner.navResult = agent.NavigateResult{EditorText: "first question"}
	cmd := app.handleKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	app.Update(cmd())
	if got := app.editor.Text(); got != "my draft" {
		t.Errorf("editor = %q, a draft must not be overwritten", got)
	}
}

func TestTreeSummaryEscReturnsToTree(t *testing.T) {
	app, _ := newTreeApp(t, treeRunnerData("a4"), "default")
	app.executeCommand("tree", "")
	app.handleKey(tea.KeyPressMsg{Code: tea.KeyUp})
	selected, _ := app.tree.Selected()
	app.handleKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	if app.overlay != overlayTreeSummary {
		t.Fatalf("overlay = %v", app.overlay)
	}
	app.handleKey(tea.KeyPressMsg{Code: tea.KeyEscape})
	if app.overlay != overlayTree {
		t.Fatalf("esc must return to the tree, overlay = %v", app.overlay)
	}
	after, ok := app.tree.Selected()
	if !ok || after.ID != selected.ID {
		t.Errorf("selection = %+v, want it kept", after)
	}
}

func TestTreeCurateSecondOption(t *testing.T) {
	app, runner := newTreeApp(t, treeRunnerData("a4"), "default")
	app.executeCommand("tree", "")
	app.handleKey(tea.KeyPressMsg{Code: tea.KeyUp})
	app.handleKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	app.handleKey(tea.KeyPressMsg{Code: tea.KeyDown})
	item, _ := app.treeSummary.Selected()
	if item.ID != "curate" {
		t.Fatalf("second option = %+v", item)
	}
	runner.navResult = agent.NavigateResult{
		Curated: true, Page: "/tmp/memory/first-branch.md", Pointer: "[memory] branch",
	}
	cmd := app.handleKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("curate must start the navigation")
	}
	msg := cmd().(treeNavigateMsg)
	if len(runner.curated) != 1 || !runner.curated[0] {
		t.Errorf("curated = %v", runner.curated)
	}
	app.Update(msg)
	found := false
	for i := 0; i < app.transcript.Len(); i++ {
		entry := app.transcript.Entry(i)
		if entry != nil && strings.Contains(entry.Text, "curated the branch into first-branch.md") {
			found = true
		}
	}
	if !found {
		t.Error("curation note missing")
	}
}

func TestTreeNavigationFailureKeepsOverlay(t *testing.T) {
	app, runner := newTreeApp(t, treeRunnerData("a4"), "default")
	app.executeCommand("tree", "")
	app.handleKey(tea.KeyPressMsg{Code: tea.KeyUp})
	app.handleKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	runner.navErr = errors.New("curation unavailable")
	cmd := app.handleKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	app.Update(cmd())
	if app.overlay != overlayTree {
		t.Errorf("a failed navigation must keep the tree open, overlay = %v", app.overlay)
	}
	last := app.transcript.Entry(app.transcript.Len() - 1)
	if last == nil || !strings.Contains(last.Text, "navigate failed") {
		t.Errorf("note = %+v", last)
	}
}

func TestTreeNavigationAlreadyThere(t *testing.T) {
	app, _ := newTreeApp(t, treeRunnerData("a1"), "default")
	app.executeCommand("tree", "")
	if cmd := app.handleKey(tea.KeyPressMsg{Code: tea.KeyEnter}); cmd != nil {
		t.Fatal("selecting the current point must not navigate")
	}
	if app.overlay != overlayTree {
		t.Errorf("overlay = %v", app.overlay)
	}
	last := app.transcript.Entry(app.transcript.Len() - 1)
	if last == nil || !strings.Contains(last.Text, "already at this point") {
		t.Errorf("note = %+v", last)
	}
}

func TestTreeFilterKeysChangeView(t *testing.T) {
	app, _ := newTreeApp(t, treeRunnerData("a4"), "default")
	app.executeCommand("tree", "")
	if app.tree.Filter() != "default" {
		t.Fatalf("initial filter = %q", app.tree.Filter())
	}
	app.handleKey(tea.KeyPressMsg{Code: 'o', Mod: tea.ModCtrl})
	if app.tree.Filter() != "no-tools" {
		t.Errorf("ctrl+o filter = %q", app.tree.Filter())
	}
	app.handleKey(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	if app.tree.Filter() != "user-only" {
		t.Errorf("ctrl+u filter = %q", app.tree.Filter())
	}
	app.handleKey(tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl})
	if app.tree.Filter() != "default" {
		t.Errorf("ctrl+d filter = %q", app.tree.Filter())
	}
}

func TestTreeSearchTypingAndEscape(t *testing.T) {
	app, _ := newTreeApp(t, treeRunnerData("a4"), "default")
	app.executeCommand("tree", "")
	for _, r := range "sec" {
		app.handleKey(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	if app.tree.Search() != "sec" {
		t.Fatalf("search = %q", app.tree.Search())
	}
	app.handleKey(tea.KeyPressMsg{Code: tea.KeyBackspace})
	if app.tree.Search() != "se" {
		t.Fatalf("backspace must drop one search character, got %q", app.tree.Search())
	}
	app.handleKey(tea.KeyPressMsg{Code: tea.KeyEscape})
	if app.overlay != overlayTree {
		t.Fatal("esc must clear the search before closing")
	}
	if app.tree.Search() != "" {
		t.Errorf("search = %q", app.tree.Search())
	}
	app.handleKey(tea.KeyPressMsg{Code: tea.KeyEscape})
	if app.overlay != overlayNone {
		t.Errorf("second esc must close, overlay = %v", app.overlay)
	}
}

func TestTreeLabelEditWritesThroughRunner(t *testing.T) {
	app, runner := newTreeApp(t, treeRunnerData("a4"), "default")
	app.executeCommand("tree", "")
	selected, _ := app.tree.Selected()
	app.handleKey(tea.KeyPressMsg{Code: 'l', Mod: tea.ModShift})
	if app.tree == nil || !app.tree.Renaming() {
		t.Fatal("shift+l must open the label input")
	}
	for _, r := range "keep" {
		app.handleKey(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	cmd := app.handleKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("confirming the label must write it")
	}
	msg, ok := cmd().(treeLabelMsg)
	if !ok {
		t.Fatalf("command returned %T", msg)
	}
	if len(runner.labelIDs) != 1 || runner.labelIDs[0] != selected.ID || runner.labelText[0] != "keep" {
		t.Errorf("labels = %v %v", runner.labelIDs, runner.labelText)
	}
	app.Update(msg)
	last := app.transcript.Entry(app.transcript.Len() - 1)
	if last == nil || !strings.Contains(last.Text, "labeled keep") {
		t.Errorf("note = %+v", last)
	}
}

func TestTreeUsesConfiguredFilter(t *testing.T) {
	app, _ := newTreeApp(t, treeRunnerData("a4"), "user-only")
	app.executeCommand("tree", "")
	if app.tree.Filter() != "user-only" {
		t.Errorf("filter = %q, want the treeFilterMode setting", app.tree.Filter())
	}
}

func TestTreeLabeledOnlyFilterShowsLabels(t *testing.T) {
	data := treeRunnerData("a4")
	data.Labels = map[string]string{"a1": "start"}
	app, _ := newTreeApp(t, data, "labeled-only")
	app.executeCommand("tree", "")
	selected, ok := app.tree.Selected()
	if !ok || selected.ID != "a1" {
		t.Fatalf("selection = %+v, want the only labeled entry", selected)
	}
	text := stripANSI(strings.Join(app.overlayLines(100, 20), "\n"))
	if !strings.Contains(text, "[start]") || !strings.Contains(text, "user: first question") {
		t.Errorf("labeled row missing:\n%s", text)
	}
	if strings.Contains(text, "second answer") {
		t.Errorf("labelled-only still shows unlabeled rows:\n%s", text)
	}
}
