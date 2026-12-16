package test

import (
	"context"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/geekjam/ezpi/internal/ext"
	"github.com/geekjam/ezpi/internal/tui"
)

// presenter adapts tui.Components to ext.UI, mirroring internal/cli. It also
// records every frame the overlay asked for, so the test can assert what the
// user actually saw.
type presenter struct {
	components *tui.Components
	mu         sync.Mutex
	frames     []string
	keys       []string
}

func (p *presenter) RunComponent(ctx context.Context, spec ext.ComponentSpec) error {
	render := spec.Render
	return p.components.Run(ctx, tui.ComponentSpec{
		Title:     spec.Title,
		Attention: spec.Attention,
		Render: func(width, height int) ([]string, error) {
			lines, err := render(width, height)
			p.mu.Lock()
			p.frames = append(p.frames, strings.Join(lines, "\n"))
			p.mu.Unlock()
			return lines, err
		},
		OnKey: func(key string) (bool, error) {
			p.mu.Lock()
			p.keys = append(p.keys, key)
			p.mu.Unlock()
			return spec.OnKey(key)
		},
		OnPaste: spec.OnPaste,
	})
}

// frameCount reports how many frames the overlay has rendered.
func (p *presenter) frameCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.frames)
}

// sawFrame reports whether any rendered frame contains want.
func (p *presenter) sawFrame(want string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, frame := range p.frames {
		if strings.Contains(frame, want) {
			return true
		}
	}
	return false
}

// recordingApp keeps the last full-screen frame the program rendered.
// bubbletea calls Update and View on the event-loop goroutine, and View lays
// out the screen by resizing the transcript and the docked component in place;
// calling App.View from another goroutine races with the renderer. Tests read
// the recorded frame instead, which is also closer to what the user saw.
type recordingApp struct {
	*tui.App

	mu   sync.Mutex
	last string
}

func (r *recordingApp) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	// App.Update returns the App itself; keep the wrapper in the loop.
	_, cmd := r.App.Update(msg)
	return r, cmd
}

func (r *recordingApp) View() tea.View {
	view := r.App.View()
	r.mu.Lock()
	r.last = view.Content
	r.mu.Unlock()
	return view
}

// frame returns the last rendered frame, waiting for a full 80x24 one: the
// renderer may still be drawing at the size it had before the resize.
func (r *recordingApp) frame(t *testing.T) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		r.mu.Lock()
		last := r.last
		r.mu.Unlock()
		if lines := strings.Split(last, "\n"); len(lines) == 24 {
			return last
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the program never rendered an 80x24 frame")
	return ""
}

// TestAskDialogThroughRealProgram drives the ask dialog through the real
// bubbletea program: keystrokes are decoded by the terminal reader, routed by
// the App to the component, and the answers come back through the tool.
func TestAskDialogThroughRealProgram(t *testing.T) {
	dir := t.TempDir()
	components := tui.NewComponents()
	ui := &presenter{components: components}
	host, err := ext.New(ext.Options{
		Cwd: dir, AgentDir: t.TempDir(), Mode: "test", HasUI: true,
		Timeout: 10 * time.Second, UI: ui,
	})
	if err != nil {
		t.Fatalf("ext.New: %v", err)
	}
	defer host.Close()

	questions := []map[string]any{{
		"header": "Library", "question": "Which library?",
		"options": []any{
			map[string]any{"label": "Standard", "description": "stdlib"},
			map[string]any{"label": "Charm", "description": "bubbletea"},
		},
	}}

	theme, err := tui.ParseTheme([]byte(`{"name":"t","colors":{"text":"#dddddd","muted":"#888888","dim":"#666666","accent":"#66aaff","borderMuted":"#555555","error":"#ff5555","warning":"#ffaa00","success":"#55dd55","borderAccent":"#66aaff"}}`))
	if err != nil {
		t.Fatalf("theme: %v", err)
	}
	app := tui.New(tui.Options{Theme: theme, Components: components})
	// View mutates layout state (transcript size, docked component rows), so it
	// must only run on the program's own goroutine. This wrapper records the
	// frames the renderer drew, which is what the user actually saw, instead of
	// calling app.View() from the test goroutine mid-run.
	recorded := &recordingApp{App: app}
	in, inW := io.Pipe()
	program := tea.NewProgram(recorded, tea.WithInput(in), tea.WithOutput(io.Discard))
	runDone := make(chan error, 1)
	go func() {
		_, err := program.Run()
		runDone <- err
	}()

	type toolResult struct {
		text string
		err  error
	}
	done := make(chan toolResult, 1)
	go func() {
		out, err := host.Tools()[0].Call(context.Background(), map[string]any{"questions": questions})
		done <- toolResult{out.Text, err}
	}()

	// Wait for the dialog to be on screen before typing: keys sent before the
	// overlay mounts belong to the editor.
	deadline := time.Now().Add(5 * time.Second)
	for ui.frameCount() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if ui.frameCount() == 0 {
		t.Fatal("the dialog never mounted")
	}

	// The dialog is docked at the bottom of the message area, not painted over
	// the whole screen: the output above it stays on screen.
	program.Send(tea.WindowSizeMsg{Width: 80, Height: 24})
	time.Sleep(150 * time.Millisecond)
	view := recorded.frame(t)
	rows := strings.Split(view, "\n")
	dialogRow := -1
	for i, row := range rows {
		if strings.Contains(row, " Ask ") {
			dialogRow = i
			break
		}
	}
	if dialogRow < 0 {
		t.Fatalf("no docked dialog heading in view:\n%s", view)
	}
	if dialogRow == 0 {
		t.Fatalf("the dialog covers the whole message area:\n%s", view)
	}
	if !strings.Contains(rows[len(rows)-1], "↑") {
		t.Fatalf("the status line must stay below the dialog:\n%s", view)
	}
	// ctrl+] collapses and expands the dialog, down selects "Charm", enter
	// answers, then submit.
	for _, seq := range []string{"\x1d", "\x1d", "\x1b[B", "\r", "\r"} {
		if _, err := io.WriteString(inW, seq); err != nil {
			t.Fatalf("write %q: %v", seq, err)
		}
		time.Sleep(120 * time.Millisecond)
	}

	// The selection must visibly move: a frozen overlay keeps the state machine
	// advancing while the user sees nothing change.
	if !ui.sawFrame("❯ Charm") {
		t.Fatal("the overlay never drew the moved selection; keys were not re-rendered")
	}
	if !ui.sawFrame("Ctrl+] to expand") {
		ui.mu.Lock()
		t.Logf("keys seen: %v", ui.keys)
		for i, frame := range ui.frames {
			t.Logf("frame %d: %q", i, frame)
		}
		ui.mu.Unlock()
		t.Fatal("ctrl+] did not collapse the overlay")
	}
	if !ui.sawFrame("Review your answers") {
		t.Fatal("the overlay never drew the Submit tab")
	}

	select {
	case got := <-done:
		if got.err != nil {
			t.Fatalf("Call: %v", got.err)
		}
		if !strings.Contains(got.text, `="Charm"`) {
			t.Fatalf("text = %q", got.text)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the dialog never returned; keys are not reaching the component")
	}
	program.Quit()
	<-runDone
}
