package tui

import (
	"context"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/geekjam/ezpi/internal/keymap"
)

func TestComponentsBridgeMountsAndCloses(t *testing.T) {
	components := NewComponents()
	spec := ComponentSpec{
		Title:     "Ask",
		Attention: true,
		Render: func(width, height int) ([]string, error) {
			return []string{"rendered"}, nil
		},
		OnKey: func(key string) (bool, error) {
			return key == "enter", nil
		},
	}
	result := make(chan error, 1)
	go func() {
		result <- components.Run(context.Background(), spec)
	}()
	req := <-components.requests

	app := newTestApp()
	app.width, app.height = 60, 20
	app.keys = keymap.New(keymap.Defaults(""), nil)
	app.mountComponent(req)
	_ = req.Spec.Attention
	if app.overlay != overlayComponent {
		t.Fatalf("overlay = %v", app.overlay)
	}
	if len(app.component.lines) != 1 || app.component.lines[0] != "rendered" {
		t.Fatalf("lines = %v", app.component.lines)
	}
	if cmd := app.handleComponentKey(tea.KeyPressMsg{Code: 'a', Text: "a"}); cmd != nil {
		t.Fatalf("unexpected command for a consumed key")
	}
	if app.overlay != overlayComponent {
		t.Fatalf("overlay closed on a consumed key")
	}
	app.handleComponentKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	if app.overlay != overlayNone {
		t.Fatalf("overlay stayed open after close")
	}
	if err := <-result; err != nil {
		t.Fatalf("Run: %v", err)
	}
}

func TestComponentsBridgeCancel(t *testing.T) {
	components := NewComponents()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- components.Run(ctx, ComponentSpec{Render: func(int, int) ([]string, error) { return nil, nil }})
	}()
	req := <-components.requests
	cancel()
	if err := <-done; err == nil {
		t.Fatal("expected the context error")
	}
	if !req.finished() {
		t.Fatal("request was not marked finished")
	}
}

func TestComponentsRunWithoutBridge(t *testing.T) {
	var components *Components
	if err := components.Run(context.Background(), ComponentSpec{}); err == nil {
		t.Fatal("expected an error")
	}
}

func TestComponentOverlayClipsAndHints(t *testing.T) {
	lines := []string{"one", "two", "three", "four", "five"}
	overlay := &componentOverlay{
		req: &ComponentRequest{Spec: ComponentSpec{
			Render: func(int, int) ([]string, error) { return lines, nil },
		}},
	}
	got := overlay.render(testTheme(t), 40, 3)
	if len(got) != 3 {
		t.Fatalf("lines = %v", got)
	}
	if !strings.Contains(got[2], "3 more lines") {
		t.Fatalf("missing scroll hint: %v", got)
	}
}

func TestComponentOverlayClampsWideLines(t *testing.T) {
	overlay := &componentOverlay{
		req: &ComponentRequest{Spec: ComponentSpec{
			Render: func(int, int) ([]string, error) { return []string{strings.Repeat("x", 100)}, nil },
		}},
	}
	got := overlay.render(testTheme(t), 10, 4)
	if width := visibleWidth(got[0]); width > 10 {
		t.Fatalf("line %q is %d cells wide", got[0], width)
	}
}

func TestComponentOverlayPaste(t *testing.T) {
	var pasted string
	overlay := &componentOverlay{
		req: &ComponentRequest{Spec: ComponentSpec{
			OnPaste: func(text string) (bool, error) {
				pasted = text
				return false, nil
			},
		}},
	}
	if overlay.paste("hello") {
		t.Fatal("paste reported close")
	}
	if pasted != "hello" {
		t.Fatalf("pasted = %q", pasted)
	}
}

func TestComponentRenderErrorShowsHint(t *testing.T) {
	overlay := &componentOverlay{
		req: &ComponentRequest{Spec: ComponentSpec{
			Render: func(int, int) ([]string, error) { return nil, context.DeadlineExceeded },
		}},
	}
	got := overlay.render(testTheme(t), 40, 4)
	if len(got) != 1 || !strings.Contains(got[0], "component error") {
		t.Fatalf("lines = %v", got)
	}
}

func TestComponentAreaLeavesRoomForChrome(t *testing.T) {
	app := newTestApp()
	app.height = 20
	app.showStatus = true
	if got := app.componentArea(); got != 20-statusLines-1 {
		t.Fatalf("area = %d", got)
	}
	// A docked component always leaves transcript rows visible above it.
	if got, want := componentBlockBudget(app.componentArea()), 20-statusLines-1-dockedTranscriptRows; got != want {
		t.Fatalf("budget = %d, want %d", got, want)
	}
}

