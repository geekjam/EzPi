package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/geekjam/ezpi/internal/agent"
	"github.com/geekjam/ezpi/internal/keymap"
	"github.com/geekjam/ezpi/internal/pi"
	"github.com/geekjam/ezpi/internal/provider"
	"github.com/geekjam/ezpi/internal/text"
	"github.com/geekjam/ezpi/internal/tui/picker"
	"github.com/geekjam/ezpi/internal/tui/render"
)

// Runner is the agent loop as the TUI sees it. *agent.Agent implements it.
type Runner interface {
	Run(ctx context.Context, prompt string) (*agent.ResultEvent, error)
	RunWithImages(ctx context.Context, prompt string, images []agent.Image) (*agent.ResultEvent, error)
	SetOnEvent(handler func(agent.Event))
	Usage() pi.Usage
	Cost() (float64, bool)
	Turn() int
	ContextWindow() int
	ModelLabel() string
	ModelID() string
	ThinkingLevel() provider.ThinkingLevel
	Session() agent.SessionInfo
	Queue() *agent.Queue
	DisplayHistory() []pi.Message
	Tree() agent.TreeData
	NavigateTree(ctx context.Context, targetID string, curate bool) (agent.NavigateResult, error)
	SetLabel(targetID, label string) error
	SetSessionName(name string) error
	Close() error
}

// Meta describes the active session and model.
type Meta struct {
	Provider    string
	Model       string
	Thinking    string
	Cwd         string
	AgentDir    string
	SessionID   string
	SessionPath string
	MemoryDir   string
	ThemeName   string

	HideThinking      bool
	Extensions        bool
	CompactionEnabled bool
	StatusLine        bool
	CopyOnSelect      bool
	TreeFilterMode    string

	Trusted     bool
	ProjectRoot string
	TrustPath   string
	Themes      []string
	Skills      []SkillInfo
	Templates   []TemplateInfo
	MCPServers  []MCPServerInfo
}

// ReloadOptions selects the session and model for a rebuild.
type ReloadOptions struct {
	Provider   string
	Model      string
	Thinking   string
	NewSession bool
	ResumeID   string
	Fork       bool
	Name       string
}

// Attached is a prompt the host expanded: @path tokens replaced by <file>
// blocks and the images collected in token order (task 041).
type Attached struct {
	Text   string
	Images []agent.Image
}

// Host is the cli-owned bridge between the TUI and the agent runtime.
type Host interface {
	Meta() Meta
	Runner() Runner
	// Attach expands the @path tokens of a prompt: images become attachments,
	// text files are inlined. A missing path is an error.
	Attach(text string) (Attached, error)
	// ReadClipboardImage writes a clipboard image to a temporary PNG and
	// returns its path, or "" when the clipboard holds no image.
	ReadClipboardImage() (string, error)
	Models() []picker.ModelEntry
	Reload(opts ReloadOptions) (Runner, []pi.Message, Meta, error)
	SaveSetting(key, value string) error
	Sessions() ([]picker.SessionItem, error)
	DeleteSession(id string) error
	RenameSession(id, name string) error
	Export(path string) (string, error)
	EditText(text string) (string, error)
	OpenPath(path string) error
	CopyText(text string) error
	RunShell(ctx context.Context, command string) (string, int, error)
	Compact(ctx context.Context) error
	Trust(trusted bool) error
	Resources() (Resources, error)
	SkillInstructions(name string) (string, error)
	MCPTools(ctx context.Context, name string) ([]string, error)
}

// Options configure one interactive run.
type Options struct {
	Host     Host
	Meta     Meta
	Theme    *Theme
	Keys     *keymap.Map
	Startup  StartupOptions
	AskTrust bool
	Now      func() time.Time
	// Components presents extension components as an overlay; nil disables
	// pi.ui.custom in this run.
	Components *Components
}

// App is the Bubble Tea model of the interactive interface.
type App struct {
	host    Host
	meta    Meta
	theme   *Theme
	keys    *keymap.Map
	startup StartupOptions
	now     func() time.Time

	transcript *Transcript
	editor     *Editor
	status     Status

	width  int
	height int

	runner  Runner
	events  chan runMsg
	cancel  context.CancelFunc
	running bool

	runStart      time.Time
	activityStart time.Time
	bashCalls     int
	toolCalls     int
	spinner       *render.Spinner
	lastAssistant string

	completion         *Completion
	historySearchPos   int
	pendingShare       string
	shellCancel        context.CancelFunc
	overlay            overlayKind
	component          *componentOverlay
	componentPrev      overlayKind
	components         *Components
	modelPick          *picker.ModelPicker
	settings           *picker.Settings
	resume             *picker.Resume
	trustPick          *picker.List
	tree               *picker.Tree
	treeSummary        *picker.List
	treeTarget         string
	treeBusy           bool
	hotkeys            []string
	pendingTrustReload bool

	thinkingLevels []string
	models         []picker.ModelEntry

	showStatus bool
	quit       bool

	// Mouse text selection. View writes the render state; Update reads it.
	sel             selection
	copyOnSelect    bool
	copyNoticeGen   int
	selScrollGen    int
	selScrollActive bool

	// jumpHint is the hit box of the "jump to latest" pill. View writes it
	// while composing the separator row; Update reads it for mouse clicks.
	hintRow   int
	hintX     int
	hintW     int
	hintShown bool

	// componentTranscriptRows is the transcript region while a component is
	// docked at the bottom of the message area; View writes it so mouse
	// selection and block folding keep working above the dialog.
	componentTranscriptRows int
}

type overlayKind int

const (
	overlayNone overlayKind = iota
	overlayModel
	overlaySettings
	overlayResume
	overlayTrust
	overlayHotkeys
	overlayComponent
	overlayTree
	overlayTreeSummary
)

type runMsg struct {
	event *agent.Event
	err   error
	done  bool
}

type agentEventMsg struct{ event agent.Event }
type runDoneMsg struct{ err error }
type spinnerTickMsg struct{}
type shellDoneMsg struct {
	command string
	output  string
	code    int
	err     error
	silent  bool
	index   int
}

type reloadedMsg struct {
	runner  Runner
	history []pi.Message
	meta    Meta
	err     error
}

type resumeLoadedMsg struct {
	sessions []picker.SessionItem
	err      error
}

type trustDoneMsg struct {
	granted bool
	err     error
}

type resourcesMsg struct {
	resources Resources
	err       error
}

type skillLoadedMsg struct {
	name string
	body string
	args string
	err  error
}

type mcpToolsMsg struct {
	name  string
	tools []string
	err   error
}

// attachReadyMsg is the result of an asynchronous @path expansion.
type attachReadyMsg struct {
	text   string
	images []agent.Image
	raw    string
	shared bool
}

// attachDoneMsg reports a failed @path expansion: the editor keeps the raw
// text and nothing is sent.
type attachDoneMsg struct {
	err error
	raw string
}

// clipboardImageMsg is the result of reading an image from the clipboard.
type clipboardImageMsg struct {
	path string
	err  error
}

type pathDoneMsg struct{ err error }
type copyDoneMsg struct{ err error }

// treeNavigateMsg reports the result of one /tree navigation.
type treeNavigateMsg struct {
	target string
	result agent.NavigateResult
	err    error
}

// treeLabelMsg reports the result of one label write.
type treeLabelMsg struct {
	label string
	err   error
}

// selectionCopyMsg reports the clipboard result of a mouse selection.
type selectionCopyMsg struct {
	chars int
	err   error
}

// copyNoticeClearMsg expires a transient status-line notice.
type copyNoticeClearMsg struct{ gen int }

// selectionScrollTickMsg drives edge auto-scroll while dragging a selection.
type selectionScrollTickMsg struct{ gen int }

const (
	statusLines    = 2 // cwd + metrics
	maxCompletions = 5

	// minSeparatorActivityWidth is the narrowest working line that can share
	// the input border with the jump pill; below it the pill is dropped
	// (render.Spinner.Line clamps to the same width).
	minSeparatorActivityWidth = 30

	// doubleClickWindow mirrors pi's double-click interval.
	doubleClickWindow       = 500 * time.Millisecond
	selectionScrollInterval = 50 * time.Millisecond
	copyNoticeDuration      = 1500 * time.Millisecond

	// toolPreviewLimit is how much streaming output the TUI keeps for a running
	// tool: only the tail, because the folded block shows the last lines and
	// the authoritative (truncated) result replaces it at tool_end
	// (Standards.md §6 "流式").
	toolPreviewLimit = 64 << 10
)

// New builds the interactive model.
func New(opts Options) *App {
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	theme := opts.Theme
	if theme == nil {
		theme = SystemTheme()
	}
	keys := opts.Keys
	if keys == nil {
		keys = keymap.New(keymap.Defaults(""), nil)
	}
	app := &App{
		host:         opts.Host,
		meta:         opts.Meta,
		theme:        theme,
		keys:         keys,
		startup:      opts.Startup,
		now:          now,
		transcript:   NewTranscript(theme),
		editor:       NewEditor(),
		spinner:      render.NewSpinner(agent.ActivityWorking),
		showStatus:   true,
		copyOnSelect: opts.Meta.CopyOnSelect,
		components:   opts.Components,
	}
	app.transcript.SetKeyExpand(keys.Key(keymap.ActionToolsExpand))
	app.transcript.SetHideThinking(opts.Meta.HideThinking)
	if opts.Host != nil {
		app.runner = opts.Host.Runner()
		app.models = opts.Host.Models()
	}
	app.thinkingLevels = thinkingLevelNames()
	app.status = Status{
		Cwd:           opts.Meta.Cwd,
		Provider:      opts.Meta.Provider,
		Model:         opts.Meta.Model,
		Thinking:      opts.Meta.Thinking,
		ContextWindow: app.contextWindow(),
	}
	for _, line := range opts.Startup.Header() {
		app.transcript.Add(&Entry{Kind: EntryHeader, Text: text.SanitizeLine(line)})
	}
	if opts.AskTrust {
		list := picker.NewList("Trust this directory?")
		list.Width = 72
		list.Height = 3
		list.SetItems([]picker.Item{
			{ID: "trust", Label: "Trust and remember", Description: opts.Meta.ProjectRoot},
			{ID: "deny", Label: "Don't trust", Description: "project resources stay disabled"},
			{ID: "later", Label: "Not now", Description: "ask again next time"},
		})
		app.trustPick = list
		app.overlay = overlayTrust
	}
	return app
}

