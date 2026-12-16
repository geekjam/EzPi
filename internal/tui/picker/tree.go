package picker

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/geekjam/ezpi/internal/pi"
	"github.com/geekjam/ezpi/internal/text"
)

// TreeFilter selects which session entries the tree shows (pi's treeFilterMode).
type TreeFilter string

// Tree filters, matching pi's settings.treeFilterMode values.
const (
	TreeFilterDefault     TreeFilter = "default"
	TreeFilterNoTools     TreeFilter = "no-tools"
	TreeFilterUserOnly    TreeFilter = "user-only"
	TreeFilterLabeledOnly TreeFilter = "labeled-only"
	TreeFilterAll         TreeFilter = "all"
)

// TreeFilterModes is the cycle order used by the filter keys.
var TreeFilterModes = []TreeFilter{
	TreeFilterDefault, TreeFilterNoTools, TreeFilterUserOnly, TreeFilterLabeledOnly, TreeFilterAll,
}

// ParseTreeFilter maps a settings value onto a filter; unknown values fall
// back to the default view like pi does.
func ParseTreeFilter(value string) TreeFilter {
	for _, mode := range TreeFilterModes {
		if string(mode) == value {
			return mode
		}
	}
	return TreeFilterDefault
}

type treeGutter struct {
	position int
	show     bool
}

type treeRow struct {
	entry         *pi.Entry
	indent        int
	justBranched  bool
	showConnector bool
	isLast        bool
	gutters       []treeGutter
	virtualRoot   bool
}

func (r *treeRow) gutterAt(level int) (treeGutter, bool) {
	for _, gutter := range r.gutters {
		if gutter.position == level {
			return gutter, true
		}
	}
	return treeGutter{}, false
}

type treeToolCall struct {
	name string
	args map[string]any
}

// Tree is the session tree overlay: flattening, connectors, filtering, folding,
// search, and labels, rendered as scrollable rows (pi's tree-selector).
type Tree struct {
	all             []*treeRow
	visible         []*treeRow
	byID            map[string]*treeRow
	visibleParent   map[string]string
	visibleChildren map[string][]string
	activePath      map[string]bool
	toolCalls       map[string]treeToolCall
	labelMap        map[string]string

	leafID   string
	filter   TreeFilter
	search   string
	folded   map[string]bool
	index    int
	width    int
	height   int
	multiple bool

	labelEdit   bool
	labelTarget string
	labelText   string
}

// NewTree builds the tree overlay. leafID is the current position, labels the
// label map, and filter the initial treeFilterMode value.
func NewTree(entries []*pi.Entry, leafID string, labels map[string]string, filter string) *Tree {
	tree := &Tree{
		leafID:    leafID,
		filter:    ParseTreeFilter(filter),
		folded:    map[string]bool{},
		labelMap:  map[string]string{},
		toolCalls: map[string]treeToolCall{},
		width:     100,
		height:    18,
	}
	for id, label := range labels {
		if label != "" {
			tree.labelMap[id] = label
		}
	}
	tree.build(entries)
	tree.buildActivePath()
	tree.applyFilter()
	tree.index = tree.nearestIndex(leafID)
	return tree
}

// --- structure -------------------------------------------------------------

