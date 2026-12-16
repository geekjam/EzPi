package picker

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/geekjam/ezpi/internal/pi"
)

func linkEntry(id, parent string, entry *pi.Entry) *pi.Entry {
	entry.ID = id
	if parent != "" {
		p := parent
		entry.ParentID = &p
	}
	return entry
}

func userEntry(id, parent, text string) *pi.Entry {
	return linkEntry(id, parent, pi.NewMessageEntry(pi.NewUserMessage(text)))
}

func assistantEntry(id, parent, text string) *pi.Entry {
	message := pi.NewAssistantMessage(pi.NewTextBlock(text))
	message.StopReason = pi.StopReasonStop
	return linkEntry(id, parent, pi.NewMessageEntry(message))
}

func toolAssistantEntry(id, parent, callID string) *pi.Entry {
	message := pi.NewAssistantMessage(pi.NewToolCallBlock(callID, "bash", map[string]any{"command": "echo hi"}))
	message.StopReason = pi.StopReasonToolUse
	return linkEntry(id, parent, pi.NewMessageEntry(message))
}

func toolResultEntry(id, parent, callID string) *pi.Entry {
	return linkEntry(id, parent, pi.NewMessageEntry(pi.NewToolResultMessage(callID, "bash", "out", false)))
}

func labelEntry(id, parent, target, label string) *pi.Entry {
	entry := &pi.Entry{Type: pi.EntryTypeLabel, TargetID: target}
	if label != "" {
		value := label
		entry.Label = &value
	}
	return linkEntry(id, parent, entry)
}

func visibleIDs(tree *Tree) []string {
	ids := make([]string, 0, len(tree.visible))
	for _, row := range tree.visible {
		ids = append(ids, row.entry.ID)
	}
	return ids
}

func renderedText(tree *Tree) string {
	return ansi.Strip(tree.View(nil))
}

func lineWith(text, needle string) bool {
	return strings.Contains(text, needle)
}

// chainTree builds root -> child -> grandchild.
func chainTree() []*pi.Entry {
	return []*pi.Entry{
		userEntry("a1", "", "root"),
		assistantEntry("a2", "a1", "middle"),
		userEntry("a3", "a2", "leaf"),
	}
}

func TestTreeSingleChainStaysFlat(t *testing.T) {
	tree := NewTree(chainTree(), "a3", nil, "default")
	for _, row := range tree.visible {
		if row.indent != 0 || row.showConnector {
			t.Errorf("row %s indent=%d connector=%v", row.entry.ID, row.indent, row.showConnector)
		}
	}
	text := renderedText(tree)
	for _, unwanted := range []string{"├", "└", "│"} {
		if strings.Contains(text, unwanted) {
			t.Errorf("single chain must not draw %q:\n%s", unwanted, text)
		}
	}
	if !strings.Contains(text, "user: root") || !strings.Contains(text, "assistant: middle") {
		t.Errorf("rows missing:\n%s", text)
	}
	if !strings.Contains(text, "(3/3)") {
		t.Errorf("status line missing:\n%s", text)
	}
}

func TestTreeBranchConnectors(t *testing.T) {
	entries := []*pi.Entry{
		userEntry("a1", "", "root"),
		assistantEntry("a2", "a1", "left"),
		assistantEntry("a3", "a2", "left child"),
		assistantEntry("a4", "a1", "right"),
	}
	tree := NewTree(entries, "a3", nil, "default")
	ids := visibleIDs(tree)
	if len(ids) != 4 || ids[0] != "a1" || ids[1] != "a2" || ids[2] != "a3" || ids[3] != "a4" {
		t.Fatalf("order = %v, want the active branch first", ids)
	}
	text := renderedText(tree)
	if !strings.Contains(text, "├") {
		t.Errorf("first branch needs a tee connector:\n%s", text)
	}
	if !strings.Contains(text, "└─") {
		t.Errorf("last branch needs an elbow connector:\n%s", text)
	}
	if !strings.Contains(text, "│") {
		t.Errorf("grandchildren need a gutter:\n%s", text)
	}
	if !strings.Contains(text, "⊟") {
		t.Errorf("a foldable segment start needs the minus marker:\n%s", text)
	}
}