func containsAction(actions []keymap.Action, want keymap.Action) bool {
	for _, action := range actions {
		if action == want {
			return true
		}
	}
	return false
}

func thinkingLevelNames() []string {
	levels := provider.ThinkingLevels()
	names := make([]string, len(levels))
	for i, level := range levels {
		names[i] = string(level)
	}
	return names
}

// Init implements tea.Model.
func (a *App) Init() tea.Cmd {
	if a.components != nil {
		return tea.Batch(a.components.next(), a.components.nextNotice())
	}
	return nil
}

// Update implements tea.Model.
func (a *App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		a.resize(msg.Width, msg.Height)
		if a.overlay == overlayComponent && a.component != nil {
			a.renderComponent()
		}
		return a, nil
	case tea.KeyPressMsg:
		return a, a.handleKey(msg)
	case tea.PasteMsg:
		if a.overlay == overlayComponent && a.component != nil {
			if a.component.paste(msg.Content) {
				a.finishComponent()
			} else {
				a.renderComponent()
			}
			return a, nil
		}
		a.editor.Paste(msg.Content)
		a.refreshCompletion()
		return a, nil
	case tea.MouseWheelMsg:
		if msg.Mouse().Button == tea.MouseWheelUp {
			a.transcript.ScrollLines(-3)
		} else {
			a.transcript.ScrollLines(3)
		}
		return a, nil
	case tea.MouseClickMsg:
		return a, a.mouseClickSelection(msg.Mouse())
	case tea.MouseMotionMsg:
		return a, a.mouseMotionSelection(msg.Mouse())
	case tea.MouseReleaseMsg:
		return a, a.mouseReleaseSelection(msg.Mouse())
	case selectionScrollTickMsg:
		return a, a.applySelectionScrollTick(msg)
	case selectionCopyMsg:
		return a, a.applySelectionCopy(msg)
	case copyNoticeClearMsg:
		if msg.gen == a.copyNoticeGen {
			a.status.Notice = ""
		}
		return a, nil
	case agentEventMsg:
		a.applyEvent(msg.event)
		return a, waitForRunMsg(a.events)
	case runDoneMsg:
		a.finishRun(msg.err)
		return a, nil
	case spinnerTickMsg:
		if a.running {
			a.spinner.Advance()
			return a, tickSpinner()
		}
		return a, nil
	case shellDoneMsg:
		return a, a.applyShellDone(msg)
	case reloadedMsg:
		return a, a.applyReload(msg)
	case externalEditorMsg:
		if msg.err != nil {
			a.note("editor failed: " + msg.err.Error())
			return a, nil
		}
		a.editor.SetText(msg.text)
		a.refreshCompletion()
		return a, nil
	case compactDoneMsg:
		if msg.err != nil {
			a.note("compaction failed: " + msg.err.Error())
		} else {
			a.note("context compacted")
		}
		return a, nil
	case exportDoneMsg:
		if msg.err != nil {
			a.note("export failed: " + msg.err.Error())
		} else {
			a.note("exported to " + msg.path)
		}
		return a, nil
	case resumeLoadedMsg:
		if msg.err != nil {
			a.note("cannot list sessions: " + msg.err.Error())
			a.closeOverlay()
			return a, nil
		}
		if len(msg.sessions) == 0 {
			a.note("no saved sessions")
			a.closeOverlay()
			return a, nil
		}
		a.resume = picker.NewResume(msg.sessions)
		a.overlay = overlayResume
		return a, nil
	case trustDoneMsg:
		if msg.err != nil {
			a.note("trust failed: " + msg.err.Error())
			return a, nil
		}
		a.pendingTrustReload = msg.granted
		return a, a.loadResourcesCmd()
	case resourcesMsg:
		return a, a.applyResources(msg)
	case skillLoadedMsg:
		if msg.err != nil {
			a.note("cannot load skill " + msg.name + ": " + msg.err.Error())
			return a, nil
		}
		text := msg.body
		if strings.TrimSpace(msg.args) != "" {
			text += "\n\n" + msg.args
		}
		return a, a.startRun(text, nil, true)
	case attachReadyMsg:
		return a, a.applyAttached(msg)
	case attachDoneMsg:
		a.note("error: " + msg.err.Error())
		a.editor.SetText(msg.raw)
		a.refreshCompletion()
		return a, nil
	case clipboardImageMsg:
		if msg.err != nil || msg.path == "" {
			return a, nil
		}
		token := "@" + msg.path
		if strings.ContainsAny(msg.path, " 	") {
			token = "@\"" + msg.path + "\""
		}
		a.editor.Insert(token + " ")
		a.refreshCompletion()
		return a, nil
	case mcpToolsMsg:
		if msg.err != nil {
			a.note("mcp " + msg.name + ": " + msg.err.Error())
			return a, nil
		}
		if len(msg.tools) == 0 {
			a.note(msg.name + ": no tools")
			return a, nil
		}
		a.note(msg.name + ":\n  " + strings.Join(msg.tools, "\n  "))
		return a, nil
	case componentMsg:
		if msg.req == nil {
			return a, nil
		}
		attention := a.mountComponent(msg.req)
		cmds := []tea.Cmd{a.components.next(), a.components.nextNotice()}
		if attention {
			// Ring the terminal bell once when a component asks for attention
			// (the ask dialog does), so a prompt is noticed in another window.
			cmds = append(cmds, tea.Printf("\a"))
		}
		return a, tea.Batch(cmds...)
	case notifyMsg:
		a.note(msg.text)
		return a, a.components.nextNotice()
	case pathDoneMsg:
		if msg.err != nil {
			a.note("cannot open editor: " + msg.err.Error())
		}
		return a, nil
	case copyDoneMsg:
		if msg.err != nil {
			a.note("copy failed: " + msg.err.Error())
		} else {
			a.note("copied the last reply")
		}
		return a, nil
	case treeNavigateMsg:
		a.treeBusy = false
		if msg.err != nil {
			if errors.Is(msg.err, agent.ErrAlreadyThere) {
				a.note("already at this point")
			} else {
				a.note("navigate failed: " + msg.err.Error())
			}
			return a, nil
		}
		a.closeOverlay()
		if a.runner != nil {
			a.rebuildTranscript(a.runner.DisplayHistory())
		}
		if strings.TrimSpace(a.editor.Text()) == "" && msg.result.EditorText != "" {
			a.editor.SetText(msg.result.EditorText)
			a.refreshCompletion()
		}
		if msg.result.Curated {
			a.note("curated the branch into " + filepath.Base(msg.result.Page))
		} else {
			a.note("moved to selected point")
		}
		a.refreshStatus()
		return a, nil
	case treeLabelMsg:
		if msg.err != nil {
			a.note("label failed: " + msg.err.Error())
		} else if msg.label == "" {
			a.note("label removed")
		} else {
			a.note("labeled " + msg.label)
		}
		return a, nil
	}
	return a, nil
}

// View implements tea.Model.
func (a *App) View() tea.View {
	width := a.width
	height := a.height
	if width <= 0 || height <= 0 {
		view := tea.NewView("")
		view.AltScreen = true
		return view
	}

	var editorLines []string
	cursorRow, cursorCol := 0, 0
	if a.overlay != overlayComponent {
		editorLines, cursorRow, cursorCol = a.editor.Render()
	}
	editorHeight := len(editorLines)
	if editorHeight > editorMaxRows {
		offset := 0
		if cursorRow >= editorMaxRows {
			offset = cursorRow - editorMaxRows + 1
		}
		editorLines = editorLines[offset : offset+editorMaxRows]
		cursorRow -= offset
	}

	completionLines := a.completionLines(width)
	statusHeight := 0
	if a.showStatus {
		statusHeight = statusLines
	}
	transcriptHeight := height - editorHeight - len(completionLines) - statusHeight - 1
	if transcriptHeight < 1 {
		transcriptHeight = 1
	}

	var lines []string
	if a.overlay == overlayComponent && a.component != nil {
		// A component shares the message area with the transcript: the output
		// stays readable and scrollable while a dialog is open (§9.1).
		lines = a.componentLines(width, transcriptHeight)
	} else {
		a.transcript.SetSize(width, transcriptHeight)
		if a.overlay != overlayNone {
			a.sel.clear()
			lines = a.overlayLines(width, transcriptHeight)
		} else {
			visible, first := a.transcript.VisibleLines()
			for i, line := range visible {
				lines = append(lines, a.highlightLine(line, first+i))
			}
			// Pin the editor and status line to the bottom of the screen.
			for len(lines) < transcriptHeight {
				lines = append(lines, "")
			}
		}
	}
	cursorY := -1
	lines = append(lines, completionLines...)
	detached := (a.overlay == overlayNone || a.overlay == overlayComponent) && !a.transcript.Follow()
	separator, hintX, hintW, hintShown := a.separatorLine(width, detached)
	a.hintX, a.hintW, a.hintShown = hintX, hintW, hintShown
	if hintShown {
		a.hintRow = len(lines)
	} else {
		a.hintRow = -1
	}
	lines = append(lines, separator)
	if a.overlay == overlayNone {
		cursorY = len(lines) + cursorRow
	}
	lines = append(lines, editorLines...)
	if a.showStatus {
		lines = append(lines, FormatCwd(a.status, width, a.theme))
		lines = append(lines, FormatStatus(a.status, width, a.theme))
	}
	lines = clampViewLines(lines, width)

	view := tea.NewView(strings.Join(lines, "\n"))
	view.AltScreen = true
	view.MouseMode = tea.MouseModeCellMotion
	if cursorY >= 0 && cursorY < len(lines) {
		view.Cursor = tea.NewCursor(cursorCol, cursorY)
	}
	return view
}