func (t *Tree) build(entries []*pi.Entry) {
	t.byID = make(map[string]*treeRow, len(entries))
	for _, entry := range entries {
		t.byID[entry.ID] = &treeRow{entry: entry}
		if entry.Type == pi.EntryTypeMessage && entry.Message != nil && entry.Message.Role == pi.RoleAssistant {
			for _, call := range entry.Message.ToolCalls() {
				t.toolCalls[call.ID] = treeToolCall{name: call.Name, args: call.Arguments}
			}
		}
	}
	children := map[string][]*treeRow{}
	var roots []*treeRow
	for _, entry := range entries {
		row := t.byID[entry.ID]
		if entry.ParentID != nil {
			if parent, ok := t.byID[*entry.ParentID]; ok {
				children[parent.entry.ID] = append(children[parent.entry.ID], row)
				continue
			}
		}
		roots = append(roots, row)
	}

	// containsActive prioritizes the branch holding the current position so the
	// active path is drawn first (pi does the same).
	contains := map[string]bool{}
	var order []*treeRow
	stack := append([]*treeRow(nil), roots...)
	for i := 0; i < len(stack)/2; i++ {
		stack[i], stack[len(stack)-1-i] = stack[len(stack)-1-i], stack[i]
	}
	for len(stack) > 0 {
		row := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		order = append(order, row)
		kids := children[row.entry.ID]
		for i := len(kids) - 1; i >= 0; i-- {
			stack = append(stack, kids[i])
		}
	}
	for i := len(order) - 1; i >= 0; i-- {
		row := order[i]
		active := t.leafID != "" && row.entry.ID == t.leafID
		for _, child := range children[row.entry.ID] {
			if contains[child.entry.ID] {
				active = true
			}
		}
		contains[row.entry.ID] = active
	}

	multiple := len(roots) > 1
	orderedRoots := append([]*treeRow(nil), roots...)
	sort.SliceStable(orderedRoots, func(i, j int) bool {
		left, right := contains[orderedRoots[i].entry.ID], contains[orderedRoots[j].entry.ID]
		return right && !left
	})

	type frame struct {
		row           *treeRow
		indent        int
		justBranched  bool
		showConnector bool
		isLast        bool
		gutters       []treeGutter
		virtualRoot   bool
	}
	frames := make([]frame, 0, len(entries))
	for i := len(orderedRoots) - 1; i >= 0; i-- {
		frames = append(frames, frame{
			row: orderedRoots[i], indent: boolInt(multiple), justBranched: multiple,
			showConnector: multiple, isLast: i == len(orderedRoots)-1, virtualRoot: multiple,
		})
	}
	t.all = t.all[:0]
	for len(frames) > 0 {
		current := frames[len(frames)-1]
		frames = frames[:len(frames)-1]
		row := current.row
		row.indent, row.justBranched = current.indent, current.justBranched
		row.showConnector, row.isLast, row.virtualRoot = current.showConnector, current.isLast, current.virtualRoot
		row.gutters = current.gutters
		t.all = append(t.all, row)

		kids := children[row.entry.ID]
		childIndent := current.indent
		if len(kids) > 1 || (current.justBranched && current.indent > 0) {
			childIndent = current.indent + 1
		}
		childGutters := current.gutters
		if current.showConnector && !current.virtualRoot {
			displayIndent := current.indent
			if multiple {
				displayIndent = max(0, displayIndent-1)
			}
			childGutters = append(append([]treeGutter(nil), current.gutters...),
				treeGutter{position: max(0, displayIndent-1), show: !current.isLast})
		}
		active, rest := splitActive(kids, contains)
		orderedKids := append(active, rest...)
		for i := len(orderedKids) - 1; i >= 0; i-- {
			frames = append(frames, frame{
				row: orderedKids[i], indent: childIndent, justBranched: len(kids) > 1,
				showConnector: len(kids) > 1, isLast: i == len(orderedKids)-1, gutters: childGutters,
			})
		}
	}
	t.multiple = multiple
}

func splitActive(rows []*treeRow, contains map[string]bool) (active, rest []*treeRow) {
	for _, row := range rows {
		if contains[row.entry.ID] {
			active = append(active, row)
		} else {
			rest = append(rest, row)
		}
	}
	return active, rest
}

func (t *Tree) buildActivePath() {
	t.activePath = map[string]bool{}
	for id, steps := t.leafID, 0; id != "" && steps <= len(t.byID); steps++ {
		if t.activePath[id] {
			break
		}
		t.activePath[id] = true
		row := t.byID[id]
		if row == nil || row.entry.ParentID == nil {
			break
		}
		id = *row.entry.ParentID
	}
}

// --- filtering and folding -------------------------------------------------

func (t *Tree) applyFilter() {
	selectedID := t.selectedID()
	t.visible = t.visible[:0]
	tokens := strings.Fields(strings.ToLower(t.search))
	for _, row := range t.all {
		if hiddenBookkeeping(row.entry) || !t.passes(row) {
			continue
		}
		if len(tokens) > 0 && !containsTokens(strings.ToLower(t.searchText(row)), tokens) {
			continue
		}
		t.visible = append(t.visible, row)
	}
	if len(t.folded) > 0 {
		skip := map[string]bool{}
		for _, row := range t.all {
			parent := row.entry.ParentID
			if parent != nil && (t.folded[*parent] || skip[*parent]) {
				skip[row.entry.ID] = true
			}
		}
		visible := t.visible[:0]
		for _, row := range t.visible {
			if !skip[row.entry.ID] {
				visible = append(visible, row)
			}
		}
		t.visible = visible
	}
	t.recalculate()
	if selectedID != "" {
		t.index = t.nearestIndex(selectedID)
	} else if t.index >= len(t.visible) {
		t.index = max(0, len(t.visible)-1)
	}
}

