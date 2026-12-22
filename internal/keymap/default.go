// Package keymap resolves keystrokes to pi's action identifiers. The defaults
// mirror pi's keybindings.json so that a shared agent directory behaves the
// same in both tools (README.md §5.2, Standards.md §9.3).
package keymap

// Action is a pi action identifier such as "tui.input.submit".
type Action string

// Actions implemented by the ezpi TUI. The values match pi's keybindings.json.
const (
	ActionEditorCursorUp          Action = "tui.editor.cursorUp"
	ActionEditorCursorDown        Action = "tui.editor.cursorDown"
	ActionEditorCursorLeft        Action = "tui.editor.cursorLeft"
	ActionEditorCursorRight       Action = "tui.editor.cursorRight"
	ActionEditorCursorWordLeft    Action = "tui.editor.cursorWordLeft"
	ActionEditorCursorWordRight   Action = "tui.editor.cursorWordRight"
	ActionEditorCursorLineStart   Action = "tui.editor.cursorLineStart"
	ActionEditorCursorLineEnd     Action = "tui.editor.cursorLineEnd"
	ActionEditorPageUp            Action = "tui.editor.pageUp"
	ActionEditorPageDown          Action = "tui.editor.pageDown"
	ActionEditorDeleteCharBack    Action = "tui.editor.deleteCharBackward"
	ActionEditorDeleteCharForward Action = "tui.editor.deleteCharForward"
	ActionEditorDeleteWordBack    Action = "tui.editor.deleteWordBackward"
	ActionEditorDeleteWordForward Action = "tui.editor.deleteWordForward"
	ActionEditorDeleteToLineStart Action = "tui.editor.deleteToLineStart"
	ActionEditorDeleteToLineEnd   Action = "tui.editor.deleteToLineEnd"
	ActionEditorYank              Action = "tui.editor.yank"
	ActionEditorUndo              Action = "tui.editor.undo"
	ActionEditorHistorySearch     Action = "tui.editor.historySearch"

	ActionInputNewLine Action = "tui.input.newLine"
	ActionInputSubmit  Action = "tui.input.submit"
	ActionInputTab     Action = "tui.input.tab"

	ActionSelectUp       Action = "tui.select.up"
	ActionSelectDown     Action = "tui.select.down"
	ActionSelectPageUp   Action = "tui.select.pageUp"
	ActionSelectPageDown Action = "tui.select.pageDown"
	ActionSelectConfirm  Action = "tui.select.confirm"
	ActionSelectCancel   Action = "tui.select.cancel"

	ActionTranscriptPageUp   Action = "tui.altScreen.pageUp"
	ActionTranscriptPageDown Action = "tui.altScreen.pageDown"
	ActionTranscriptTop      Action = "tui.altScreen.top"
	ActionTranscriptBottom   Action = "tui.altScreen.bottom"

	ActionInterrupt      Action = "app.interrupt"
	ActionClear          Action = "app.clear"
	ActionExit           Action = "app.exit"
	ActionSuspend        Action = "app.suspend"
	ActionExternalEditor Action = "app.editor.external"
	ActionModelSelect    Action = "app.model.select"
	ActionModelForward   Action = "app.model.cycleForward"
	ActionModelBackward  Action = "app.model.cycleBackward"
	ActionThinkingCycle  Action = "app.thinking.cycle"
	ActionThinkingToggle Action = "app.thinking.toggle"
	ActionToolsExpand    Action = "app.tools.expand"
	ActionMessageCopy    Action = "app.message.copy"
	ActionMessageFollow  Action = "app.message.followUp"
	// ActionClipboardPasteImage reads an image from the clipboard and inserts
	// its temporary file path as an @path token (task 041). When the clipboard
	// holds no image the terminal's own text paste handles the key.
	ActionClipboardPasteImage Action = "app.clipboard.pasteImage"
	ActionSessionNew          Action = "app.session.new"
	ActionSessionResume       Action = "app.session.resume"
	ActionSessionRename       Action = "app.session.rename"
	ActionSessionTree         Action = "app.session.tree"
	ActionSessionFork         Action = "app.session.fork"

	// Tree overlay actions. They never reach the global dispatcher: only the
	// /tree overlay consumes them (Standards.md §9.3).
	ActionTreeFoldOrUp           Action = "app.tree.foldOrUp"
	ActionTreeUnfoldOrDown       Action = "app.tree.unfoldOrDown"
	ActionTreeEditLabel          Action = "app.tree.editLabel"
	ActionTreeFilterDefault      Action = "app.tree.filter.default"
	ActionTreeFilterNoTools      Action = "app.tree.filter.noTools"
	ActionTreeFilterUserOnly     Action = "app.tree.filter.userOnly"
	ActionTreeFilterLabeledOnly  Action = "app.tree.filter.labeledOnly"
	ActionTreeFilterAll          Action = "app.tree.filter.all"
	ActionTreeFilterCycleForward Action = "app.tree.filter.cycleForward"
)