// styleReset ends a styled line so a missing or truncated reset cannot bleed
// the last color into the next row.
const styleReset = "\x1b[0m"

// clampViewLines is the exit invariant of the whole frame: every line is
// sanitized (keeping SGR color), hard-cut to the terminal width, and closed
// with a reset. The entry-side sanitizing in the renderers is the first line of
// defense; this pass catches any new path that forgets it, because one hostile
// byte in one line is enough to garble the frame (Standards.md §9.2).
func clampViewLines(lines []string, width int) []string {
	for i, line := range lines {
		line = text.SanitizeStyledLine(line)
		if width > 0 && text.Width(line) > width {
			line = text.Truncate(line, width, "")
		}
		if strings.ContainsRune(line, 0x1b) && !strings.HasSuffix(line, styleReset) {
			line += styleReset
		}
		lines[i] = line
	}
	return lines
}

// separatorLine renders the input area's top border. While a run is active the
// working line moves into this border, so the activity costs no extra screen
// row; when the transcript is scrolled away from the tail the "jump to
// latest" pill keeps the right edge and the elapsed time is dropped
// (Standards.md §9.1). A terminal too narrow for both falls back to a
// full-width working line without the pill. The elapsed time measures the
// current activity, not the whole run: activityElapsed resets on every phrase
// change, so thinking and each command get their own count.
func (a *App) separatorLine(width int, detached bool) (line string, x, w int, shown bool) {
	if a.running {
		if detached {
			if pill, pillX, pillW, ok := a.jumpPill(width); ok {
				activity := a.spinner.Line(a.theme, width-pillW, 0)
				if width-pillW >= minSeparatorActivityWidth && text.Width(activity) == width-pillW {
					return activity + pill, pillX, pillW, true
				}
			}
		}
		return a.spinner.Line(a.theme, width, a.activityElapsed()), 0, 0, false
	}
	if detached {
		return a.jumpHint(width)
	}
	return a.theme.Fg("borderMuted", strings.Repeat("─", width)), 0, 0, false
}

// jumpPill renders the "jump to latest" pill for the separator row while the
// transcript is scrolled away from the tail (pi's scrollToEndIndicator). It
// also reports the pill's hit box so Update can turn a click into
// ScrollToBottom. A terminal too narrow for the pill reports shown=false.
func (a *App) jumpPill(width int) (pill string, x, w int, shown bool) {
	key := "ctrl+end"
	if a.keys != nil {
		key = a.keys.Key(keymap.ActionTranscriptBottom)
	}
	label := " ↓ Jump to latest message"
	if key != "" {
		label += " · " + key
	}
	label += " "
	pill = a.theme.Bg("selectedBg", a.theme.Fg("text", label))
	w = text.Width(pill)
	if w >= width {
		return "", 0, 0, false
	}
	return pill, width - w, w, true
}

// jumpHint renders the idle separator row with the pill right-aligned. Narrow
// terminals fall back to a plain separator.
func (a *App) jumpHint(width int) (line string, x, w int, shown bool) {
	pill, x, w, shown := a.jumpPill(width)
	dashes := func(n int) string {
		if n <= 0 {
			return ""
		}
		return a.theme.Fg("borderMuted", strings.Repeat("─", n))
	}
	if !shown {
		return dashes(width), 0, 0, false
	}
	return dashes(width-w) + pill, x, w, true
}

func (a *App) resize(width, height int) {
	a.width = width
	a.height = height
	editorWidth := width - 1
	if editorWidth < 10 {
		editorWidth = 10
	}
	a.editor.SetWidth(editorWidth)
}

func (a *App) completionLines(width int) []string {
	if !a.completion.Visible() {
		return nil
	}
	items := a.completion.Items
	start := 0
	if a.completion.Index >= maxCompletions {
		start = a.completion.Index - maxCompletions + 1
	}
	end := start + maxCompletions
	if end > len(items) {
		end = len(items)
	}
	lines := make([]string, 0, end-start)
	for i := start; i < end; i++ {
		item := items[i]
		label := item.Label
		if item.Description != "" {
			label += "  " + a.theme.Fg("dim", item.Description)
		}
		if i == a.completion.Index {
			lines = append(lines, a.theme.Fg("accent", "❯ "+item.Label))
			if item.Description != "" {
				lines[len(lines)-1] += "  " + a.theme.Fg("dim", item.Description)
			}
		} else {
			lines = append(lines, "  "+label)
		}
	}
	return lines
}

func (a *App) overlayLines(width, height int) []string {
	var content string
	switch a.overlay {
	case overlayComponent:
		if a.component == nil {
			break
		}
		lines := a.component.lines
		if len(lines) > height {
			lines = lines[:height]
		}
		for len(lines) < height {
			lines = append(lines, "")
		}
		return lines
	case overlayModel:
		a.modelPick.SetSize(min(width-4, 70), min(height-4, 16))
		content = a.modelPick.View(a.theme)
	case overlaySettings:
		a.settings.SetSize(min(width-4, 70), min(height-4, 10))
		content = a.settings.View(a.theme)
	case overlayResume:
		a.resume.SetSize(min(width-4, 80), min(height-4, 16))
		content = a.resume.View(a.theme)
	case overlayTrust:
		a.trustPick.Width = min(width-4, 72)
		content = a.trustPick.View(a.theme) + "\n" + a.theme.Fg("dim", "  project resources: instructions, skills, prompts, themes")
	case overlayHotkeys:
		content = a.hotkeysView()
	case overlayTree:
		if a.tree != nil {
			a.tree.SetSize(min(width-4, 100), height)
			content = a.tree.View(a.theme)
		}
	case overlayTreeSummary:
		if a.treeSummary != nil {
			a.treeSummary.Width = min(width-4, 76)
			a.treeSummary.Height = min(height-4, 4)
			content = a.treeSummary.View(a.theme)
		}
	}
	lines := strings.Split(content, "\n")
	if len(lines) > height {
		lines = lines[:height]
	}
	for len(lines) < height {
		lines = append(lines, "")
	}
	return lines
}

func (a *App) hotkeysView() string {
	var sb strings.Builder
	sb.WriteString(a.theme.Fg("borderAccent", "Keyboard shortcuts") + "\n")
	for _, binding := range a.keys.Bindings() {
		if len(binding.Keys) == 0 {
			continue
		}
		sb.WriteString(fmt.Sprintf("  %-24s %s\n", strings.Join(binding.Keys, ", "), binding.Action))
	}
	sb.WriteString(a.theme.Fg("dim", "\npress any key to close"))
	return strings.TrimRight(sb.String(), "\n")
}

func (a *App) handleKey(msg tea.KeyPressMsg) tea.Cmd {
	actions := a.keys.ActionsFor(msg)
	// Esc drops a mouse selection first but keeps its normal meaning (cancel
	// the run, close a picker); the key is never swallowed.
	if containsAction(actions, keymap.ActionSelectCancel) || containsAction(actions, keymap.ActionInterrupt) {
		a.sel.clear()
	}
	if a.overlay != overlayNone {
		return a.handleOverlay(actions, msg)
	}
	if a.completion.Visible() {
		switch {
		case containsAction(actions, keymap.ActionSelectUp):
			a.completion.Move(-1)
			return nil
		case containsAction(actions, keymap.ActionSelectDown):
			a.completion.Move(1)
			return nil
		case containsAction(actions, keymap.ActionSelectCancel), containsAction(actions, keymap.ActionInterrupt):
			a.completion = nil
			return nil
		case containsAction(actions, keymap.ActionInputSubmit), containsAction(actions, keymap.ActionSelectConfirm):
			// An exact match means the prompt is already complete: pressing
			// enter again runs it (commands) or sends it (@file).
			if a.completionExact() {
				a.completion = nil
				return a.submit()
			}
			return a.applyCompletion()
		case containsAction(actions, keymap.ActionInputTab):
			return a.applyCompletion()
		}
	}
	for _, action := range actions {
		if cmd, handled := a.dispatch(action, msg); handled {
			if action != keymap.ActionEditorHistorySearch {
				a.historySearchPos = 0
			}
			return cmd
		}
	}
	key := msg.Key()
	if key.Text == "?" && a.editor.IsEmpty() {
		a.overlay = overlayHotkeys
		return nil
	}
	if key.Text != "" && !key.Mod.Contains(tea.ModCtrl) && !key.Mod.Contains(tea.ModAlt) {
		a.historySearchPos = 0
		a.editor.Insert(key.Text)
		a.refreshCompletion()
	}
	return nil
}