// hiddenBookkeeping drops entries that are pure ezpi bookkeeping: the position
// marker is never shown, in any filter mode.
func hiddenBookkeeping(entry *pi.Entry) bool {
	return entry.Type == pi.EntryTypeCustom && entry.CustomType == pi.CustomTypeTreePosition
}

func (t *Tree) passes(row *treeRow) bool {
	entry := row.entry
	isAssistant := entry.Type == pi.EntryTypeMessage && entry.Message != nil && entry.Message.Role == pi.RoleAssistant
	if isAssistant && entry.ID != t.leafID {
		message := entry.Message
		hasText := strings.TrimSpace(message.TextContent()) != ""
		bookkeepingStop := message.StopReason == "" ||
			message.StopReason == pi.StopReasonStop || message.StopReason == pi.StopReasonToolUse
		if !hasText && bookkeepingStop {
			return false
		}
	}
	isSettings := entry.Type == pi.EntryTypeLabel || entry.Type == pi.EntryTypeCustom ||
		entry.Type == pi.EntryTypeModelChange || entry.Type == pi.EntryTypeThinkingLevelChange ||
		entry.Type == pi.EntryTypeSessionInfo
	switch t.filter {
	case TreeFilterUserOnly:
		return entry.Type == pi.EntryTypeMessage && entry.Message != nil && entry.Message.Role == pi.RoleUser
	case TreeFilterNoTools:
		if isSettings {
			return false
		}
		return !(entry.Type == pi.EntryTypeMessage && entry.Message != nil && entry.Message.Role == pi.RoleToolResult)
	case TreeFilterLabeledOnly:
		_, ok := t.labelMap[entry.ID]
		return ok
	case TreeFilterAll:
		return true
	default:
		return !isSettings
	}
}

func containsTokens(text string, tokens []string) bool {
	for _, token := range tokens {
		if !strings.Contains(text, token) {
			return false
		}
	}
	return true
}

// recalculate derives the visible tree and recomputes indentation/connectors so
// filtered-out ancestors do not leave gaps (pi's recalculateVisualStructure).
func (t *Tree) recalculate() {
	t.visibleParent = map[string]string{}
	t.visibleChildren = map[string][]string{}
	if len(t.visible) == 0 {
		t.multiple = false
		return
	}
	visibleIDs := make(map[string]bool, len(t.visible))
	for _, row := range t.visible {
		visibleIDs[row.entry.ID] = true
	}
	nearestVisibleAncestor := func(id string) string {
		row := t.byID[id]
		if row == nil || row.entry.ParentID == nil {
			return ""
		}
		for parent := row.entry.ParentID; parent != nil; {
			if visibleIDs[*parent] {
				return *parent
			}
			parentRow := t.byID[*parent]
			if parentRow == nil {
				return ""
			}
			parent = parentRow.entry.ParentID
		}
		return ""
	}
	for _, row := range t.visible {
		ancestor := nearestVisibleAncestor(row.entry.ID)
		t.visibleParent[row.entry.ID] = ancestor
		t.visibleChildren[ancestor] = append(t.visibleChildren[ancestor], row.entry.ID)
	}
	roots := t.visibleChildren[""]
	t.multiple = len(roots) > 1

	type frame struct {
		id            string
		indent        int
		justBranched  bool
		showConnector bool
		isLast        bool
		gutters       []treeGutter
		virtualRoot   bool
	}
	frames := make([]frame, 0, len(t.visible))
	for i := len(roots) - 1; i >= 0; i-- {
		frames = append(frames, frame{
			id: roots[i], indent: boolInt(t.multiple), justBranched: t.multiple,
			showConnector: t.multiple, isLast: i == len(roots)-1, virtualRoot: t.multiple,
		})
	}
	for len(frames) > 0 {
		current := frames[len(frames)-1]
		frames = frames[:len(frames)-1]
		row := t.byID[current.id]
		if row == nil {
			continue
		}
		row.indent, row.justBranched = current.indent, current.justBranched
		row.showConnector, row.isLast, row.virtualRoot = current.showConnector, current.isLast, current.virtualRoot
		row.gutters = current.gutters

		kids := t.visibleChildren[current.id]
		childIndent := current.indent
		if len(kids) > 1 || (current.justBranched && current.indent > 0) {
			childIndent = current.indent + 1
		}
		childGutters := current.gutters
		if current.showConnector && !current.virtualRoot {
			displayIndent := current.indent
			if t.multiple {
				displayIndent = max(0, displayIndent-1)
			}
			childGutters = append(append([]treeGutter(nil), current.gutters...),
				treeGutter{position: max(0, displayIndent-1), show: !current.isLast})
		}
		for i := len(kids) - 1; i >= 0; i-- {
			frames = append(frames, frame{
				id: kids[i], indent: childIndent, justBranched: len(kids) > 1,
				showConnector: len(kids) > 1, isLast: i == len(kids)-1, gutters: childGutters,
			})
		}
	}
}

