package keymap

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func press(code rune, mod tea.KeyMod) tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: code, Mod: mod}
}

func TestNormalize(t *testing.T) {
	tests := []struct {
		in   string
		want string
		ok   bool
	}{
		{"enter", "enter", true},
		{"Return", "enter", true},
		{"esc", "esc", true},
		{"escape", "esc", true},
		{"pageUp", "pgup", true},
		{"PageDown", "pgdown", true},
		{"shift+enter", "shift+enter", true},
		{"ctrl+shift+x", "ctrl+shift+x", true},
		{"SHIFT+CTRL+X", "ctrl+shift+x", true},
		{"alt+enter", "alt+enter", true},
		{"ctrl+alt+shift+super+k", "ctrl+alt+shift+super+k", true},
		{"f12", "f12", true},
		{"f25", "", false},
		{"ctrl+banana", "", false},
		{"hyper+x", "hyper+x", true},
		{"+", "+", true},
		{"ctrl++", "ctrl++", true},
		{"", "", false},
		{"ctrl+", "", false},
	}
	for _, test := range tests {
		got, ok := Normalize(test.in)
		if ok != test.ok || got != test.want {
			t.Errorf("Normalize(%q) = %q, %v; want %q, %v", test.in, got, ok, test.want, test.ok)
		}
	}
}

func TestActionsForCombos(t *testing.T) {
	m := New(Defaults("linux"), nil)
	if got := m.ActionsFor(press('x', tea.ModCtrl|tea.ModShift)); len(got) != 0 {
		t.Errorf("ctrl+shift+x should be unbound by default, got %v", got)
	}
	m = New(Defaults("linux"), map[string][]string{"app.model.cycleForward": {"ctrl+shift+x"}})
	got := m.ActionsFor(press('x', tea.ModCtrl|tea.ModShift))
	if len(got) != 1 || got[0] != ActionModelForward {
		t.Fatalf("ctrl+shift+x = %v; want [%s]", got, ActionModelForward)
	}
}

func TestAltEnter(t *testing.T) {
	m := New(Defaults("linux"), nil)
	got := m.ActionsFor(press(tea.KeyEnter, tea.ModAlt))
	if len(got) == 0 || got[0] != ActionMessageFollow {
		t.Fatalf("alt+enter = %v; want [%s]", got, ActionMessageFollow)
	}
}

func TestOverrideReplacesDefaults(t *testing.T) {
	m := New(Defaults("linux"), map[string][]string{
		"tui.input.submit": {"ctrl+s"},
	})
	if got := m.ActionsFor(press(tea.KeyEnter, 0)); len(got) == 0 {
		t.Fatalf("enter still has a binding: %v", got)
	} else if contains(got, ActionInputSubmit) {
		t.Errorf("enter must no longer submit: %v", got)
	}
	got := m.ActionsFor(press('s', tea.ModCtrl))
	if !contains(got, ActionInputSubmit) {
		t.Errorf("ctrl+s should submit: %v", got)
	}
}

func TestEmptyListDisables(t *testing.T) {
	m := New(Defaults("linux"), map[string][]string{
		"app.tools.expand": {},
	})
	if m.Bound(ActionToolsExpand) {
		t.Errorf("app.tools.expand should be disabled")
	}
	got := m.ActionsFor(press('o', tea.ModCtrl))
	if contains(got, ActionToolsExpand) {
		t.Errorf("ctrl+o still resolves to app.tools.expand: %v", got)
	}
	if m.Key(ActionToolsExpand) != "" {
		t.Errorf("Key() must be empty for a disabled action")
	}
}

func TestUnknownActionIgnored(t *testing.T) {
	m := New(Defaults("linux"), map[string][]string{
		"app.does.not.exist": {"ctrl+9"},
	})
	if got := m.ActionsFor(press('9', tea.ModCtrl)); len(got) != 0 {
		t.Errorf("unknown action must not bind keys: %v", got)
	}
}