// groupOrder is the resolution priority for one keystroke: application
// actions beat overlay actions, overlays beat the editor (Standards.md §9.3).
var groupOrder = []struct {
	prefix   string
	priority int
}{
	// Tree overlay keys outrank everything: ctrl+d/t/u/l/a/o are also editor,
	// model, and app actions, and while the tree is open they mean filters.
	{"app.tree.", -1},
	{"app.", 0},
	{"tui.select.", 1},
	{"tui.altScreen.", 2},
	{"tui.input.", 3},
	{"tui.editor.", 4},
}

// Priority returns the resolution priority of an action; lower wins.
func (a Action) Priority() int {
	for _, group := range groupOrder {
		if len(string(a)) >= len(group.prefix) && string(a)[:len(group.prefix)] == group.prefix {
			return group.priority
		}
	}
	return 5
}

// Binding assigns one or more keys to an action.
type Binding struct {
	Action Action
	Keys   []string
}

// Defaults returns pi's default bindings for the actions ezpi implements.
// Windows has no job control, so app.suspend is unbound there and the model
// cycle keys use pi's Windows alternatives (Standards.md §9.3).
func Defaults(goos string) []Binding {
	windows := goos == "windows"
	undo := []string{"ctrl+-", "alt+z"}
	backward := []string{"ctrl+shift+p"}
	follow := []string{"alt+enter"}
	pasteImage := []string{"ctrl+v"}
	if windows {
		undo = []string{"ctrl+z", "alt+z"}
		backward = []string{"alt+p", "ctrl+shift+p"}
		follow = []string{"alt+enter", "ctrl+q"}
		// Windows terminals often send ctrl+v as the terminal's own paste;
		// alt+v is the reliable image-paste key there (pi binds both).
		pasteImage = []string{"ctrl+v", "alt+v"}
	}
	bindings := []Binding{
		{ActionEditorCursorUp, []string{"up"}},
		{ActionEditorCursorDown, []string{"down"}},
		{ActionEditorCursorLeft, []string{"left", "ctrl+b"}},
		{ActionEditorCursorRight, []string{"right", "ctrl+f"}},
		{ActionEditorCursorWordLeft, []string{"alt+left", "ctrl+left", "alt+b"}},
		{ActionEditorCursorWordRight, []string{"alt+right", "ctrl+right", "alt+f"}},
		{ActionEditorCursorLineStart, []string{"home", "ctrl+a"}},
		{ActionEditorCursorLineEnd, []string{"end", "ctrl+e"}},
		{ActionEditorPageUp, []string{"pgup", "ctrl+pgup"}},
		{ActionEditorPageDown, []string{"pgdown", "ctrl+pgdown"}},
		{ActionEditorDeleteCharBack, []string{"backspace"}},
		{ActionEditorDeleteCharForward, []string{"delete"}},
		{ActionEditorDeleteWordBack, []string{"ctrl+w", "alt+backspace"}},
		{ActionEditorDeleteWordForward, []string{"alt+d", "alt+delete"}},
		{ActionEditorDeleteToLineStart, []string{"ctrl+u"}},
		{ActionEditorDeleteToLineEnd, []string{"ctrl+k"}},
		{ActionEditorYank, []string{"ctrl+y"}},
		{ActionEditorUndo, undo},
		{ActionEditorHistorySearch, []string{"ctrl+r"}},

		{ActionInputNewLine, []string{"shift+enter", "ctrl+j"}},
		{ActionInputSubmit, []string{"enter"}},
		{ActionInputTab, []string{"tab"}},

		{ActionSelectUp, []string{"up"}},
		{ActionSelectDown, []string{"down"}},
		{ActionSelectPageUp, []string{"pgup"}},
		{ActionSelectPageDown, []string{"pgdown"}},
		{ActionSelectConfirm, []string{"enter"}},
		{ActionSelectCancel, []string{"esc", "ctrl+c"}},

		{ActionTranscriptPageUp, []string{"pgup"}},
		{ActionTranscriptPageDown, []string{"pgdown"}},
		{ActionTranscriptTop, []string{"ctrl+home"}},
		{ActionTranscriptBottom, []string{"ctrl+end"}},

		{ActionInterrupt, []string{"esc"}},
		{ActionClear, []string{"ctrl+c"}},
		{ActionExit, []string{"ctrl+d"}},
		{ActionExternalEditor, []string{"ctrl+g"}},
		{ActionModelSelect, []string{"ctrl+l"}},
		{ActionModelForward, []string{"ctrl+p"}},
		{ActionModelBackward, backward},
		{ActionThinkingCycle, []string{"shift+tab"}},
		{ActionThinkingToggle, []string{"ctrl+t"}},
		{ActionToolsExpand, []string{"ctrl+o"}},
		{ActionMessageCopy, []string{"ctrl+x"}},
		{ActionMessageFollow, follow},
		{ActionClipboardPasteImage, pasteImage},

		{ActionTreeFoldOrUp, []string{"ctrl+left", "alt+left"}},
		{ActionTreeUnfoldOrDown, []string{"ctrl+right", "alt+right"}},
		{ActionTreeEditLabel, []string{"shift+l"}},
		{ActionTreeFilterDefault, []string{"ctrl+d"}},
		{ActionTreeFilterNoTools, []string{"ctrl+t"}},
		{ActionTreeFilterUserOnly, []string{"ctrl+u"}},
		{ActionTreeFilterLabeledOnly, []string{"ctrl+l"}},
		{ActionTreeFilterAll, []string{"ctrl+a"}},
		{ActionTreeFilterCycleForward, []string{"ctrl+o"}},
	}
	if !windows {
		bindings = append(bindings, Binding{ActionSuspend, []string{"ctrl+z"}})
	}
	return bindings
}