func (t *Tree) foldable(id string) bool {
	if len(t.visibleChildren[id]) == 0 {
		return false
	}
	parent := t.visibleParent[id]
	if parent == "" {
		return true
	}
	return len(t.visibleChildren[parent]) > 1
}

// FoldOrUp folds the selected branch point, or jumps to the previous segment
// start when there is nothing to fold.
func (t *Tree) FoldOrUp() {
	if row, ok := t.selectedRow(); ok && t.foldable(row.entry.ID) && !t.folded[row.entry.ID] {
		t.folded[row.entry.ID] = true
		t.applyFilter()
		return
	}
	t.index = t.branchSegmentStart(-1)
}

// UnfoldOrDown unfolds the selected node, or jumps to the next segment start.
func (t *Tree) UnfoldOrDown() {
	if row, ok := t.selectedRow(); ok && t.folded[row.entry.ID] {
		delete(t.folded, row.entry.ID)
		t.applyFilter()
		return
	}
	t.index = t.branchSegmentStart(1)
}

func (t *Tree) branchSegmentStart(direction int) int {
	indexByID := make(map[string]int, len(t.visible))
	for i, row := range t.visible {
		indexByID[row.entry.ID] = i
	}
	current := t.selectedID()
	if current == "" {
		return t.index
	}
	if direction > 0 {
		for steps := 0; steps <= len(t.byID); steps++ {
			kids := t.visibleChildren[current]
			if len(kids) == 0 {
				return indexByID[current]
			}
			if len(kids) > 1 {
				return indexByID[kids[0]]
			}
			current = kids[0]
		}
		return t.index
	}
	for steps := 0; steps <= len(t.byID); steps++ {
		parent := t.visibleParent[current]
		if parent == "" {
			return indexByID[current]
		}
		if len(t.visibleChildren[parent]) > 1 {
			if segment := indexByID[current]; segment < t.index {
				return segment
			}
		}
		current = parent
	}
	return t.index
}

// --- selection, filter, search, labels -------------------------------------

func (t *Tree) selectedRow() (*treeRow, bool) {
	if t.index < 0 || t.index >= len(t.visible) {
		return nil, false
	}
	return t.visible[t.index], true
}

func (t *Tree) selectedID() string {
	if row, ok := t.selectedRow(); ok {
		return row.entry.ID
	}
	return ""
}

// Selected returns the highlighted entry.
func (t *Tree) Selected() (*pi.Entry, bool) {
	if row, ok := t.selectedRow(); ok {
		return row.entry, true
	}
	return nil, false
}

// Move changes the selection by delta, wrapping around.
func (t *Tree) Move(delta int) {
	if len(t.visible) == 0 {
		return
	}
	t.index = (t.index + delta + len(t.visible)) % len(t.visible)
}

// Page moves the selection by whole screens, clamped to the list.
func (t *Tree) Page(delta int) {
	if len(t.visible) == 0 {
		return
	}
	t.index = min(max(t.index+delta*t.pageSize(), 0), len(t.visible)-1)
}

// SetSize updates the overlay size; height bounds the visible row window.
func (t *Tree) SetSize(width, height int) {
	t.width = max(20, width)
	t.height = height
}

// Filter returns the active filter.
func (t *Tree) Filter() TreeFilter { return t.filter }

// LeafID returns the current session position the tree was built for.
func (t *Tree) LeafID() string { return t.leafID }

// SetFilter switches the filter view and clears folding, like pi.
func (t *Tree) SetFilter(filter TreeFilter) {
	t.filter = ParseTreeFilter(string(filter))
	t.folded = map[string]bool{}
	t.applyFilter()
}