// TestComponentKeyUpdatesOverlay drives keys through App.Update, the path the
// terminal takes. A component that changes its state must show the new frame
// without any other event: forgetting the re-render leaves the dialog frozen
// while its state advances.
func TestComponentKeyUpdatesOverlay(t *testing.T) {
	focus := 0
	components := NewComponents()
	done := make(chan error, 1)
	go func() {
		done <- components.Run(context.Background(), ComponentSpec{
			Render: func(int, int) ([]string, error) {
				return []string{"focus " + fmt.Sprint(focus)}, nil
			},
			OnKey: func(key string) (bool, error) {
				switch key {
				case "down":
					focus++
				case "ctrl+]":
					focus += 10
				case "enter":
					return true, nil
				}
				return false, nil
			},
		})
	}()
	req := <-components.requests

	app := New(Options{Theme: testTheme(t), Components: components})
	app.width, app.height = 60, 20
	app.mountComponent(req)
	if app.component.lines[0] != "focus 0" {
		t.Fatalf("initial frame = %v", app.component.lines)
	}

	app.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	if app.component.lines[0] != "focus 1" {
		t.Fatalf("after down = %v", app.component.lines)
	}
	app.Update(tea.KeyPressMsg{Code: ']', Mod: tea.ModCtrl})
	if app.component.lines[0] != "focus 11" {
		t.Fatalf("after ctrl+] = %v", app.component.lines)
	}
	app.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if app.overlay != overlayNone {
		t.Fatal("enter did not close the component")
	}
	if err := <-done; err != nil {
		t.Fatalf("Run: %v", err)
	}
}

// TestComponentPasteUpdatesOverlay covers the paste path, which also mutates
// component state.
func TestComponentPasteUpdatesOverlay(t *testing.T) {
	text := ""
	components := NewComponents()
	go func() {
		_ = components.Run(context.Background(), ComponentSpec{
			Render: func(int, int) ([]string, error) { return []string{"text " + text}, nil },
			OnPaste: func(pasted string) (bool, error) {
				text += pasted
				return false, nil
			},
		})
	}()
	req := <-components.requests
	app := New(Options{Theme: testTheme(t), Components: components})
	app.width, app.height = 60, 20
	app.mountComponent(req)
	app.Update(tea.PasteMsg{Content: "abc"})
	if app.component.lines[0] != "text abc" {
		t.Fatalf("after paste = %v", app.component.lines)
	}
}

// newDockedApp mounts a component in a real viewport with output behind it.
func newDockedApp(t *testing.T, render func(width, height int) ([]string, error), notes int) (*App, *Components, *ComponentRequest) {
	t.Helper()
	components := NewComponents()
	go func() {
		_ = components.Run(context.Background(), ComponentSpec{
			Title:  "Ask",
			Render: render,
			OnKey:  func(string) (bool, error) { return false, nil },
		})
	}()
	req := <-components.requests
	app := New(Options{Theme: testTheme(t), Components: components})
	app.resize(40, 20)
	app.transcript = NewTranscript(app.theme)
	for i := 1; i <= notes; i++ {
		app.transcript.Add(&Entry{Kind: EntryNote, Text: fmt.Sprintf("output %d", i)})
	}
	app.mountComponent(req)
	app.View()
	return app, components, req
}

// TestComponentDocksAboveTranscript keeps the output visible while a dialog is
// open: the transcript must still render above the component block, which never
// takes more than half of the message area.
func TestComponentDocksAboveTranscript(t *testing.T) {
	app, _, _ := newDockedApp(t, func(int, int) ([]string, error) {
		return []string{"Which library?", "❯ Alpha", "  Beta"}, nil
	}, 6)

	lines := strings.Split(app.View().Content, "\n")
	if !strings.Contains(strings.Join(lines, "\n"), "output 6") {
		t.Fatalf("the transcript is hidden behind the dialog: %q", lines)
	}
	if !strings.Contains(strings.Join(lines, "\n"), "Which library?") {
		t.Fatalf("the dialog is missing: %q", lines)
	}
	area := app.componentArea()
	if app.componentTranscriptRows <= 0 {
		t.Fatalf("transcript rows = %d", app.componentTranscriptRows)
	}
	if got := len(app.component.lines); got > area-dockedTranscriptRows {
		t.Fatalf("block rows = %d leaves no output visible in %d rows", got, area)
	}
}

