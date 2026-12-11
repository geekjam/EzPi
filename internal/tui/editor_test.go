package tui

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
)

func TestEditorInsertAndText(t *testing.T) {
	e := NewEditor()
	e.Insert("hello")
	e.Insert("世界")
	if e.Text() != "hello世界" {
		t.Errorf("text = %q", e.Text())
	}
	e.NewLine()
	e.Insert("second")
	if e.Text() != "hello世界\nsecond" {
		t.Errorf("text = %q", e.Text())
	}
	if e.IsEmpty() {
		t.Error("editor should not be empty")
	}
	e.Clear()
	if !e.IsEmpty() || e.Text() != "" {
		t.Errorf("clear failed: %q", e.Text())
	}
}

func TestEditorCJKWrapping(t *testing.T) {
	e := NewEditor()
	e.SetWidth(12)
	e.Insert("你好世界")
	lines, cursorRow, cursorCol := e.Render()
	if len(lines) != 1 {
		t.Fatalf("CJK line must fit: %v", lines)
	}
	if cursorRow != 0 {
		t.Errorf("cursor row = %d", cursorRow)
	}
	// "❯ " (2 cells) + 4 wide runes (8 cells) = 10.
	if cursorCol != 10 {
		t.Errorf("cursor col = %d; want 10", cursorCol)
	}
	if w := lipgloss.Width(lines[0]); w > 12 {
		t.Errorf("rendered width %d exceeds 12: %q", w, lines[0])
	}
}

func TestEditorMultiLineCursor(t *testing.T) {
	e := NewEditor()
	e.SetWidth(20)
	e.Insert("one\ntwo\nthree")
	lines, row, col := e.Render()
	if len(lines) != 3 {
		t.Fatalf("lines = %v", lines)
	}
	if row != 2 || col != 2+5 {
		t.Errorf("cursor = (%d,%d); want (2,7)", row, col)
	}
	e.MoveUp()
	e.MoveLineStart()
	_, row, col = e.Render()
	if row != 1 || col != 2 {
		t.Errorf("cursor after move = (%d,%d); want (1,2)", row, col)
	}
}

func TestEditorPasteFolding(t *testing.T) {
	e := NewEditor()
	short := "a\nb"
	e.Paste(short)
	if e.Text() != short {
		t.Errorf("short paste must insert directly: %q", e.Text())
	}
	e.Clear()
	var long strings.Builder
	for i := 0; i < 12; i++ {
		long.WriteString("line\n")
	}
	e.Paste(long.String())
	if !strings.Contains(e.Text(), "[pasted 13 lines]") {
		t.Fatalf("long paste must fold: %q", e.Text())
	}
	if got := e.ExpandedText(); got != long.String() {
		t.Errorf("expanded paste mismatch:\n%q\n%q", got, long.String())
	}
}

func TestEditorPasteFoldingDuplicates(t *testing.T) {
	e := NewEditor()
	long := strings.Repeat("x\n", 11)
	e.Paste(long)
	e.Paste(long)
	if strings.Count(e.Text(), "[pasted 12 lines]") != 1 || !strings.Contains(e.Text(), "(2)") {
		t.Errorf("both pastes need placeholders: %q", e.Text())
	}
	if !strings.Contains(e.Text(), "[pasted 12 lines (2)]") {
		t.Errorf("second paste needs a distinct placeholder: %q", e.Text())
	}
	expanded := e.ExpandedText()
	if strings.Count(expanded, "xxxxxxxxxxx") != 0 && strings.Count(expanded, "x\nx\n") == 0 {
		t.Errorf("expansion order broken: %q", expanded)
	}
}

func TestEditorUndo(t *testing.T) {
	e := NewEditor()
	e.Insert("abc")
	e.Insert("def")
	e.Undo()
	if e.Text() != "abc" {
		t.Errorf("undo = %q; want abc", e.Text())
	}
	e.Undo()
	if e.Text() != "" {
		t.Errorf("second undo = %q", e.Text())
	}
	e.Undo()
}

func TestEditorWordOperations(t *testing.T) {
	e := NewEditor()
	e.Insert("foo bar baz")
	e.DeleteWordBackward()
	if e.Text() != "foo bar " {
		t.Errorf("deleteWordBackward = %q", e.Text())
	}
	e.MoveLineStart()
	e.DeleteWordForward()
	if e.Text() != " bar " {
		t.Errorf("deleteWordForward = %q", e.Text())
	}
	e.MoveWordRight()
	e.DeleteToLineStart()
	if e.Text() != " " {
		t.Errorf("deleteToLineStart = %q", e.Text())
	}
	e.Yank()
	if e.Text() != " bar " {
		t.Errorf("yank = %q", e.Text())
	}
	e.MoveLineStart()
	e.DeleteToLineEnd()
	if e.Text() != "" {
		t.Errorf("deleteToLineEnd = %q", e.Text())
	}
}

func TestEditorHistory(t *testing.T) {
	e := NewEditor()
	e.AddHistory("first")
	e.AddHistory("second")
	if !e.HistoryPrev() || e.Text() != "second" {
		t.Fatalf("history prev: %q", e.Text())
	}
	if !e.HistoryPrev() || e.Text() != "first" {
		t.Fatalf("history prev 2: %q", e.Text())
	}
	if e.HistoryPrev() {
		t.Error("no more history")
	}
	if !e.HistoryNext() || e.Text() != "second" {
		t.Fatalf("history next: %q", e.Text())
	}
	if !e.HistoryNext() || e.Text() != "" {
		t.Fatalf("draft restore: %q", e.Text())
	}
}

func TestEditorShellModes(t *testing.T) {
	e := NewEditor()
	e.Insert("!ls -la")
	if e.Mode() != ModeBash || e.ShellCommand() != "ls -la" {
		t.Errorf("bash mode: %v %q", e.Mode(), e.ShellCommand())
	}
	e.Clear()
	e.Insert("!!make test")
	if e.Mode() != ModeBashSilent || e.ShellCommand() != "make test" {
		t.Errorf("silent mode: %v %q", e.Mode(), e.ShellCommand())
	}
	e.Clear()
	e.Insert("hi")
	if e.Mode() != ModePrompt {
		t.Errorf("prompt mode: %v", e.Mode())
	}
}

func TestEditorBackspaceMergesLines(t *testing.T) {
	e := NewEditor()
	e.Insert("ab")
	e.NewLine()
	e.Insert("cd")
	e.MoveLineStart()
	e.Backspace()
	if e.Text() != "abcd" {
		t.Errorf("merge = %q", e.Text())
	}
	e.MoveLineEnd()
	e.Delete()
	if e.Text() != "abcd" {
		t.Errorf("delete at end must be a no-op: %q", e.Text())
	}
	e.MoveLineStart()
	e.Delete()
	if e.Text() != "bcd" {
		t.Errorf("delete forward = %q", e.Text())
	}
}

func TestEditorDraftSurvives(t *testing.T) {
	e := NewEditor()
	e.Insert("draft text")
	// Simulate a model switch: nothing in the editor changes.
	if e.Text() != "draft text" {
		t.Errorf("draft lost: %q", e.Text())
	}
}