// CycleFilter moves through the filter modes in the given direction.
func (t *Tree) CycleFilter(delta int) {
	current := 0
	for i, mode := range TreeFilterModes {
		if mode == t.filter {
			current = i
		}
	}
	next := (current + delta + len(TreeFilterModes)) % len(TreeFilterModes)
	t.SetFilter(TreeFilterModes[next])
}

// Search returns the current search text.
func (t *Tree) Search() string { return t.search }

// AppendSearch adds typed characters to the search and refilters.
func (t *Tree) AppendSearch(text string) {
	if text == "" {
		return
	}
	t.search += text
	t.folded = map[string]bool{}
	t.applyFilter()
}

// BackspaceSearch removes the last search character; it reports whether there
// was anything to remove.
func (t *Tree) BackspaceSearch() bool {
	if t.search == "" {
		return false
	}
	runes := []rune(t.search)
	t.search = string(runes[:len(runes)-1])
	t.folded = map[string]bool{}
	t.applyFilter()
	return true
}

// ClearSearch drops the search text; it reports whether a search was active.
func (t *Tree) ClearSearch() bool {
	if t.search == "" {
		return false
	}
	t.search = ""
	t.folded = map[string]bool{}
	t.applyFilter()
	return true
}

// BeginLabel starts editing the label of the selected entry.
func (t *Tree) BeginLabel() bool {
	row, ok := t.selectedRow()
	if !ok {
		return false
	}
	t.labelEdit = true
	t.labelTarget = row.entry.ID
	t.labelText = t.labelMap[row.entry.ID]
	return true
}

// Renaming reports whether the label input is open.
func (t *Tree) Renaming() bool { return t.labelEdit }

// LabelText returns the in-progress label.
func (t *Tree) LabelText() string { return t.labelText }

// SetLabelText updates the in-progress label.
func (t *Tree) SetLabelText(text string) { t.labelText = text }

// CancelLabel closes the label input without changing anything.
func (t *Tree) CancelLabel() {
	t.labelEdit = false
	t.labelTarget = ""
	t.labelText = ""
}

// CommitLabel applies the typed label locally and returns the entry id and the
// trimmed label ("" clears it).
func (t *Tree) CommitLabel() (string, string) {
	if !t.labelEdit {
		return "", ""
	}
	id, label := t.labelTarget, strings.TrimSpace(t.labelText)
	t.labelEdit, t.labelTarget, t.labelText = false, "", ""
	if label == "" {
		delete(t.labelMap, id)
	} else {
		t.labelMap[id] = label
	}
	if t.filter == TreeFilterLabeledOnly {
		t.applyFilter()
	}
	return id, label
}

func (t *Tree) nearestIndex(id string) int {
	if len(t.visible) == 0 {
		return 0
	}
	indexByID := make(map[string]int, len(t.visible))
	for i, row := range t.visible {
		indexByID[row.entry.ID] = i
	}
	for current, steps := id, 0; current != "" && steps <= len(t.byID); steps++ {
		if index, ok := indexByID[current]; ok {
			return index
		}
		row := t.byID[current]
		if row == nil || row.entry.ParentID == nil {
			break
		}
		current = *row.entry.ParentID
	}
	return len(t.visible) - 1
}

// --- rendering -------------------------------------------------------------

func (t *Tree) pageSize() int {
	size := t.height - 5
	if size < 3 {
		size = 3
	}
	return size
}

// View renders the overlay: title, hints, search line, the visible rows, and a
// position counter.
func (t *Tree) View(theme Colors) string {
	width := t.width
	lines := make([]string, 0, t.pageSize()+5)
	title := "  Session tree"
	if t.filter != TreeFilterDefault {
		title += " [" + string(t.filter) + "]"
	}
	lines = append(lines, fg(theme, "borderAccent", text.Truncate(text.SanitizeLine(title), width, "…")))
	lines = append(lines, fg(theme, "dim", text.Truncate(text.SanitizeLine("  "+t.helpText()), width, "…")))
	search := "  Type to search: "
	if t.search == "" {
		search += fg(theme, "dim", "substring, case-insensitive")
	} else {
		search += fg(theme, "accent", t.search)
	}
	lines = append(lines, text.Truncate(text.SanitizeLine(search), width, "…"))

	size := t.pageSize()
	start := t.index - size/2
	if start > len(t.visible)-size {
		start = len(t.visible) - size
	}
	start = max(0, start)
	end := min(start+size, len(t.visible))
	if len(t.visible) == 0 {
		lines = append(lines, fg(theme, "muted", "  No entries found"))
	}
	for i := start; i < end; i++ {
		lines = append(lines, t.rowLine(theme, i, width))
	}
	status := fmt.Sprintf("  (%d/%d)", t.index+1, len(t.visible))
	if len(t.visible) == 0 {
		status = "  (0/0)"
	}
	lines = append(lines, fg(theme, "muted", status+t.statusLabels()))
	if t.labelEdit {
		lines = append(lines, fg(theme, "accent", "  label: "+t.labelText+"█"))
	}
	return strings.Join(lines, "\n")
}

