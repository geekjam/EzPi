package ext

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// dialogScript drives one questionnaire through the generic component
// protocol: it renders, sends keys, and records what the user saw.
type dialogScript struct {
	t       *testing.T
	keys    []string
	width   int
	height  int
	frames  [][]string
	last    []string
	keyed   int
	paste   []string
	onFrame func(spec ComponentSpec, frame []string)
}

func (s *dialogScript) RunComponent(ctx context.Context, spec ComponentSpec) error {
	s.assert("title", spec.Title == "Ask")
	if !spec.Attention {
		s.t.Errorf("component did not request attention")
	}
	for _, text := range s.paste {
		if spec.OnPaste == nil {
			s.t.Fatalf("component has no paste handler")
		}
		closed, err := spec.OnPaste(text)
		if err != nil {
			return err
		}
		if closed {
			return nil
		}
	}
	for {
		frame, err := spec.Render(s.width, s.height)
		if err != nil {
			return err
		}
		s.frames = append(s.frames, frame)
		s.last = frame
		if s.onFrame != nil {
			s.onFrame(spec, frame)
		}
		if s.keyed >= len(s.keys) {
			return nil
		}
		key := s.keys[s.keyed]
		s.keyed++
		closed, err := spec.OnKey(key)
		if err != nil {
			return err
		}
		if closed {
			return nil
		}
	}
}

func (s *dialogScript) assert(label string, ok bool) {
	s.t.Helper()
	if !ok {
		s.t.Fatalf("assertion failed: %s", label)
	}
}

// frameContains reports whether any captured frame contains want.
func (s *dialogScript) frameContains(want string) bool {
	for _, frame := range s.frames {
		for _, line := range frame {
			if strings.Contains(line, want) {
				return true
			}
		}
	}
	return false
}

func (s *dialogScript) joined() string {
	var b strings.Builder
	for _, frame := range s.frames {
		b.WriteString(strings.Join(frame, "\n"))
		b.WriteString("\n---\n")
	}
	return b.String()
}

// askTool returns the ask tool.
func askTool(t *testing.T, h *Host) *Tool {
	t.Helper()
	tool, ok := h.lookupTool("ask_user_question")
	if !ok {
		t.Fatalf("ask tool missing: %v %v", h.ToolNames(), h.Warnings())
	}
	return tool
}

// runAsk runs the tool with the given questions and a scripted dialog.
func runAsk(t *testing.T, script *dialogScript, questions []map[string]any) toolOutcome {
	t.Helper()
	if script.width == 0 {
		script.width = 100
	}
	if script.height == 0 {
		script.height = 40
	}
	h := newTestHost(t, Options{UI: script})
	ask := askTool(t, h)
	payload, err := json.Marshal(map[string]any{"questions": questions})
	if err != nil {
		t.Fatal(err)
	}
	out, err := h.invokeTool(context.Background(), ask.index, string(payload))
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}
	return out
}

func askOption(label, description string) map[string]any {
	return map[string]any{"label": label, "description": description}
}

func askQuestion(header, text string, multi bool, options ...map[string]any) map[string]any {
	return map[string]any{"header": header, "question": text, "multiSelect": multi, "options": options}
}

func TestAskDialogSingleSelect(t *testing.T) {
	script := &dialogScript{t: t, keys: []string{"down", "enter", "enter"}}
	out := runAsk(t, script, []map[string]any{
		askQuestion("Lib", "Which library?", false,
			askOption("Alpha", "first"), askOption("Beta", "second")),
	})
	want := `User has answered your questions: "Which library?"="Beta". You can now continue with the user's answers in mind.`
	if out.Text != want {
		t.Fatalf("text = %q want %q", out.Text, want)
	}
	if !script.frameContains("Which library?") {
		t.Fatalf("dialog never showed the question:\n%s", script.joined())
	}
	if !script.frameContains("Enter to select") {
		t.Fatalf("missing key hint:\n%s", script.joined())
	}
}

func TestAskDialogMultiSelect(t *testing.T) {
	script := &dialogScript{t: t, keys: []string{
		"space", // check Cache
		"down",  // focus Logs
		"space", // check Logs
		"down",  // Type something.
		"down",  // Next
		"enter", // commit question
		"enter", // submit
	}}
	out := runAsk(t, script, []map[string]any{
		askQuestion("Features", "Which features?", true,
			askOption("Cache", "c"), askOption("Logs", "l")),
	})
	want := `User has answered your questions: "Which features?"="Cache, Logs". You can now continue with the user's answers in mind.`
	if out.Text != want {
		t.Fatalf("text = %q want %q", out.Text, want)
	}
	if !script.frameContains("[✔]") {
		t.Fatalf("checkbox state never rendered:\n%s", script.joined())
	}
}