func (a *App) dispatch(action keymap.Action, msg tea.KeyPressMsg) (tea.Cmd, bool) {
	switch action {
	case keymap.ActionInputSubmit:
		return a.submit(), true
	case keymap.ActionInputNewLine:
		a.editor.NewLine()
		a.refreshCompletion()
		return nil, true
	case keymap.ActionInputTab:
		a.editor.Insert("  ")
		a.refreshCompletion()
		return nil, true
	case keymap.ActionEditorCursorLeft:
		a.editor.MoveLeft()
		a.refreshCompletion()
		return nil, true
	case keymap.ActionEditorCursorRight:
		a.editor.MoveRight()
		a.refreshCompletion()
		return nil, true
	case keymap.ActionEditorCursorUp:
		if a.editor.MoveUp() {
			a.refreshCompletion()
			return nil, true
		}
		if a.editor.HistoryPrev() {
			a.refreshCompletion()
			return nil, true
		}
		return nil, false
	case keymap.ActionEditorCursorDown:
		if a.editor.MoveDown() {
			a.refreshCompletion()
			return nil, true
		}
		if a.editor.HistoryNext() {
			a.refreshCompletion()
			return nil, true
		}
		return nil, false
	case keymap.ActionEditorCursorLineStart:
		a.editor.MoveLineStart()
		a.refreshCompletion()
		return nil, true
	case keymap.ActionEditorCursorLineEnd:
		a.editor.MoveLineEnd()
		a.refreshCompletion()
		return nil, true
	case keymap.ActionEditorCursorWordLeft:
		a.editor.MoveWordLeft()
		return nil, true
	case keymap.ActionEditorCursorWordRight:
		a.editor.MoveWordRight()
		return nil, true
	case keymap.ActionEditorDeleteCharBack:
		a.editor.Backspace()
		a.refreshCompletion()
		return nil, true
	case keymap.ActionEditorDeleteCharForward:
		a.editor.Delete()
		a.refreshCompletion()
		return nil, true
	case keymap.ActionEditorDeleteWordBack:
		a.editor.DeleteWordBackward()
		a.refreshCompletion()
		return nil, true
	case keymap.ActionEditorDeleteWordForward:
		a.editor.DeleteWordForward()
		a.refreshCompletion()
		return nil, true
	case keymap.ActionEditorDeleteToLineStart:
		a.editor.DeleteToLineStart()
		a.refreshCompletion()
		return nil, true
	case keymap.ActionEditorDeleteToLineEnd:
		a.editor.DeleteToLineEnd()
		a.refreshCompletion()
		return nil, true
	case keymap.ActionEditorYank:
		a.editor.Yank()
		a.refreshCompletion()
		return nil, true
	case keymap.ActionEditorUndo:
		a.editor.Undo()
		a.refreshCompletion()
		return nil, true
	case keymap.ActionEditorHistorySearch:
		a.searchHistory()
		return nil, true
	case keymap.ActionInterrupt:
		if a.running && a.cancel != nil {
			a.cancel()
			a.transcript.Add(&Entry{Kind: EntryNote, Text: "interrupting…"})
		}
		if a.shellCancel != nil {
			a.shellCancel()
			a.shellCancel = nil
		}
		return nil, true
	case keymap.ActionClear:
		if !a.editor.IsEmpty() {
			a.editor.Clear()
			a.completion = nil
			return nil, true
		}
		a.quit = true
		return tea.Quit, true
	case keymap.ActionExit:
		if a.editor.IsEmpty() {
			a.quit = true
			return tea.Quit, true
		}
		a.editor.Delete()
		return nil, true
	case keymap.ActionToolsExpand:
		a.transcript.ToggleAll()
		return nil, true
	case keymap.ActionThinkingToggle:
		a.transcript.ToggleKind(EntryThinking)
		return nil, true
	case keymap.ActionTranscriptPageUp:
		a.transcript.ScrollPage(-1)
		return nil, true
	case keymap.ActionTranscriptPageDown:
		a.transcript.ScrollPage(1)
		return nil, true
	case keymap.ActionTranscriptTop:
		a.transcript.ScrollToTop()
		return nil, true
	case keymap.ActionTranscriptBottom:
		a.transcript.ScrollToBottom()
		return nil, true
	case keymap.ActionModelSelect:
		a.openModelPicker()
		return nil, true
	case keymap.ActionModelForward:
		return a.cycleModel(1), true
	case keymap.ActionModelBackward:
		return a.cycleModel(-1), true
	case keymap.ActionThinkingCycle:
		return a.cycleThinking(1), true
	case keymap.ActionMessageCopy:
		// pi copies the active selection only when copy-on-select is off;
		// otherwise ctrl+x stays bound to the last assistant reply.
		if !a.copyOnSelect {
			if text := a.selectedText(); text != "" {
				return a.copySelectionCmd(text), true
			}
		}
		return a.copyLast(), true
	case keymap.ActionMessageFollow:
		text := strings.TrimSpace(a.editor.ExpandedText())
		if text == "" {
			return nil, true
		}
		if a.runner != nil && a.running {
			a.runner.Queue().Push(text)
			a.editor.Clear()
			a.transcript.Add(&Entry{Kind: EntryNote, Text: "queued follow-up"})
			return nil, true
		}
		return a.submit(), true
	case keymap.ActionClipboardPasteImage:
		return a.pasteImage(), true
	case keymap.ActionExternalEditor:
		return a.externalEditor(), true
	case keymap.ActionSessionNew:
		return a.reload(ReloadOptions{NewSession: true}), true
	case keymap.ActionSessionResume:
		return a.openResumePicker(), true
	case keymap.ActionSessionRename:
		return a.executeCommand("name", ""), true
	case keymap.ActionSessionTree:
		return a.openTree(), true
	}
	return nil, false
}

func (a *App) handleOverlay(actions []keymap.Action, msg tea.KeyPressMsg) tea.Cmd {
	key := msg.Key()
	contains := func(want keymap.Action) bool {
		for _, action := range actions {
			if action == want {
				return true
			}
		}
		return false
	}
	// A component owns every keystroke while it is mounted: its own onKey
	// decides what the key means (Standards.md §9.3).
	if a.overlay == overlayComponent {
		return a.handleComponentKey(msg)
	}
	if a.overlay == overlayTrust {
		switch {
		case contains(keymap.ActionSelectCancel) || key.Code == tea.KeyEscape:
			a.closeOverlay()
			return nil
		case contains(keymap.ActionSelectUp):
			a.trustPick.Move(-1)
			return nil
		case contains(keymap.ActionSelectDown):
			a.trustPick.Move(1)
			return nil
		case contains(keymap.ActionSelectConfirm), key.Code == tea.KeyEnter:
			item, ok := a.trustPick.Selected()
			if !ok {
				return nil
			}
			a.closeOverlay()
			switch item.ID {
			case "trust":
				return a.trustSelected(true)
			case "deny":
				return a.trustSelected(false)
			}
			return nil
		}
		return nil
	}
	if a.overlay == overlayHotkeys {
		a.overlay = overlayNone
		return nil
	}
	if a.overlay == overlayTree {
		return a.handleTreeKey(actions, msg)
	}
	if a.overlay == overlayTreeSummary {
		return a.handleTreeSummaryKey(actions, msg)
	}
	if a.resume != nil && a.resume.Renaming() {
		switch {
		case contains(keymap.ActionSelectCancel) || key.Code == tea.KeyEscape:
			a.resume.CancelRename()
			return nil
		case contains(keymap.ActionSelectConfirm) || key.Code == tea.KeyEnter:
			id, name := a.resume.CommitRename()
			if id != "" {
				if err := a.host.RenameSession(id, name); err != nil {
					a.note("rename failed: " + err.Error())
				} else {
					a.note("renamed session to " + name)
				}
			}
			return nil
		case key.Code == tea.KeyBackspace:
			text := a.resume.RenameText()
			if text != "" {
				runes := []rune(text)
				a.resume.SetRenameText(string(runes[:len(runes)-1]))
			}
			return nil
		}
		if key.Text != "" {
			a.resume.SetRenameText(a.resume.RenameText() + key.Text)
		}
		return nil
	}
	switch {
	case contains(keymap.ActionSelectCancel):
		a.closeOverlay()
		return nil
	case contains(keymap.ActionSelectUp):
		a.overlayMove(-1)
		return nil
	case contains(keymap.ActionSelectDown):
		a.overlayMove(1)
		return nil
	case key.Code == tea.KeyLeft:
		return a.overlayAdjust(-1)
	case key.Code == tea.KeyRight:
		return a.overlayAdjust(1)
	case contains(keymap.ActionSelectConfirm):
		return a.overlayConfirm()
	case key.Code == 'r' && key.Mod.Contains(tea.ModCtrl) && a.overlay == overlayResume:
		a.resume.BeginRename()
		return nil
	case key.Code == 'd' && key.Mod.Contains(tea.ModCtrl) && a.overlay == overlayResume:
		if session, ok := a.resume.Selected(); ok {
			if err := a.host.DeleteSession(session.ID); err != nil {
				a.note("delete failed: " + err.Error())
				return nil
			}
			a.resume.DeleteSelected()
			a.note("deleted session " + session.ID)
		}
		return nil
	}
	return nil
}

func (a *App) overlayMove(delta int) {
	switch a.overlay {
	case overlayModel:
		a.modelPick.Move(delta)
	case overlaySettings:
		a.settings.Move(delta)
	case overlayResume:
		a.resume.Move(delta)
	case overlayTrust:
		a.trustPick.Move(delta)
	}
}

func (a *App) overlayAdjust(delta int) tea.Cmd {
	switch a.overlay {
	case overlayModel:
		a.modelPick.CycleThinking(delta)
	case overlaySettings:
		key, value := a.settings.Cycle(delta)
		if key != "" {
			return a.applySetting(key, value)
		}
	}
	return nil
}

func (a *App) overlayConfirm() tea.Cmd {
	switch a.overlay {
	case overlayModel:
		entry, ok := a.modelPick.Selected()
		if !ok {
			return nil
		}
		thinking := a.modelPick.Thinking()
		a.closeOverlay()
		return a.reload(ReloadOptions{Provider: entry.Provider, Model: entry.Model, Thinking: thinking})
	case overlaySettings:
		key, value := a.settings.Cycle(1)
		if key != "" {
			return a.applySetting(key, value)
		}
		return nil
	case overlayResume:
		session, ok := a.resume.Selected()
		if !ok {
			return nil
		}
		a.closeOverlay()
		return a.reload(ReloadOptions{ResumeID: session.Path})
	}
	return nil
}

func (a *App) closeOverlay() {
	if a.component != nil {
		a.component.req.finish(nil)
		a.component = nil
	}
	a.overlay = overlayNone
	a.componentPrev = overlayNone
	a.modelPick = nil
	a.settings = nil
	a.resume = nil
	a.trustPick = nil
	a.tree = nil
	a.treeSummary = nil
	a.treeTarget = ""
	a.treeBusy = false
}

// openTree shows the session tree overlay. Running turns refuse to open it:
// navigation rewrites context.json and would race the active request.
func (a *App) openTree() tea.Cmd {
	if a.running {
		a.note("wait for the current response to finish")
		return nil
	}
	if a.runner == nil {
		a.note("no agent configured")
		return nil
	}
	data := a.runner.Tree()
	if len(data.Entries) == 0 {
		a.note("no session tree yet")
		return nil
	}
	a.tree = picker.NewTree(data.Entries, data.LeafID, data.Labels, a.meta.TreeFilterMode)
	a.overlay = overlayTree
	return nil
}