func (t *Tree) helpText() string {
	return "↑/↓ move · ←/→ branch · pgup/pgdn page · shift+l label · " +
		"ctrl+d/t/u/l/a filters · ctrl+o cycle · enter select · esc close"
}

func (t *Tree) statusLabels() string {
	switch t.filter {
	case TreeFilterNoTools:
		return " [no-tools]"
	case TreeFilterUserOnly:
		return " [user]"
	case TreeFilterLabeledOnly:
		return " [labeled]"
	case TreeFilterAll:
		return " [all]"
	}
	return ""
}

func (t *Tree) rowLine(theme Colors, index, width int) string {
	row := t.visible[index]
	selected := index == t.index
	cursor := "  "
	if selected {
		cursor = fg(theme, "accent", "› ")
	}
	displayIndent := row.indent
	if t.multiple {
		displayIndent = max(0, displayIndent-1)
	}
	connector := row.showConnector && !row.virtualRoot
	connectorPosition := -1
	if connector {
		connectorPosition = displayIndent - 1
	}
	var prefix strings.Builder
	for i := 0; i < displayIndent*3; i++ {
		level, pos := i/3, i%3
		gutter, hasGutter := row.gutterAt(level)
		switch {
		case hasGutter:
			if pos == 0 && gutter.show {
				prefix.WriteString("│")
			} else {
				prefix.WriteString(" ")
			}
		case connector && level == connectorPosition:
			switch pos {
			case 0:
				if row.isLast {
					prefix.WriteString("└")
				} else {
					prefix.WriteString("├")
				}
			case 1:
				switch {
				case t.folded[row.entry.ID]:
					prefix.WriteString("⊞")
				case t.foldable(row.entry.ID):
					prefix.WriteString("⊟")
				default:
					prefix.WriteString("─")
				}
			default:
				prefix.WriteString(" ")
			}
		default:
			prefix.WriteString(" ")
		}
	}
	fold := ""
	if t.folded[row.entry.ID] && !connector {
		fold = fg(theme, "accent", "⊞ ")
	}
	path := ""
	if t.activePath[row.entry.ID] {
		path = fg(theme, "accent", "• ")
	}
	label := ""
	if value := t.labelMap[row.entry.ID]; value != "" {
		label = fg(theme, "warning", "["+value+"] ")
	}
	body := fg(theme, "dim", prefix.String()) + fold + path + label + text.SanitizeLine(t.displayText(theme, row))
	if selected {
		body = lipgloss.NewStyle().Bold(true).Render(body)
		if background := colorOf(theme, "selectedBg"); background != nil {
			body = lipgloss.NewStyle().Background(background).Render(body)
		}
	}
	return text.Truncate(cursor+body, width, "…")
}