func TestTreeMultipleRootsStartAtColumnZero(t *testing.T) {
	entries := []*pi.Entry{
		userEntry("a1", "", "one"),
		userEntry("a2", "", "two"),
		assistantEntry("b1", "a1", "child"),
	}
	tree := NewTree(entries, "b1", nil, "default")
	if !tree.multiple {
		t.Fatal("two roots must be treated as multiple roots")
	}
	byID := map[string]*treeRow{}
	for _, row := range tree.visible {
		byID[row.entry.ID] = row
	}
	if byID["a1"].indent != 1 || !byID["a1"].virtualRoot {
		t.Errorf("root row = indent %d virtual %v", byID["a1"].indent, byID["a1"].virtualRoot)
	}
	if byID["b1"].indent != 2 {
		t.Errorf("branch child indent = %d, want 2", byID["b1"].indent)
	}
	text := renderedText(tree)
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, "user: one") || strings.Contains(line, "user: two") {
			body := line
			if len(body) > 2 {
				body = body[2:] // the two-cell cursor column is not tree indentation
			}
			if strings.HasPrefix(body, " ") {
				t.Errorf("multiple roots must start at column zero: %q", line)
			}
		}
	}
}

func TestTreeFilterMatrix(t *testing.T) {
	label := "checkpoint"
	entries := []*pi.Entry{
		userEntry("a1", "", "hello"),
		assistantEntry("a2", "a1", "answer"),
		toolAssistantEntry("a3", "a2", "call_1"),
		toolResultEntry("a4", "a3", "call_1"),
		linkEntry("a5", "a4", &pi.Entry{Type: pi.EntryTypeCompaction, Summary: "old", TokensBefore: 12000}),
		linkEntry("a6", "a5", &pi.Entry{Type: pi.EntryTypeSessionInfo, Name: "demo"}),
		linkEntry("a7", "a6", &pi.Entry{Type: pi.EntryTypeModelChange, ModelID: "fake"}),
		linkEntry("a8", "a7", &pi.Entry{Type: pi.EntryTypeThinkingLevelChange, ThinkingLevel: "high"}),
		linkEntry("a9", "a8", &pi.Entry{
			Type: pi.EntryTypeCustomMessage, CustomType: "ezpi.branch",
			Content: []pi.ContentBlock{pi.NewTextBlock("[memory] page.md")},
		}),
		linkEntry("a10", "a9", &pi.Entry{Type: pi.EntryTypeLabel, TargetID: "a1", Label: &label}),
		linkEntry("a11", "a10", &pi.Entry{
			Type: pi.EntryTypeCustom, CustomType: "ezpi.tree", Data: map[string]any{"leaf": "a8"},
		}),
		linkEntry("a12", "a11", &pi.Entry{Type: pi.EntryTypeCustom, CustomType: "other", Data: map[string]any{}}),
	}
	leaf := "a8"
	tests := []struct {
		filter TreeFilter
		want   []string
	}{
		{TreeFilterDefault, []string{"a1", "a2", "a4", "a5", "a9"}},
		{TreeFilterNoTools, []string{"a1", "a2", "a5", "a9"}},
		{TreeFilterUserOnly, []string{"a1"}},
		{TreeFilterLabeledOnly, []string{"a1"}},
		{TreeFilterAll, []string{"a1", "a2", "a4", "a5", "a6", "a7", "a8", "a9", "a10", "a12"}},
	}
	for _, test := range tests {
		t.Run(string(test.filter), func(t *testing.T) {
			tree := NewTree(entries, leaf, map[string]string{"a1": label}, string(test.filter))
			got := visibleIDs(tree)
			if len(got) != len(test.want) {
				t.Fatalf("visible = %v, want %v", got, test.want)
			}
			for i := range got {
				if got[i] != test.want[i] {
					t.Fatalf("visible = %v, want %v", got, test.want)
				}
			}
			if strings.Contains(strings.Join(got, ","), "a11") {
				t.Errorf("the position marker must be hidden in every filter: %v", got)
			}
		})
	}
}

func TestTreeKeepsLeafAssistantWithoutText(t *testing.T) {
	entries := []*pi.Entry{
		userEntry("a1", "", "hello"),
		toolAssistantEntry("a2", "a1", "call_1"),
	}
	tree := NewTree(entries, "a2", nil, "default")
	ids := visibleIDs(tree)
	if len(ids) != 2 || ids[1] != "a2" {
		t.Errorf("current leaf must stay visible: %v", ids)
	}
}

func TestTreeNearestVisibleAncestorAfterFilter(t *testing.T) {
	entries := []*pi.Entry{
		userEntry("a1", "", "hello"),
		assistantEntry("a2", "a1", "answer"),
	}
	tree := NewTree(entries, "a2", nil, "user-only")
	selected, ok := tree.Selected()
	if !ok || selected.ID != "a1" {
		t.Fatalf("selection = %+v, want the nearest visible ancestor", selected)
	}
}