func TestInvalidKeyWarns(t *testing.T) {
	m := New(Defaults("linux"), map[string][]string{
		"tui.input.submit": {"ctrl+banana", "enter"},
	})
	if len(m.Warnings()) == 0 {
		t.Errorf("expected a warning for the invalid key")
	}
	if m.Key(ActionInputSubmit) != "enter" {
		t.Errorf("valid keys survive: %q", m.Key(ActionInputSubmit))
	}
}

func TestAppBeatsEditor(t *testing.T) {
	// ctrl+d is bound to app.exit and app.tree.filter.default; the tree action
	// outranks it but only the tree overlay consumes it, so the global
	// dispatcher still sees app.exit.
	m := New(Defaults("linux"), nil)
	got := m.ActionsFor(press('d', tea.ModCtrl))
	if len(got) != 2 || got[0] != ActionTreeFilterDefault || got[1] != ActionExit {
		t.Fatalf("ctrl+d = %v; want [%s %s]", got, ActionTreeFilterDefault, ActionExit)
	}
}

func TestTreeActionsAndPriority(t *testing.T) {
	m := New(Defaults("linux"), nil)
	tests := []struct {
		name string
		msg  tea.KeyPressMsg
		want Action
	}{
		{"fold", press(tea.KeyLeft, tea.ModCtrl), ActionTreeFoldOrUp},
		{"fold alt", press(tea.KeyLeft, tea.ModAlt), ActionTreeFoldOrUp},
		{"unfold", press(tea.KeyRight, tea.ModCtrl), ActionTreeUnfoldOrDown},
		{"unfold alt", press(tea.KeyRight, tea.ModAlt), ActionTreeUnfoldOrDown},
		{"label", press('l', tea.ModShift), ActionTreeEditLabel},
		{"default", press('d', tea.ModCtrl), ActionTreeFilterDefault},
		{"no tools", press('t', tea.ModCtrl), ActionTreeFilterNoTools},
		{"user only", press('u', tea.ModCtrl), ActionTreeFilterUserOnly},
		{"labeled only", press('l', tea.ModCtrl), ActionTreeFilterLabeledOnly},
		{"all", press('a', tea.ModCtrl), ActionTreeFilterAll},
		{"cycle", press('o', tea.ModCtrl), ActionTreeFilterCycleForward},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			actions := m.ActionsFor(test.msg)
			if len(actions) == 0 || actions[0] != test.want {
				t.Fatalf("actions = %v, want %s first", actions, test.want)
			}
		})
	}
	if m.Bound(ActionSessionTree) {
		t.Errorf("app.session.tree must stay unbound by default (pi parity)")
	}
	if len(m.Warnings()) != 0 {
		t.Errorf("tree defaults must not warn about conflicts: %v", m.Warnings())
	}
}

func TestConflictWarningAndPriority(t *testing.T) {
	// Cross-group overlaps are context-dependent and must not warn.
	m := New(Defaults("linux"), map[string][]string{
		"tui.editor.cursorLeft": {"ctrl+b", "esc"},
	})
	got := m.ActionsFor(press(tea.KeyEscape, 0))
	if len(got) < 2 || got[0] != ActionInterrupt {
		t.Fatalf("esc = %v; want app.interrupt first", got)
	}
	if len(m.Warnings()) != 0 {
		t.Errorf("cross-group overlap should stay quiet: %v", m.Warnings())
	}

	// Two application actions on the same key are ambiguous and warn.
	m = New(Defaults("linux"), map[string][]string{
		"app.model.select": {"esc"},
	})
	got = m.ActionsFor(press(tea.KeyEscape, 0))
	if got[0] != ActionInterrupt || !contains(got, ActionModelSelect) {
		t.Fatalf("esc = %v", got)
	}
	found := false
	for _, warning := range m.Warnings() {
		if strings.Contains(warning, "app.model.select") && strings.Contains(warning, "esc") {
			found = true
		}
	}
	if !found {
		t.Errorf("expected a conflict warning, got %v", m.Warnings())
	}
}