// knownActions lists every action id the TUI understands. Overrides for other
// pi actions are ignored with a warning (task 005: unknown action 忽略).
var knownActions = func() map[Action]struct{} {
	actions := []Action{
		ActionEditorCursorUp, ActionEditorCursorDown, ActionEditorCursorLeft,
		ActionEditorCursorRight, ActionEditorCursorWordLeft, ActionEditorCursorWordRight,
		ActionEditorCursorLineStart, ActionEditorCursorLineEnd, ActionEditorPageUp,
		ActionEditorPageDown, ActionEditorDeleteCharBack, ActionEditorDeleteCharForward,
		ActionEditorDeleteWordBack, ActionEditorDeleteWordForward,
		ActionEditorDeleteToLineStart, ActionEditorDeleteToLineEnd,
		ActionEditorYank, ActionEditorUndo, ActionEditorHistorySearch,
		ActionInputNewLine, ActionInputSubmit, ActionInputTab,
		ActionSelectUp, ActionSelectDown, ActionSelectPageUp, ActionSelectPageDown,
		ActionSelectConfirm, ActionSelectCancel,
		ActionTranscriptPageUp, ActionTranscriptPageDown, ActionTranscriptTop,
		ActionTranscriptBottom,
		ActionInterrupt, ActionClear, ActionExit, ActionSuspend, ActionExternalEditor,
		ActionModelSelect, ActionModelForward, ActionModelBackward,
		ActionThinkingCycle, ActionThinkingToggle, ActionToolsExpand,
		ActionMessageCopy, ActionMessageFollow, ActionClipboardPasteImage, ActionSessionNew, ActionSessionResume,
		ActionSessionRename, ActionSessionTree, ActionSessionFork,
		ActionTreeFoldOrUp, ActionTreeUnfoldOrDown, ActionTreeEditLabel,
		ActionTreeFilterDefault, ActionTreeFilterNoTools, ActionTreeFilterUserOnly,
		ActionTreeFilterLabeledOnly, ActionTreeFilterAll, ActionTreeFilterCycleForward,
	}
	set := make(map[Action]struct{}, len(actions))
	for _, action := range actions {
		set[action] = struct{}{}
	}
	return set
}()