func TestTreeFoldAndUnfold(t *testing.T) {
	entries := []*pi.Entry{
		userEntry("a1", "", "root"),
		assistantEntry("a2", "a1", "left"),
		assistantEntry("a3", "a2", "left child"),
		assistantEntry("a4", "a2", "left child 2"),
		assistantEntry("a5", "a1", "right"),
	}
	tree := NewTree(entries, "a2", nil, "default")
	if !strings.Contains(renderedText(tree), "⊟") {
		t.Fatalf("branch point must advertise folding:\n%s", renderedText(tree))
	}
	tree.FoldOrUp()
	ids := visibleIDs(tree)
	if len(ids) != 3 || ids[0] != "a1" || ids[1] != "a2" || ids[2] != "a5" {
		t.Fatalf("folded visible = %v", ids)
	}
	if text := renderedText(tree); !strings.Contains(text, "⊞") {
		t.Errorf("folded branch needs the plus marker:\n%s", text)
	}
	tree.UnfoldOrDown()
	if ids := visibleIDs(tree); len(ids) != 5 {
		t.Errorf("unfolded visible = %v", ids)
	}
}

func TestTreeFoldFilteredChildStaysHidden(t *testing.T) {
	entries := []*pi.Entry{
		userEntry("a1", "", "root"),
		assistantEntry("a2", "a1", "left"),
		assistantEntry("a3", "a1", "right"),
	}
	tree := NewTree(entries, "a2", nil, "default")
	tree.FoldOrUp()
	tree.SetFilter(TreeFilterAll)
	if ids := visibleIDs(tree); len(ids) != 3 {
		t.Errorf("changing the filter must clear folding: %v", ids)
	}
}

func TestTreeActivePathMarker(t *testing.T) {
	entries := []*pi.Entry{
		userEntry("a1", "", "root"),
		assistantEntry("a2", "a1", "left"),
		assistantEntry("a3", "a1", "right"),
	}
	tree := NewTree(entries, "a3", nil, "default")
	text := renderedText(tree)
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, "user: root") || strings.Contains(line, "assistant: right") {
			if !strings.Contains(line, "• ") {
				t.Errorf("active path marker missing on %q", line)
			}
		}
		if strings.Contains(line, "assistant: left") && strings.Contains(line, "• ") {
			t.Errorf("inactive branch marked active: %q", line)
		}
	}
}

func TestTreeLabelAndToolSummary(t *testing.T) {
	label := "checkpoint"
	entries := []*pi.Entry{
		userEntry("a1", "", "hello"),
		toolAssistantEntry("a2", "a1", "call_1"),
		toolResultEntry("a3", "a2", "call_1"),
	}
	tree := NewTree(entries, "a3", map[string]string{"a3": label}, "labeled-only")
	text := renderedText(tree)
	if !strings.Contains(text, "[checkpoint]") {
		t.Errorf("label missing:\n%s", text)
	}
	if !strings.Contains(text, "[bash: echo hi]") {
		t.Errorf("tool result summary missing:\n%s", text)
	}
}

func TestTreeSearchAndClear(t *testing.T) {
	entries := []*pi.Entry{
		userEntry("a1", "", "deploy the service"),
		userEntry("a2", "a1", "unrelated work"),
	}
	tree := NewTree(entries, "a2", nil, "user-only")
	tree.AppendSearch("deploy")
	if ids := visibleIDs(tree); len(ids) != 1 || ids[0] != "a1" {
		t.Fatalf("search visible = %v", ids)
	}
	tree.AppendSearch("X")
	if ids := visibleIDs(tree); len(ids) != 0 {
		t.Fatalf("search visible = %v", ids)
	}
	if !tree.BackspaceSearch() {
		t.Error("backspace must drop the last character")
	}
	if ids := visibleIDs(tree); len(ids) != 1 {
		t.Fatalf("after backspace visible = %v", ids)
	}
	if !tree.ClearSearch() || tree.Search() != "" {
		t.Errorf("search = %q", tree.Search())
	}
	if tree.ClearSearch() {
		t.Error("clearing an empty search must report false")
	}
	if ids := visibleIDs(tree); len(ids) != 2 {
		t.Fatalf("after clear visible = %v", ids)
	}
}