// TestComponentHeadingNamesTheBlock adds a rule above the dialog so the block
// reads as a docked dialog rather than more output.
func TestComponentHeadingNamesTheBlock(t *testing.T) {
	app, _, _ := newDockedApp(t, func(int, int) ([]string, error) {
		return []string{"Which library?"}, nil
	}, 2)

	content := app.View().Content
	if !strings.Contains(content, " Ask ") || !strings.Contains(content, "──") {
		t.Fatalf("missing heading: %q", content)
	}
}

// TestComponentKeepsTranscriptScrollable scrolls the output with the keymap
// actions while the dialog is mounted; the keys never reach the component, so a
// dialog cannot swallow the history it was opened from.
func TestComponentKeepsTranscriptScrollable(t *testing.T) {
	var keys []string
	components := NewComponents()
	go func() {
		_ = components.Run(context.Background(), ComponentSpec{
			Title:  "Ask",
			Render: func(int, int) ([]string, error) { return []string{"q"}, nil },
			OnKey: func(key string) (bool, error) {
				keys = append(keys, key)
				return false, nil
			},
		})
	}()
	req := <-components.requests
	app := New(Options{Theme: testTheme(t), Components: components, Keys: keymap.New(keymap.Defaults(""), nil)})
	app.resize(40, 12)
	app.transcript = NewTranscript(app.theme)
	for i := 1; i <= 40; i++ {
		app.transcript.Add(&Entry{Kind: EntryNote, Text: fmt.Sprintf("output %d", i)})
	}
	app.mountComponent(req)
	app.View()
	if !app.transcript.Follow() {
		t.Fatal("the transcript must start at the tail")
	}

	app.Update(tea.KeyPressMsg{Code: tea.KeyPgUp})
	if app.transcript.Follow() {
		t.Fatal("pgup must scroll the transcript behind the dialog")
	}
	app.Update(tea.KeyPressMsg{Code: tea.KeyPgDown})
	app.Update(tea.KeyPressMsg{Code: tea.KeyPgDown})
	app.Update(tea.KeyPressMsg{Code: tea.KeyEnd, Mod: tea.ModCtrl})
	if !app.transcript.Follow() {
		t.Fatal("ctrl+end must jump back to the tail")
	}
	if len(keys) != 0 {
		t.Fatalf("scroll keys reached the component: %v", keys)
	}

	// A normal key still belongs to the component.
	app.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
	if len(keys) != 1 || keys[0] != "x" {
		t.Fatalf("component keys = %v", keys)
	}
	if app.overlay != overlayComponent {
		t.Fatalf("overlay = %v", app.overlay)
	}
}

// TestComponentLeavesTranscriptInteractive lets the mouse select text in the
// output above the dialog, while rows of the block itself are not selectable.
func TestComponentLeavesTranscriptInteractive(t *testing.T) {
	app, _, _ := newDockedApp(t, func(int, int) ([]string, error) {
		return []string{"Which library?", "❯ Alpha"}, nil
	}, 6)

	if !app.transcriptInteractive() {
		t.Fatal("the transcript must stay interactive behind a dialog")
	}
	if !app.transcriptRow(0) {
		t.Fatal("the first transcript row must be selectable")
	}
	if app.transcriptRow(app.componentTranscriptRows) {
		t.Fatal("rows of the component block must not be selectable")
	}

	app.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: 2, Y: 1})
	if !app.sel.active() {
		t.Fatal("clicking the output behind the dialog must start a selection")
	}
}

// TestComponentRollupGrowsTranscript restores the full transcript area once the
// dialog is gone.
func TestComponentRollupGrowsTranscript(t *testing.T) {
	app, _, _ := newDockedApp(t, func(int, int) ([]string, error) {
		return []string{"q"}, nil
	}, 6)
	docked := app.componentTranscriptRows
	app.finishComponent()
	app.View()
	if app.componentTranscriptRows != 0 {
		t.Fatalf("rows = %d", app.componentTranscriptRows)
	}
	if _, first := app.transcript.VisibleLines(); first != 0 {
		t.Fatalf("first = %d", first)
	}
	if docked >= app.componentArea() {
		t.Fatalf("docked rows = %d", docked)
	}
}