// handleTreeKey routes keys while the tree overlay is open (Standards.md §9.3:
// app.tree.* actions are consumed only here, never by the global dispatcher).
func (a *App) handleTreeKey(actions []keymap.Action, msg tea.KeyPressMsg) tea.Cmd {
	key := msg.Key()
	contains := func(want keymap.Action) bool {
		for _, action := range actions {
			if action == want {
				return true
			}
		}
		return false
	}
	if a.tree == nil {
		a.closeOverlay()
		return nil
	}
	if a.treeBusy {
		return nil
	}
	if a.tree.Renaming() {
		switch {
		case contains(keymap.ActionSelectCancel) || key.Code == tea.KeyEscape:
			a.tree.CancelLabel()
		case contains(keymap.ActionSelectConfirm) || key.Code == tea.KeyEnter:
			return a.commitTreeLabel()
		case key.Code == tea.KeyBackspace:
			text := a.tree.LabelText()
			if text != "" {
				runes := []rune(text)
				a.tree.SetLabelText(string(runes[:len(runes)-1]))
			}
		default:
			if key.Text != "" && !key.Mod.Contains(tea.ModCtrl) {
				a.tree.SetLabelText(a.tree.LabelText() + key.Text)
			}
		}
		return nil
	}
	switch {
	case contains(keymap.ActionSelectCancel) || key.Code == tea.KeyEscape:
		if a.tree.ClearSearch() {
			return nil
		}
		a.closeOverlay()
	case contains(keymap.ActionSelectUp):
		a.tree.Move(-1)
	case contains(keymap.ActionSelectDown):
		a.tree.Move(1)
	case contains(keymap.ActionSelectPageUp), contains(keymap.ActionTranscriptPageUp), key.Code == tea.KeyPgUp:
		a.tree.Page(-1)
	case contains(keymap.ActionSelectPageDown), contains(keymap.ActionTranscriptPageDown), key.Code == tea.KeyPgDown:
		a.tree.Page(1)
	case contains(keymap.ActionTreeFoldOrUp), key.Code == tea.KeyLeft:
		a.tree.FoldOrUp()
	case contains(keymap.ActionTreeUnfoldOrDown), key.Code == tea.KeyRight:
		a.tree.UnfoldOrDown()
	case contains(keymap.ActionTreeFilterDefault):
		a.tree.SetFilter(picker.TreeFilterDefault)
	case contains(keymap.ActionTreeFilterNoTools):
		a.tree.SetFilter(toggleTreeFilter(a.tree.Filter(), picker.TreeFilterNoTools))
	case contains(keymap.ActionTreeFilterUserOnly):
		a.tree.SetFilter(toggleTreeFilter(a.tree.Filter(), picker.TreeFilterUserOnly))
	case contains(keymap.ActionTreeFilterLabeledOnly):
		a.tree.SetFilter(toggleTreeFilter(a.tree.Filter(), picker.TreeFilterLabeledOnly))
	case contains(keymap.ActionTreeFilterAll):
		a.tree.SetFilter(toggleTreeFilter(a.tree.Filter(), picker.TreeFilterAll))
	case contains(keymap.ActionTreeFilterCycleForward):
		a.tree.CycleFilter(1)
	case contains(keymap.ActionTreeEditLabel):
		a.tree.BeginLabel()
	case contains(keymap.ActionEditorDeleteCharBack), key.Code == tea.KeyBackspace:
		a.tree.BackspaceSearch()
	case contains(keymap.ActionSelectConfirm):
		return a.confirmTree()
	default:
		if key.Text != "" && !key.Mod.Contains(tea.ModCtrl) && !key.Mod.Contains(tea.ModAlt) {
			a.tree.AppendSearch(key.Text)
		}
	}
	return nil
}

// handleTreeSummaryKey resolves the second question: keep the abandoned branch
// as-is or curate it into a memory page. Esc returns to the tree with the
// selection intact.
func (a *App) handleTreeSummaryKey(actions []keymap.Action, msg tea.KeyPressMsg) tea.Cmd {
	key := msg.Key()
	contains := func(want keymap.Action) bool {
		for _, action := range actions {
			if action == want {
				return true
			}
		}
		return false
	}
	switch {
	case contains(keymap.ActionSelectCancel) || key.Code == tea.KeyEscape:
		a.overlay = overlayTree
		return nil
	case contains(keymap.ActionSelectUp):
		if a.treeSummary != nil {
			a.treeSummary.Move(-1)
		}
	case contains(keymap.ActionSelectDown):
		if a.treeSummary != nil {
			a.treeSummary.Move(1)
		}
	case contains(keymap.ActionSelectConfirm), key.Code == tea.KeyEnter:
		if a.treeSummary == nil {
			return nil
		}
		item, ok := a.treeSummary.Selected()
		if !ok {
			return nil
		}
		target := a.treeTarget
		a.treeSummary = nil
		a.overlay = overlayTree
		return a.navigateTree(target, item.ID == "curate")
	}
	return nil
}

func (a *App) confirmTree() tea.Cmd {
	if a.tree == nil {
		return nil
	}
	entry, ok := a.tree.Selected()
	if !ok {
		return nil
	}
	if entry.ID == a.tree.LeafID() {
		a.note("already at this point")
		return nil
	}
	list := picker.NewList("Leave this branch?")
	list.Width = 76
	list.Height = 3
	list.SetItems([]picker.Item{
		{ID: "none", Label: "No summary", Description: "move to the selected point"},
		{
			ID: "curate", Label: "Curate the branch into a memory page",
			Description: "write a memory page and link it with a pointer",
		},
	})
	a.treeSummary = list
	a.treeTarget = entry.ID
	a.overlay = overlayTreeSummary
	return nil
}

func (a *App) navigateTree(target string, curate bool) tea.Cmd {
	if a.runner == nil {
		a.closeOverlay()
		return nil
	}
	if curate {
		a.note("curating branch…")
	}
	a.treeBusy = true
	runner := a.runner
	return func() tea.Msg {
		result, err := runner.NavigateTree(context.Background(), target, curate)
		return treeNavigateMsg{target: target, result: result, err: err}
	}
}

func (a *App) commitTreeLabel() tea.Cmd {
	if a.tree == nil || a.runner == nil {
		return nil
	}
	id, label := a.tree.CommitLabel()
	if id == "" {
		return nil
	}
	runner := a.runner
	return func() tea.Msg {
		return treeLabelMsg{label: label, err: runner.SetLabel(id, label)}
	}
}

func toggleTreeFilter(current, want picker.TreeFilter) picker.TreeFilter {
	if current == want {
		return picker.TreeFilterDefault
	}
	return want
}

func (a *App) applySetting(key, value string) tea.Cmd {
	var cmd tea.Cmd
	switch key {
	case "theme":
		theme, warnings := LoadTheme(value, a.meta.AgentDir)
		a.theme = theme
		a.transcript.SetTheme(theme)
		a.meta.ThemeName = value
		for _, warning := range warnings {
			a.note(warning)
		}
	case "statusLine":
		a.showStatus = value == "on"
	case "extensions":
		a.meta.Extensions = value == "on"
	case "compaction":
		a.meta.CompactionEnabled = value == "on"
	case "thinking":
		cmd = a.reload(ReloadOptions{Provider: a.meta.Provider, Model: a.meta.Model, Thinking: value})
	}
	if err := a.host.SaveSetting(key, value); err != nil {
		a.note("save setting failed: " + err.Error())
	}
	if key == "extensions" {
		// The host is built with the agent, so the switch takes effect on the
		// next rebuild (the session itself is preserved).
		a.note("extensions " + value + "; rebuilding")
		return a.reload(ReloadOptions{Provider: a.meta.Provider, Model: a.meta.Model, Thinking: a.meta.Thinking})
	}
	return cmd
}

func (a *App) submit() tea.Cmd {
	text := strings.TrimSpace(a.editor.ExpandedText())
	if text == "" {
		return nil
	}
	mode := a.editor.Mode()
	command := strings.TrimSpace(a.editor.ShellCommand())
	if mode != ModePrompt {
		a.clearInput(text)
		return a.runShell(mode, command)
	}
	if name, args, ok := ParseCommand(text); ok {
		a.clearInput(text)
		return a.executeCommand(name, args)
	}
	prompt := text
	shared := a.pendingShare != ""
	if shared {
		prompt = a.pendingShare + text
	}
	if strings.Contains(text, "@") && a.host != nil {
		// @path expansion reads files and may decode images: run it off the
		// UI goroutine. The editor is cleared only when the expansion
		// succeeds; a failure keeps the raw text in place (task 041).
		host := a.host
		raw := text
		return func() tea.Msg {
			attached, err := host.Attach(prompt)
			if err != nil {
				return attachDoneMsg{err: err, raw: raw}
			}
			return attachReadyMsg{text: attached.Text, images: attached.Images, raw: raw, shared: shared}
		}
	}
	a.clearInput(text)
	if shared {
		a.pendingShare = ""
	}
	if a.running {
		if a.runner != nil {
			a.runner.Queue().Push(prompt)
			a.transcript.Add(&Entry{Kind: EntryNote, Text: "queued follow-up"})
		}
		return nil
	}
	if shared {
		a.transcript.Add(&Entry{Kind: EntryUser, Text: text})
	}
	return a.startRun(prompt, nil, !shared)
}

// clearInput records the submitted text in the editor history and empties it.
func (a *App) clearInput(text string) {
	a.editor.AddHistory(text)
	a.editor.Clear()
	a.completion = nil
}

// applyAttached starts (or queues) a run with the expanded prompt.
func (a *App) applyAttached(msg attachReadyMsg) tea.Cmd {
	a.clearInput(msg.raw)
	a.pendingShare = ""
	if a.running {
		if a.runner != nil {
			a.runner.Queue().PushWithImages(msg.text, msg.images)
			a.transcript.Add(&Entry{Kind: EntryNote, Text: "queued follow-up"})
		}
		return nil
	}
	if msg.shared {
		a.transcript.Add(&Entry{Kind: EntryUser, Text: msg.raw})
	}
	return a.startRun(msg.text, msg.images, !msg.shared)
}