func TestTreeEmptyAndMove(t *testing.T) {
	tree := NewTree(nil, "", nil, "default")
	if _, ok := tree.Selected(); ok {
		t.Error("empty tree must have no selection")
	}
	tree.Move(1)
	tree.Page(1)
	text := renderedText(tree)
	if !strings.Contains(text, "No entries found") || !strings.Contains(text, "(0/0)") {
		t.Errorf("empty view:\n%s", text)
	}
}

func TestTreeMoveWrapsAndPages(t *testing.T) {
	entries := []*pi.Entry{
		userEntry("a1", "", "one"),
		userEntry("a2", "a1", "two"),
		userEntry("a3", "a2", "three"),
	}
	tree := NewTree(entries, "a1", nil, "default")
	tree.Move(-1)
	if id := tree.selectedID(); id != "a3" {
		t.Errorf("selection = %q, want wrap to a3", id)
	}
	tree.Move(1)
	if id := tree.selectedID(); id != "a1" {
		t.Errorf("selection = %q", id)
	}
	tree.Page(1)
	if id := tree.selectedID(); id != "a3" {
		t.Errorf("page down selection = %q", id)
	}
	tree.Page(-1)
	if id := tree.selectedID(); id != "a1" {
		t.Errorf("page up selection = %q", id)
	}
}

func TestTreeLabelEditFlow(t *testing.T) {
	entries := []*pi.Entry{userEntry("a1", "", "hello")}
	tree := NewTree(entries, "a1", nil, "default")
	if !tree.BeginLabel() || !tree.Renaming() {
		t.Fatal("label editing did not start")
	}
	tree.SetLabelText("  keep  ")
	id, label := tree.CommitLabel()
	if id != "a1" || label != "keep" {
		t.Fatalf("commit = %q, %q", id, label)
	}
	if tree.Renaming() {
		t.Error("editing must stop after commit")
	}
	if !strings.Contains(renderedText(tree), "[keep]") {
		t.Error("committed label missing from the view")
	}
	tree.BeginLabel()
	tree.SetLabelText("")
	if id, label := tree.CommitLabel(); id != "a1" || label != "" {
		t.Fatalf("clear commit = %q, %q", id, label)
	}
	if strings.Contains(renderedText(tree), "[keep]") {
		t.Error("cleared label still rendered")
	}
}

func TestTreeCycleFilterAndParse(t *testing.T) {
	if got := ParseTreeFilter("bogus"); got != TreeFilterDefault {
		t.Errorf("bogus filter = %q", got)
	}
	if got := ParseTreeFilter("no-tools"); got != TreeFilterNoTools {
		t.Errorf("no-tools filter = %q", got)
	}
	tree := NewTree(chainTree(), "a3", nil, "default")
	tree.CycleFilter(1)
	if tree.Filter() != TreeFilterNoTools {
		t.Errorf("cycle forward = %q", tree.Filter())
	}
	tree.CycleFilter(-2)
	if tree.Filter() != TreeFilterAll {
		t.Errorf("cycle backward = %q", tree.Filter())
	}
}

func TestTreeCustomAndCompactionLabels(t *testing.T) {
	entries := []*pi.Entry{
		userEntry("a1", "", "hello"),
		linkEntry("a2", "a1", &pi.Entry{Type: pi.EntryTypeCompaction, Summary: "old", TokensBefore: 12000}),
		linkEntry("a3", "a2", &pi.Entry{Type: pi.EntryTypeCustom, CustomType: "other"}),
	}
	tree := NewTree(entries, "a3", nil, "all")
	text := renderedText(tree)
	if !strings.Contains(text, "[compaction: 12k tokens]") {
		t.Errorf("compaction row:\n%s", text)
	}
	if !strings.Contains(text, "[custom: other]") {
		t.Errorf("custom row:\n%s", text)
	}
}

func TestTreeTruncatesWideRows(t *testing.T) {
	entries := []*pi.Entry{
		userEntry("a1", "", "中文内容很长很长很长很长很长很长很长很长很长很长很长很长"),
		assistantEntry("a2", "a1", "日本語の長いテキスト日本語の長いテキスト日本語の長いテキスト"),
	}
	tree := NewTree(entries, "a2", nil, "default")
	tree.SetSize(30, 10)
	for _, line := range strings.Split(renderedText(tree), "\n") {
		if width := lipgloss.Width(line); width > 30 {
			t.Errorf("line width %d > 30: %q", width, line)
		}
	}
}