func (t *Tree) displayText(theme Colors, row *treeRow) string {
	entry := row.entry
	switch entry.Type {
	case pi.EntryTypeMessage:
		if entry.Message == nil {
			return ""
		}
		message := entry.Message
		switch message.Role {
		case pi.RoleUser:
			return fg(theme, "accent", "user: ") + oneLine(message.TextContent())
		case pi.RoleAssistant:
			switch text := oneLine(message.TextContent()); {
			case text != "":
				return fg(theme, "success", "assistant: ") + text
			case message.StopReason == pi.StopReasonAborted:
				return fg(theme, "success", "assistant: ") + fg(theme, "muted", "(aborted)")
			default:
				return fg(theme, "success", "assistant: ") + fg(theme, "muted", "(no content)")
			}
		case pi.RoleToolResult:
			if call, ok := t.toolCalls[message.ToolCallID]; ok {
				return fg(theme, "muted", formatToolCall(call.name, call.args))
			}
			name := message.ToolName
			if name == "" {
				name = "tool"
			}
			return fg(theme, "muted", "["+name+"]")
		default:
			return fg(theme, "dim", "["+string(message.Role)+"]")
		}
	case pi.EntryTypeCustomMessage:
		return fg(theme, "dim", "["+entry.CustomType+"] ") + oneLine(entry.ContentText())
	case pi.EntryTypeCompaction:
		return fg(theme, "borderAccent", fmt.Sprintf("[compaction: %dk tokens]", entry.TokensBefore/1000))
	case pi.EntryTypeSessionInfo:
		name := entry.Name
		if name == "" {
			name = "empty"
		}
		return fg(theme, "dim", "[title: "+name+"]")
	case pi.EntryTypeModelChange:
		return fg(theme, "dim", "[model: "+entry.ModelID+"]")
	case pi.EntryTypeThinkingLevelChange:
		return fg(theme, "dim", "[thinking: "+entry.ThinkingLevel+"]")
	case pi.EntryTypeCustom:
		return fg(theme, "dim", "[custom: "+entry.CustomType+"]")
	case pi.EntryTypeLabel:
		label := "(cleared)"
		if entry.Label != nil && *entry.Label != "" {
			label = *entry.Label
		}
		return fg(theme, "dim", "[label: "+label+"]")
	default:
		return fg(theme, "dim", "["+entry.Type+"]")
	}
}

func (t *Tree) searchText(row *treeRow) string {
	parts := []string{}
	if label := t.labelMap[row.entry.ID]; label != "" {
		parts = append(parts, label)
	}
	entry := row.entry
	switch entry.Type {
	case pi.EntryTypeMessage:
		if entry.Message == nil {
			break
		}
		parts = append(parts, string(entry.Message.Role), entry.Message.TextContent())
	case pi.EntryTypeCustomMessage:
		parts = append(parts, entry.CustomType, entry.ContentText())
	case pi.EntryTypeCompaction:
		parts = append(parts, "compaction", entry.Summary)
	case pi.EntryTypeSessionInfo:
		parts = append(parts, "title", entry.Name)
	case pi.EntryTypeModelChange:
		parts = append(parts, "model", entry.ModelID)
	case pi.EntryTypeThinkingLevelChange:
		parts = append(parts, "thinking", entry.ThinkingLevel)
	case pi.EntryTypeCustom:
		parts = append(parts, "custom", entry.CustomType)
	case pi.EntryTypeLabel:
		parts = append(parts, "label")
		if entry.Label != nil {
			parts = append(parts, *entry.Label)
		}
	}
	return strings.Join(parts, " ")
}

// oneLine flattens message text onto a single line and caps its length.
func oneLine(text string) string {
	text = strings.NewReplacer("\n", " ", "\t", " ", "\r", " ").Replace(text)
	text = strings.Join(strings.Fields(text), " ")
	runes := []rune(text)
	if len(runes) > 200 {
		return string(runes[:200]) + "…"
	}
	return text
}

// formatToolCall summarizes a tool call the way pi's tree does.
func formatToolCall(name string, args map[string]any) string {
	arg := func(key, fallback string) string {
		value, ok := args[key].(string)
		if !ok || value == "" {
			return fallback
		}
		return value
	}
	switch name {
	case "read":
		return "[read: " + arg("path", arg("file_path", "")) + "]"
	case "write":
		return "[write: " + arg("path", arg("file_path", "")) + "]"
	case "edit":
		return "[edit: " + arg("path", arg("file_path", "")) + "]"
	case "bash":
		command := oneLine(arg("command", ""))
		runes := []rune(command)
		if len(runes) > 50 {
			return "[bash: " + string(runes[:50]) + "...]"
		}
		return "[bash: " + command + "]"
	case "grep":
		return "[grep: /" + arg("pattern", "") + "/ in " + arg("path", ".") + "]"
	case "find":
		return "[find: " + arg("pattern", "") + " in " + arg("path", ".") + "]"
	case "ls":
		return "[ls: " + arg("path", ".") + "]"
	}
	data, err := json.Marshal(args)
	if err != nil {
		return "[" + name + "]"
	}
	text := string(data)
	runes := []rune(text)
	if len(runes) > 40 {
		text = string(runes[:40]) + "..."
	}
	return "[" + name + ": " + text + "]"
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