func TestAskDialogCustomAnswer(t *testing.T) {
	script := &dialogScript{t: t, keys: []string{
		"down", "down", // focus Type something.
		"enter", // open the input
		"z", "e", "d",
		"enter", // commit
		"enter", // submit
	}}
	out := runAsk(t, script, []map[string]any{
		askQuestion("Lib", "Which library?", false, askOption("Alpha", "a"), askOption("Beta", "b")),
	})
	want := `User has answered your questions: "Which library?"="zed". You can now continue with the user's answers in mind.`
	if out.Text != want {
		t.Fatalf("text = %q want %q", out.Text, want)
	}
	if !strings.Contains(string(out.Details), `"kind":"custom"`) {
		t.Fatalf("details = %s", out.Details)
	}
}

func TestAskDialogBlankCustomIsNotRecorded(t *testing.T) {
	script := &dialogScript{t: t, keys: []string{
		"down", "down", "enter", // Type something.
		"enter", // blank draft: stays
		"enter", // still blank
		"esc",   // cancel
	}}
	out := runAsk(t, script, []map[string]any{
		askQuestion("Lib", "Which library?", false, askOption("Alpha", "a"), askOption("Beta", "b")),
	})
	if out.Text != "User declined to answer questions" {
		t.Fatalf("text = %q", out.Text)
	}
	if strings.Contains(string(out.Details), `"kind"`) {
		t.Fatalf("blank custom answer recorded: %s", out.Details)
	}
}

func TestAskDialogTabsAndPartialSubmit(t *testing.T) {
	script := &dialogScript{t: t, keys: []string{
		"enter", // answer the first question
		"right", // Submit tab
		"enter", // Submit with the second blank: warns
		"enter", // Submit again: goes through
	}}
	out := runAsk(t, script, []map[string]any{
		askQuestion("One", "First question?", false, askOption("A", "a"), askOption("B", "b")),
		askQuestion("Two", "Second question?", false, askOption("C", "c"), askOption("D", "d")),
	})
	if !strings.Contains(out.Text, `unanswered: "Second question?".`) {
		t.Fatalf("text = %q", out.Text)
	}
	if !script.frameContains("⚠ Answer remaining questions before submitting") {
		t.Fatalf("submit warning never shown:\n%s", script.joined())
	}
}

func TestAskDialogNotes(t *testing.T) {
	script := &dialogScript{t: t, keys: []string{
		"n",      // open the note editor
		"o", "k", // type
		"enter", // close the editor
		"enter", // answer Alpha, moves to Submit
		"n",     // global note
		"a", "l", "l",
		"enter", // close
		"enter", // submit
	}}
	out := runAsk(t, script, []map[string]any{
		askQuestion("Lib", "Which library?", false, askOption("Alpha", "a"), askOption("Beta", "b")),
	})
	if !strings.Contains(out.Text, "user notes: ok.") {
		t.Fatalf("text = %q", out.Text)
	}
	if !strings.Contains(out.Text, "global note: all.") {
		t.Fatalf("text = %q", out.Text)
	}
}

func TestAskDialogCollapseAndExpand(t *testing.T) {
	script := &dialogScript{t: t, keys: []string{
		"ctrl+]",
		"down", // ignored while collapsed
		"ctrl+]",
		"enter", // answer Alpha
		"enter", // submit
	}}
	out := runAsk(t, script, []map[string]any{
		askQuestion("Lib", "Which library?", false, askOption("Alpha", "a"), askOption("Beta", "b")),
	})
	if !script.frameContains("1 question") {
		t.Fatalf("collapsed summary missing:\n%s", script.joined())
	}
	if !strings.Contains(out.Text, `="Alpha"`) {
		t.Fatalf("key reached the dialog while collapsed: %q", out.Text)
	}
}