func (a *App) startRun(prompt string, images []agent.Image, addUser bool) tea.Cmd {
	if a.runner == nil {
		a.note("no agent configured")
		return nil
	}
	if addUser {
		a.transcript.Add(&Entry{Kind: EntryUser, Text: prompt})
	}
	a.transcript.ScrollToBottom()
	a.running = true
	a.runStart = a.now()
	a.activityStart = a.runStart
	a.bashCalls = 0
	a.toolCalls = 0
	a.spinner.SetMessage(agent.ActivityWorking)
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	events := make(chan runMsg, 1024)
	a.events = events
	runner := a.runner
	go func() {
		runner.SetOnEvent(func(event agent.Event) {
			select {
			case events <- runMsg{event: &event}:
			case <-ctx.Done():
			}
		})
		_, err := runner.RunWithImages(ctx, prompt, images)
		events <- runMsg{done: true, err: err}
	}()
	return tea.Batch(waitForRunMsg(events), tickSpinner())
}

func waitForRunMsg(events chan runMsg) tea.Cmd {
	return func() tea.Msg {
		msg, ok := <-events
		if !ok {
			return runDoneMsg{}
		}
		if msg.done {
			return runDoneMsg{err: msg.err}
		}
		return agentEventMsg{event: *msg.event}
	}
}

func tickSpinner() tea.Cmd {
	return tea.Tick(render.FrameInterval, func(time.Time) tea.Msg { return spinnerTickMsg{} })
}

// pasteImage reads an image from the clipboard off the UI goroutine and inserts
// its path as an @path token. No image means no-op: the terminal's own
// bracketed paste still handles plain text.
func (a *App) pasteImage() tea.Cmd {
	host := a.host
	if host == nil {
		return nil
	}
	return func() tea.Msg {
		path, err := host.ReadClipboardImage()
		return clipboardImageMsg{path: path, err: err}
	}
}

func (a *App) finishRun(err error) {
	a.running = false
	if a.cancel != nil {
		a.cancel()
		a.cancel = nil
	}
	if a.component != nil {
		a.component.req.cancel()
		a.component = nil
		a.overlay = overlayNone
	}
	if err != nil && !errors.Is(err, context.Canceled) {
		a.note("error: " + err.Error())
	}
	if !a.runStart.IsZero() {
		duration := a.now().Sub(a.runStart)
		if a.bashCalls > 0 || a.toolCalls > 0 || duration > time.Second {
			a.transcript.Add(&Entry{Kind: EntryNote, Text: render.WorkedFor(a.theme, duration, a.bashCalls, a.toolCalls, "")})
		}
	}
	a.refreshStatus()
	a.transcript.ScrollToBottom()
}

// setActivity swaps the working-line phrase and restarts the phase timer when
// the phrase changes. EventToolStart always restarts it so two consecutive
// runs of the same command are timed separately. Event.At is stamped by the
// agent on the same clock it measures tool durations with, so the working line
// and the tool block agree (Standards.md §9.1).
func (a *App) setActivity(event agent.Event) {
	if event.Type == agent.EventToolStart || event.Activity != a.spinner.Message() {
		a.activityStart = event.At
		if a.activityStart.IsZero() {
			a.activityStart = a.currentTime()
		}
	}
	a.spinner.SetMessage(event.Activity)
}

// activityElapsed reports how long the current activity has been running. A
// zero start (tests building an App by hand) yields no suffix instead of a
// huge duration.
func (a *App) activityElapsed() time.Duration {
	if a.activityStart.IsZero() {
		return 0
	}
	return a.currentTime().Sub(a.activityStart)
}

func (a *App) applyEvent(event agent.Event) {
	if event.Activity != "" {
		a.setActivity(event)
	}
	switch event.Type {
	case agent.EventText:
		a.transcript.AppendText(EntryAssistant, event.Delta)
	case agent.EventReasoning:
		a.transcript.AppendText(EntryThinking, event.Delta)
	case agent.EventMessage:
		if event.Message != nil && event.Message.Role == pi.RoleUser {
			a.transcript.Add(&Entry{Kind: EntryUser, Text: event.Message.TextContent()})
		}
	case agent.EventToolStart:
		call := render.ToolCall{}
		name := ""
		if event.Tool != nil {
			name = event.Tool.Name
			call = toolCallFromEvent(event.Tool)
		}
		a.transcript.Add(&Entry{Kind: EntryTool, Tool: call})
		if name == "" || name == "bash" {
			a.bashCalls++
		} else {
			a.toolCalls++
		}
	case agent.EventToolOutput:
		if event.Delta == "" {
			break
		}
		index := a.lastToolIndex()
		if index < 0 {
			break
		}
		a.transcript.AppendToolOutput(index, event.Delta, toolPreviewLimit)
	case agent.EventToolEnd:
		if event.Tool == nil {
			break
		}
		index := a.lastToolIndex()
		if index < 0 {
			break
		}
		call := toolCallFromEvent(event.Tool)
		call.Output = event.Tool.Result
		call.ExitCode = event.Tool.ExitCode
		call.IsError = event.Tool.IsError
		call.Detached = event.Tool.Detached
		call.LogPath = event.Tool.LogPath
		call.Duration = event.Tool.Duration
		a.transcript.UpdateTool(index, call)
	case agent.EventUsage:
		a.refreshStatus()
		if event.Usage != nil {
			a.status.ContextTokens = event.Usage.ContextTokens()
		}
	case agent.EventRetry:
		if event.Retry != nil {
			a.note(fmt.Sprintf("retrying (%s, attempt %d, wait %.0fs)", event.Retry.Reason, event.Retry.Attempt, event.Retry.WaitS))
		}
	case agent.EventMemoryCurateStart:
		a.note("curating memory page…")
	case agent.EventMemoryCurated:
		if event.Compaction != nil {
			a.note(fmt.Sprintf("memory page written: %d → %d tokens · %s",
				event.Compaction.TokensBefore, event.Compaction.TokensAfter, filepath.Base(event.Compaction.Page)))
		}
	case agent.EventMemoryCurateFail:
		if event.Compaction != nil {
			note := "memory curation failed: " + event.Compaction.Error
			if event.Compaction.Paused {
				note += " (automatic curation paused; /compact to retry)"
			}
			a.note(note)
		}
	case agent.EventResult:
		if event.Result != nil {
			a.lastAssistant = event.Result.Summary
			a.refreshStatus()
		}
	}
}

func (a *App) lastToolIndex() int {
	for i := a.transcript.Len() - 1; i >= 0; i-- {
		if entry := a.transcript.Entry(i); entry != nil && entry.Kind == EntryTool {
			return i
		}
	}
	return -1
}

func stringArg(args map[string]any, key string) string {
	if args == nil {
		return ""
	}
	if value, ok := args[key].(string); ok {
		return value
	}
	return ""
}

// toolCallFromEvent maps a tool event onto the transcript's tool block. bash
// keeps the command/timeout fields; MCP tools carry their compact JSON
// arguments so the block header can name the tool and what it was asked to do.
func toolCallFromEvent(tool *agent.ToolEvent) render.ToolCall {
	call := render.ToolCall{Name: tool.Name}
	if tool.Display != nil {
		// The tool rendered its own block; the display replaces the default
		// header and output (Standards.md §9.1). The lines are untrusted, so
		// they are sanitized before they reach the renderer.
		call.DisplayTitle = text.SanitizeLine(tool.Display.Title)
		call.DisplayLines = make([]string, 0, len(tool.Display.Lines))
		for _, line := range tool.Display.Lines {
			call.DisplayLines = append(call.DisplayLines, text.SanitizeLine(line))
		}
	}
	if tool.Name == "" || tool.Name == "bash" {
		call.Command = stringArg(tool.Args, "command")
		if timeout := numberArg(tool.Args, "timeout_s"); timeout > 0 {
			call.Timeout = fmt.Sprintf("%ds", int(timeout))
		}
		return call
	}
	call.Args = compactArgs(tool.Args)
	return call
}

// compactArgs renders non-bash tool arguments as compact JSON.
func compactArgs(args map[string]any) string {
	if len(args) == 0 {
		return ""
	}
	data, err := json.Marshal(args)
	if err != nil {
		return ""
	}
	return string(data)
}

func numberArg(args map[string]any, key string) float64 {
	if args == nil {
		return 0
	}
	switch value := args[key].(type) {
	case float64:
		return value
	case int:
		return float64(value)
	case int64:
		return float64(value)
	}
	return 0
}

func (a *App) refreshStatus() {
	a.status.Cwd = a.meta.Cwd
	a.status.Provider = a.meta.Provider
	a.status.Model = a.meta.Model
	a.status.Thinking = a.meta.Thinking
	a.status.ContextWindow = a.contextWindow()
	if a.runner != nil {
		a.status.Usage = a.runner.Usage()
		if cost, known := a.runner.Cost(); known {
			a.status.Cost = cost
			a.status.CostKnown = true
		}
		if session := a.runner.Session(); session.ID != "" {
			a.meta.SessionID = session.ID
			a.meta.SessionPath = session.Path
		}
	}
}

func (a *App) contextWindow() int {
	if a.runner == nil {
		return 0
	}
	return a.runner.ContextWindow()
}

func (a *App) note(note string) {
	note = text.SanitizeLine(note)
	if note == "" {
		return
	}
	a.transcript.Add(&Entry{Kind: EntryNote, Text: note})
}

func (a *App) runShell(mode Mode, command string) tea.Cmd {
	if command == "" {
		return nil
	}
	index := a.transcript.Add(&Entry{Kind: EntryTool, Tool: render.ToolCall{Command: command}})
	a.transcript.ScrollToBottom()
	ctx, cancel := context.WithCancel(context.Background())
	a.shellCancel = cancel
	host := a.host
	return func() tea.Msg {
		defer cancel()
		output, code, err := host.RunShell(ctx, command)
		return shellDoneMsg{command: command, output: output, code: code, err: err, silent: mode == ModeBashSilent, index: index}
	}
}