func TestTranscriptBeatsEditorPageKeys(t *testing.T) {
	m := New(Defaults("linux"), nil)
	got := m.ActionsFor(press(tea.KeyPgUp, 0))
	transcript := -1
	for i, action := range got {
		if action == ActionTranscriptPageUp {
			transcript = i
		}
	}
	if transcript < 0 || transcript > 1 {
		t.Fatalf("pgup = %v; want tui.altScreen.pageUp before the editor action", got)
	}
}

func TestWindowsDefaults(t *testing.T) {
	m := New(Defaults("windows"), nil)
	if m.Bound(ActionSuspend) {
		t.Errorf("app.suspend must be unbound on Windows")
	}
	if got := m.ActionsFor(press('p', tea.ModAlt)); !contains(got, ActionModelBackward) {
		t.Errorf("alt+p should cycle models on Windows: %v", got)
	}
}

func TestLoadOverridesFromFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "keybindings.json")
	data := `{
		// pi keeps a schema hint in the file
		"$schema": "https://pi.dev/schemas/keybindings.schema.json",
		"app.model.select": "ctrl+m",
		"tui.altScreen.search": "ctrl+shift+f",
	}`
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := Load(path, "linux")
	if err != nil {
		t.Fatal(err)
	}
	if got := m.ActionsFor(press('m', tea.ModCtrl)); !contains(got, ActionModelSelect) {
		t.Errorf("ctrl+m should open the model selector: %v", got)
	}
	if !m.Bound(ActionEditorPageUp) {
		t.Errorf("tui.editor.pageUp should keep its default (pgup)")
	}
}

func TestLoadMissingFile(t *testing.T) {
	m, err := Load(filepath.Join(t.TempDir(), "nope.json"), "linux")
	if err != nil {
		t.Fatalf("missing keybindings.json must not fail: %v", err)
	}
	if !m.Bound(ActionInputSubmit) {
		t.Errorf("defaults must survive a missing file")
	}
}

func TestBindingsStableOrder(t *testing.T) {
	m := New(Defaults("linux"), nil)
	bindings := m.Bindings()
	if len(bindings) == 0 {
		t.Fatal("no bindings")
	}
	for i := 1; i < len(bindings); i++ {
		if bindings[i-1].Action > bindings[i].Action {
			t.Fatalf("bindings not sorted: %s before %s", bindings[i-1].Action, bindings[i].Action)
		}
	}
}

func contains(actions []Action, want Action) bool {
	for _, action := range actions {
		if action == want {
			return true
		}
	}
	return false
}

func TestClipboardPasteImageBindings(t *testing.T) {
	linux := New(Defaults("linux"), nil)
	if got := linux.ActionsFor(press('v', tea.ModCtrl)); !contains(got, ActionClipboardPasteImage) {
		t.Errorf("ctrl+v on linux = %v; want %s", got, ActionClipboardPasteImage)
	}
	if got := linux.ActionsFor(press('v', tea.ModAlt)); contains(got, ActionClipboardPasteImage) {
		t.Errorf("alt+v should be unbound on linux: %v", got)
	}
	windows := New(Defaults("windows"), nil)
	if got := windows.ActionsFor(press('v', tea.ModCtrl)); !contains(got, ActionClipboardPasteImage) {
		t.Errorf("ctrl+v on windows = %v; want %s", got, ActionClipboardPasteImage)
	}
	if got := windows.ActionsFor(press('v', tea.ModAlt)); !contains(got, ActionClipboardPasteImage) {
		t.Errorf("alt+v on windows = %v; want %s", got, ActionClipboardPasteImage)
	}
	// The action is known: an override is honored instead of ignored.
	if _, ok := knownActions[ActionClipboardPasteImage]; !ok {
		t.Error("app.clipboard.pasteImage is missing from knownActions")
	}
}