func TestAskDialogConfiguredKeys(t *testing.T) {
	// extensions.config can rebind the collapse key and the notes key.
	script := &dialogScript{t: t, width: 100, height: 40, keys: []string{"ctrl+g", "ctrl+g", "m", "o", "k", "enter", "enter", "enter"}}
	h := newTestHost(t, Options{UI: script, Config: map[string]map[string]any{
		"ask-user-question": {"collapseKey": "Ctrl+G", "notesKey": "m"},
	}})
	ask := askTool(t, h)
	payload, err := json.Marshal(map[string]any{"questions": []map[string]any{
		askQuestion("Lib", "Which library?", false, askOption("Alpha", "a"), askOption("Beta", "b")),
	}})
	if err != nil {
		t.Fatal(err)
	}
	out, err := h.invokeTool(context.Background(), ask.index, string(payload))
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}
	if !script.frameContains("1 question") {
		t.Fatalf("configured collapse key did not collapse:\n%s", script.joined())
	}
	if !strings.Contains(out.Text, "user notes: ok.") {
		t.Fatalf("configured notes key did not open notes: %q", out.Text)
	}
	if strings.Contains(out.Text, "Ctrl+G") {
		t.Fatalf("hint text leaked into the envelope: %q", out.Text)
	}
}

func TestAskDialogCollapseCanBeDisabled(t *testing.T) {
	script := &dialogScript{t: t, width: 100, height: 40, keys: []string{"ctrl+]", "enter", "enter"}}
	h := newTestHost(t, Options{UI: script, Config: map[string]map[string]any{
		"ask-user-question": {"collapseKey": "off"},
	}})
	ask := askTool(t, h)
	payload, err := json.Marshal(map[string]any{"questions": []map[string]any{
		askQuestion("Lib", "Which library?", false, askOption("Alpha", "a"), askOption("Beta", "b")),
	}})
	if err != nil {
		t.Fatal(err)
	}
	out, err := h.invokeTool(context.Background(), ask.index, string(payload))
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}
	if !strings.Contains(out.Text, `="Alpha"`) {
		t.Fatalf("text = %q", out.Text)
	}
	if script.frameContains("1 question") {
		t.Fatalf("collapse happened although it was disabled:\n%s", script.joined())
	}
}

func TestAskDialogEscapeCancels(t *testing.T) {
	script := &dialogScript{t: t, keys: []string{
		"n", "x", "enter", // note
		"enter", // answer Alpha, moves to Submit
		"esc",   // cancel
	}}
	out := runAsk(t, script, []map[string]any{
		askQuestion("Lib", "Which library?", false, askOption("Alpha", "a"), askOption("Beta", "b")),
	})
	if out.Text != "User declined to answer questions" {
		t.Fatalf("text = %q", out.Text)
	}
	if !strings.Contains(string(out.Details), `"notes":"x"`) {
		t.Fatalf("note written before cancelling was lost: %s", out.Details)
	}
}

func TestAskDialogPreviewSideBySide(t *testing.T) {
	preview := map[string]any{
		"label": "Layout A", "description": "side by side",
		"preview": "# Mockup\n\n```\n+---+\n| A |\n+---+\n```",
	}
	script := &dialogScript{t: t, width: 120, height: 40, keys: []string{"enter", "enter"}}
	out := runAsk(t, script, []map[string]any{
		askQuestion("UI", "Which layout?", false, preview, askOption("Layout B", "stacked")),
	})
	if !script.frameContains("preview") {
		t.Fatalf("preview pane missing:\n%s", script.joined())
	}
	if !script.frameContains("Mockup") {
		t.Fatalf("preview body missing:\n%s", script.joined())
	}
	if !strings.Contains(out.Text, "selected preview: ") {
		t.Fatalf("text = %q", out.Text)
	}
}

func TestAskDialogPreviewStacksWhenNarrow(t *testing.T) {
	preview := map[string]any{"label": "Layout A", "description": "d", "preview": "plain preview text"}
	script := &dialogScript{t: t, width: 70, height: 40, keys: []string{"enter", "enter"}}
	runAsk(t, script, []map[string]any{
		askQuestion("UI", "Which layout?", false, preview, askOption("Layout B", "b")),
	})
	if !script.frameContains("plain preview text") {
		t.Fatalf("stacked preview missing:\n%s", script.joined())
	}
}

func TestAskDialogNarrowHeightScrolls(t *testing.T) {
	options := []map[string]any{
		askOption("One", "1"), askOption("Two", "2"), askOption("Three", "3"), askOption("Four", "4"),
	}
	script := &dialogScript{t: t, width: 60, height: 6, keys: []string{"esc"}}
	runAsk(t, script, []map[string]any{
		askQuestion("Pick", "Which one?", false, options...),
	})
	var sawHint bool
	for _, frame := range script.frames {
		for _, line := range frame {
			if strings.Contains(line, "\n") {
				t.Fatalf("component returned a line with a newline: %q", line)
			}
			if strings.Contains(line, "of ") || strings.Contains(line, "more lines") {
				sawHint = true
			}
		}
	}
	if !sawHint {
		t.Fatalf("no scroll hint in the narrow dialog:\n%s", script.joined())
	}
}