func (a *App) applyShellDone(msg shellDoneMsg) tea.Cmd {
	a.shellCancel = nil
	call := render.ToolCall{Command: msg.command, Output: msg.output, ExitCode: msg.code, IsError: msg.err != nil || msg.code != 0}
	if msg.err != nil {
		call.Output += "\nerror: " + msg.err.Error()
	}
	a.transcript.UpdateTool(msg.index, call)
	if msg.silent {
		return nil
	}
	// !command output is shared with the model on the next message, like pi;
	// it never triggers a model call on its own.
	a.pendingShare += "$ " + msg.command + "\n" + strings.TrimRight(msg.output, "\n") + "\n\n"
	a.note("output will be shared with the next message")
	return nil
}

func (a *App) refreshCompletion() {
	if a.editor.Mode() != ModePrompt {
		a.completion = nil
		return
	}
	text := a.editor.Text()
	row, col := a.editor.Cursor()
	if row != 0 {
		a.completion = nil
		return
	}
	a.completion = Complete(text, col, a.commandInfos(), a.meta.Cwd)
}

// completionExact reports whether the typed token already equals the selected
// completion, so enter should submit instead of re-inserting.
func (a *App) completionExact() bool {
	item, ok := a.completion.Current()
	if !ok {
		return false
	}
	return strings.EqualFold(a.completion.Token, item.Insert)
}

func (a *App) applyCompletion() tea.Cmd {
	item, ok := a.completion.Current()
	if !ok {
		a.completion = nil
		return nil
	}
	text := a.editor.Text()
	row, _ := a.editor.Cursor()
	if row != 0 {
		a.completion = nil
		return nil
	}
	_, col := a.editor.Cursor()
	newText, newCol := ApplyCompletion(text, col, a.completion.TokenStart, item.Insert)
	a.completion = nil
	a.editor.SetText(newText)
	// Place the cursor right after the inserted token.
	a.editor.MoveLineStart()
	for i := 0; i < newCol; i++ {
		a.editor.MoveRight()
	}
	return nil
}

func (a *App) openModelPicker() {
	if len(a.models) == 0 {
		a.note("no models configured")
		return
	}
	a.modelPick = picker.NewModelPicker(a.models, a.meta.Provider, a.meta.Model, a.meta.Thinking, a.thinkingLevels)
	a.overlay = overlayModel
}

func (a *App) openResumePicker() tea.Cmd {
	host := a.host
	return func() tea.Msg {
		sessions, err := host.Sessions()
		return resumeLoadedMsg{sessions: sessions, err: err}
	}
}

func (a *App) searchHistory() {
	history := a.editor.History()
	if len(history) == 0 {
		return
	}
	needle := strings.ToLower(a.editor.Text())
	if a.historySearchPos <= 0 || a.historySearchPos > len(history) {
		a.historySearchPos = len(history)
	}
	for i := a.historySearchPos - 1; i >= 0; i-- {
		if needle == "" || strings.Contains(strings.ToLower(history[i]), needle) {
			a.historySearchPos = i
			a.editor.SetText(history[i])
			a.editor.MoveLineEnd()
			a.refreshCompletion()
			return
		}
	}
	a.note("history search: no more matches")
}

func (a *App) openSettings() {
	themes := a.meta.Themes
	if len(themes) == 0 {
		themes = BuiltinNames()
	}
	a.settings = picker.NewSettings(themes, a.thinkingLevels, a.meta.ThemeName, a.meta.Thinking,
		a.meta.CompactionEnabled, a.showStatus, a.meta.Extensions)
	a.overlay = overlaySettings
}

func (a *App) cycleModel(delta int) tea.Cmd {
	if len(a.models) == 0 {
		return nil
	}
	current := 0
	for i, entry := range a.models {
		if entry.Provider == a.meta.Provider && entry.Model == a.meta.Model {
			current = i
		}
	}
	next := (current + delta + len(a.models)) % len(a.models)
	entry := a.models[next]
	return a.reload(ReloadOptions{Provider: entry.Provider, Model: entry.Model, Thinking: a.meta.Thinking})
}

func (a *App) cycleThinking(delta int) tea.Cmd {
	levels := a.thinkingLevels
	if len(levels) == 0 {
		return nil
	}
	current := 0
	for i, level := range levels {
		if level == a.meta.Thinking {
			current = i
		}
	}
	next := (current + delta + len(levels)) % len(levels)
	return a.reload(ReloadOptions{Provider: a.meta.Provider, Model: a.meta.Model, Thinking: levels[next]})
}

func (a *App) copyLast() tea.Cmd {
	if a.lastAssistant == "" {
		a.note("nothing to copy yet")
		return nil
	}
	text := a.lastAssistant
	host := a.host
	return func() tea.Msg { return copyDoneMsg{err: host.CopyText(text)} }
}

func (a *App) externalEditor() tea.Cmd {
	text := a.editor.Text()
	host := a.host
	return func() tea.Msg {
		edited, err := host.EditText(text)
		if err != nil {
			return externalEditorMsg{err: err}
		}
		return externalEditorMsg{text: edited}
	}
}

type externalEditorMsg struct {
	text string
	err  error
}

func (a *App) reload(opts ReloadOptions) tea.Cmd {
	host := a.host
	return func() tea.Msg {
		runner, history, meta, err := host.Reload(opts)
		return reloadedMsg{runner: runner, history: history, meta: meta, err: err}
	}
}

func (a *App) applyReload(msg reloadedMsg) tea.Cmd {
	if msg.err != nil {
		a.note("reload failed: " + msg.err.Error())
		return nil
	}
	if a.runner != nil {
		_ = a.runner.Close()
	}
	a.runner = msg.runner
	a.meta = msg.meta
	a.copyOnSelect = msg.meta.CopyOnSelect
	a.status = Status{Cwd: a.meta.Cwd, Provider: a.meta.Provider, Model: a.meta.Model, Thinking: a.meta.Thinking, ContextWindow: a.contextWindow()}
	a.rebuildTranscript(msg.history)
	return a.loadResourcesCmd()
}

// rebuildTranscript replaces the message area with a fresh projection of the
// session, used by reload and by /tree navigation.
func (a *App) rebuildTranscript(history []pi.Message) {
	a.sel = selection{}
	a.transcript = NewTranscript(a.theme)
	a.transcript.SetKeyExpand(a.keys.Key(keymap.ActionToolsExpand))
	a.transcript.SetHideThinking(a.meta.HideThinking)
	for _, line := range a.startup.Header() {
		a.transcript.Add(&Entry{Kind: EntryHeader, Text: text.SanitizeLine(line)})
	}
	for _, entry := range historyEntries(history) {
		a.transcript.Add(entry)
	}
	a.transcript.ScrollToBottom()
}

// loadResourcesCmd refreshes settings, discovery, keybindings, and the theme
// through the host without rebuilding the agent or session.
func (a *App) loadResourcesCmd() tea.Cmd {
	host := a.host
	return func() tea.Msg {
		resources, err := host.Resources()
		return resourcesMsg{resources: resources, err: err}
	}
}

func (a *App) applyResources(msg resourcesMsg) tea.Cmd {
	if msg.err != nil {
		a.note("reload failed: " + msg.err.Error())
		return nil
	}
	resources := msg.resources
	a.meta = resources.Meta
	a.startup = resources.Startup
	a.theme = resources.Theme
	if resources.Keys != nil {
		a.keys = resources.Keys
		a.transcript.SetKeyExpand(a.keys.Key(keymap.ActionToolsExpand))
	}
	a.status = Status{
		Cwd:           a.meta.Cwd,
		Provider:      a.meta.Provider,
		Model:         a.meta.Model,
		Thinking:      a.meta.Thinking,
		ContextWindow: a.contextWindow(),
	}
	if a.pendingTrustReload {
		a.pendingTrustReload = false
		a.note("project resources enabled; reloading the session")
		return a.reload(ReloadOptions{ResumeID: a.meta.SessionPath})
	}
	a.note("resources reloaded")
	return nil
}

// trustSelected stores the decision and refreshes the resource list. Granting
// trust also rebuilds the agent so project instructions and skills enter the
// system prompt of the running session.
func (a *App) trustSelected(granted bool) tea.Cmd {
	host := a.host
	return func() tea.Msg {
		return trustDoneMsg{granted: granted, err: host.Trust(granted)}
	}
}

func (a *App) loadSkill(name, args string) tea.Cmd {
	host := a.host
	return func() tea.Msg {
		body, err := host.SkillInstructions(name)
		return skillLoadedMsg{name: name, body: body, args: args, err: err}
	}
}

// historyEntries converts a resumed session's messages into transcript blocks.
func historyEntries(history []pi.Message) []*Entry {
	var entries []*Entry
	toolIndex := map[string]int{}
	for _, message := range history {
		switch message.Role {
		case pi.RoleUser:
			if text := message.TextContent(); text != "" {
				entries = append(entries, &Entry{Kind: EntryUser, Text: text})
			}
		case pi.RoleAssistant:
			for _, block := range message.Content {
				switch block.Type {
				case pi.BlockText:
					if block.Text != "" {
						entries = append(entries, &Entry{Kind: EntryAssistant, Text: block.Text})
					}
				case pi.BlockThinking:
					if block.Thinking != "" {
						entries = append(entries, &Entry{Kind: EntryThinking, Text: block.Thinking})
					}
				case pi.BlockToolCall:
					call := render.ToolCall{Name: block.Name}
					if block.Name == "" || block.Name == "bash" {
						call.Command = stringArg(block.Arguments, "command")
					} else {
						call.Args = compactArgs(block.Arguments)
					}
					toolIndex[block.ID] = len(entries)
					entries = append(entries, &Entry{Kind: EntryTool, Tool: call})
				}
			}
		case pi.RoleToolResult:
			if index, ok := toolIndex[message.ToolCallID]; ok && index < len(entries) {
				entries[index].Tool.Output = text.Sanitize(message.TextContent())
				entries[index].Tool.IsError = message.IsError
			}
		}
	}
	return entries
}

// currentTime tolerates Apps built directly in tests, which leave now nil.
func (a *App) currentTime() time.Time {
	if a.now == nil {
		return time.Now()
	}
	return a.now()
}

// foldableEntry reports whether a click may toggle the entry. Tool and
// thinking blocks fold; thinking blocks stay inert while hideThinkingBlock
// keeps them folded regardless of per-entry state (Standards.md §9.2).
func (a *App) foldableEntry(index int) bool {
	entry := a.transcript.Entry(index)
	if entry == nil {
		return false
	}
	switch entry.Kind {
	case EntryTool:
		return true
	case EntryThinking:
		return !a.meta.HideThinking
	}
	return false
}

// toggleBlockAt flips the fold state of the tool or thinking block under the
// mouse, pi's MouseRegion click behavior. Only click releases reach this path,
// so dragging still selects text inside foldable blocks.
func (a *App) toggleBlockAt(x, y int) bool {
	if !a.transcriptInteractive() || a.width <= 0 {
		return false
	}
	visible, first := a.transcript.VisibleLines()
	if y < 0 || y >= len(visible) {
		return false
	}
	index, row, ok := a.transcript.EntryAtLine(first + y)
	if !ok || !a.foldableEntry(index) {
		return false
	}
	a.transcript.ToggleEntry(index)
	if !a.transcript.Follow() {
		a.transcript.AnchorEntry(index, row)
	}
	return true
}

// mouseClickSelection starts a new transcript selection. A click on the
// jump-to-latest pill wins over starting a selection, matching pi where the
// scroll-to-end indicator is a component that consumes the press.
func (a *App) mouseClickSelection(m tea.Mouse) tea.Cmd {
	if a.hintShown && m.Button == tea.MouseLeft &&
		m.Y == a.hintRow && m.X >= a.hintX && m.X < a.hintX+a.hintW {
		a.sel.clear()
		a.transcript.ScrollToBottom()
		return nil
	}
	if m.Button != tea.MouseLeft || !a.transcriptInteractive() || a.width <= 0 {
		return nil
	}
	visible, first := a.transcript.VisibleLines()
	if m.Y < 0 || m.Y >= len(visible) || !a.transcriptRow(m.Y) {
		a.sel.clear()
		return nil
	}
	a.stopSelectionScroll()

	line := visible[m.Y]
	col := clamp(m.X, 0, a.width-1)
	from, to := cellRange(line, col)
	point := selPoint{line: first + m.Y, start: from, end: to}

	wordFrom, wordTo, wordOK := wordRange(line, col)
	now := a.currentTime()
	count := 1
	if wordOK && a.sel.lastClick.line == point.line &&
		now.Sub(a.sel.lastClickAt) <= doubleClickWindow &&
		a.sel.lastWordFrom == wordFrom && a.sel.lastWordTo == wordTo {
		count = a.sel.clickCount%3 + 1
	}
	a.sel.clickCount = count
	a.sel.lastClickAt = now
	a.sel.lastClick = point
	a.sel.lastWordFrom, a.sel.lastWordTo = wordFrom, wordTo
	a.sel.press = true
	a.sel.dragged = false
	a.sel.autoScroll = 0

	switch {
	case count == 2 && wordOK:
		a.sel.anchor = selPoint{line: point.line, start: wordFrom, end: wordFrom}
		a.sel.focus = selPoint{line: point.line, start: wordTo, end: wordTo}
	case count == 3:
		width := text.Width(line)
		a.sel.anchor = selPoint{line: point.line}
		a.sel.focus = selPoint{line: point.line, start: width, end: width}
	default:
		a.sel.anchor = point
		a.sel.focus = point
	}
	return nil
}

// mouseMotionSelection moves the focus while the left button is held and
// keeps edge auto-scroll armed when the pointer leaves the transcript.
func (a *App) mouseMotionSelection(m tea.Mouse) tea.Cmd {
	if !a.sel.press || m.Button != tea.MouseLeft || a.width <= 0 {
		return nil
	}
	visible, first := a.transcript.VisibleLines()
	if len(visible) == 0 {
		return nil
	}
	a.sel.dragged = true
	a.sel.lastClickAt = time.Time{}

	dir := 0
	row := m.Y
	if row < 0 {
		dir = -1
		row = 0
	} else if row >= len(visible) {
		dir = 1
		row = len(visible) - 1
	}
	line := visible[row]
	from, to := cellRange(line, clamp(m.X, 0, a.width-1))
	a.sel.focus = selPoint{line: first + row, start: from, end: to}
	return a.updateSelectionAutoScroll(dir)
}

// mouseReleaseSelection finalizes a drag: the highlight stays and the text is
// copied unless fullscreenCopyOnSelect is off. A plain click toggles a tool or
// thinking block; anywhere else it only clears the selection.
func (a *App) mouseReleaseSelection(m tea.Mouse) tea.Cmd {
	if !a.sel.press {
		return nil
	}
	a.sel.press = false
	a.stopSelectionScroll()

	if a.sel.dragged && a.width > 0 {
		if visible, first := a.transcript.VisibleLines(); len(visible) > 0 {
			row := clamp(m.Y, 0, len(visible)-1)
			line := visible[row]
			from, to := cellRange(line, clamp(m.X, 0, a.width-1))
			a.sel.focus = selPoint{line: first + row, start: from, end: to}
		}
	}
	if !a.sel.dragged && a.toggleBlockAt(m.X, m.Y) {
		a.sel.clear()
		return nil
	}
	if a.sel.clickCount <= 1 && !a.sel.dragged {
		a.sel.clear()
		return nil
	}
	text := a.sel.text(a.transcript.Lines())
	if text == "" {
		a.sel.clear()
		return nil
	}
	if !a.copyOnSelect {
		return nil
	}
	return a.copySelectionCmd(text)
}

// updateSelectionAutoScroll starts or re-arms the 50ms edge scroll chain.
func (a *App) updateSelectionAutoScroll(dir int) tea.Cmd {
	if dir == 0 {
		a.stopSelectionScroll()
		return nil
	}
	if a.selScrollActive && dir == a.sel.autoScroll {
		return nil
	}
	a.sel.autoScroll = dir
	a.selScrollGen++
	a.selScrollActive = true
	return a.selectionScrollTick(a.selScrollGen)
}

// stopSelectionScroll invalidates a pending tick and clears the direction.
func (a *App) stopSelectionScroll() {
	if !a.selScrollActive && a.sel.autoScroll == 0 {
		return
	}
	a.sel.autoScroll = 0
	a.selScrollActive = false
	a.selScrollGen++
}

func (a *App) selectionScrollTick(gen int) tea.Cmd {
	return tea.Tick(selectionScrollInterval, func(time.Time) tea.Msg {
		return selectionScrollTickMsg{gen: gen}
	})
}

// applySelectionScrollTick scrolls one line and extends the focus to the line
// that entered the viewport, stopping when the transcript hits an edge.
func (a *App) applySelectionScrollTick(msg selectionScrollTickMsg) tea.Cmd {
	if msg.gen != a.selScrollGen || !a.sel.press || a.sel.autoScroll == 0 {
		return nil
	}
	before := a.transcript.startLine()
	a.transcript.ScrollLines(a.sel.autoScroll)
	if a.transcript.startLine() == before {
		a.stopSelectionScroll()
		return nil
	}
	visible, first := a.transcript.VisibleLines()
	if len(visible) == 0 {
		a.stopSelectionScroll()
		return nil
	}
	row := len(visible) - 1
	if a.sel.autoScroll < 0 {
		row = 0
	}
	line := visible[row]
	from, to := cellRange(line, clamp(a.sel.focus.start, 0, text.Width(line)))
	a.sel.focus = selPoint{line: first + row, start: from, end: to}
	a.sel.dragged = true
	return a.selectionScrollTick(msg.gen)
}

// copySelectionCmd writes the selected text through the host clipboard.
func (a *App) copySelectionCmd(text string) tea.Cmd {
	host := a.host
	if host == nil {
		return nil
	}
	chars := utf8.RuneCountInString(text)
	return func() tea.Msg {
		return selectionCopyMsg{chars: chars, err: host.CopyText(text)}
	}
}

// applySelectionCopy shows the transient status-line feedback for a copy.
func (a *App) applySelectionCopy(msg selectionCopyMsg) tea.Cmd {
	if msg.err != nil {
		a.note("copy failed: " + msg.err.Error())
		return nil
	}
	a.copyNoticeGen++
	a.status.Notice = fmt.Sprintf("copied %d chars", msg.chars)
	gen := a.copyNoticeGen
	return tea.Tick(copyNoticeDuration, func(time.Time) tea.Msg {
		return copyNoticeClearMsg{gen: gen}
	})
}

// selectedText returns the current selection as plain text.
func (a *App) selectedText() string {
	return a.sel.text(a.transcript.Lines())
}

// highlightLine wraps the selected cell range of one rendered transcript
// line in reverse video. The cached line is never modified.
func (a *App) highlightLine(line string, abs int) string {
	from, to, ok := a.selectedSpan(line, abs)
	if !ok {
		return line
	}
	return highlightSelection(line, from, to)
}

// selectedSpan returns the selected half-open cell range of an absolute line.
func (a *App) selectedSpan(line string, abs int) (from, to int, ok bool) {
	start, end, ok := a.sel.ordered()
	if !ok || abs < start.line || abs > end.line {
		return 0, 0, false
	}
	width := text.Width(line)
	from, to = 0, width
	if abs == start.line {
		from = clamp(start.start, 0, width)
	}
	if abs == end.line {
		to = clamp(end.end, 0, width)
	}
	if to <= from {
		return 0, 0, false
	}
	return from, to, true
}

// Run starts the interactive program.
func Run(ctx context.Context, opts Options) error {
	app := New(opts)
	program := tea.NewProgram(app, tea.WithContext(ctx), tea.WithFPS(30))
	_, err := program.Run()
	return err
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

var _ = lipgloss.NewStyle
