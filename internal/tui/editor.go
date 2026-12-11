package tui

import (
	"strings"

	"github.com/mattn/go-runewidth"
)

const (
	pasteFoldLines = 10
	editorMaxRows  = 8
	undoLimit      = 200
)

// Editor is the multi-line prompt editor. It handles CJK widths, pasted text
// folding, history, undo, and the !/!! shell modes (Standards.md §9.4).
type Editor struct {
	lines [][]rune
	row   int
	col   int

	width int

	history      []string
	historyIndex int
	historyDraft []rune

	pastes []paste

	undoStack []editorState
	redoStack []editorState
	killRing  []rune

	// generation increments on every change; the app uses it to invalidate
	// completion state without deep comparisons.
	generation int
}

type editorState struct {
	lines [][]rune
	row   int
	col   int
}

type paste struct {
	placeholder string
	content     string
}

// NewEditor returns an empty editor.
func NewEditor() *Editor {
	return &Editor{lines: [][]rune{{}}}
}

// SetWidth sets the editing width used for cursor placement and rendering.
func (e *Editor) SetWidth(width int) { e.width = width }

// Width returns the editing width.
func (e *Editor) Width() int { return e.width }

// Generation returns a counter that changes on every edit.
func (e *Editor) Generation() int { return e.generation }

// Text returns the buffer with paste placeholders kept as-is.
func (e *Editor) Text() string {
	var sb strings.Builder
	for i, line := range e.lines {
		if i > 0 {
			sb.WriteByte('\n')
		}
		sb.WriteString(string(line))
	}
	return sb.String()
}

// ExpandedText returns the buffer with paste placeholders replaced by the
// pasted content, in paste order.
func (e *Editor) ExpandedText() string {
	text := e.Text()
	for _, p := range e.pastes {
		text = strings.Replace(text, p.placeholder, p.content, 1)
	}
	return text
}

// SetText replaces the buffer and moves the cursor to the end.
func (e *Editor) SetText(text string) {
	e.pushUndo()
	e.lines = splitLines(text)
	e.row = len(e.lines) - 1
	e.col = len(e.lines[e.row])
	e.generation++
}

// Clear empties the editor.
func (e *Editor) Clear() {
	e.lines = [][]rune{{}}
	e.row, e.col = 0, 0
	e.pastes = nil
	e.generation++
}

// IsEmpty reports whether the buffer has no text.
func (e *Editor) IsEmpty() bool {
	return len(e.lines) == 1 && len(e.lines[0]) == 0
}

// Mode reports the shell mode of the current buffer.
type Mode int

// Editor modes.
const (
	ModePrompt     Mode = iota
	ModeBash            // !command: local, output shared with the model
	ModeBashSilent      // !!command: local, output stays in the terminal
)

// Mode detects !/!! at the start of the first line.
func (e *Editor) Mode() Mode {
	first := string(e.lines[0])
	switch {
	case strings.HasPrefix(first, "!!"):
		return ModeBashSilent
	case strings.HasPrefix(first, "!"):
		return ModeBash
	default:
		return ModePrompt
	}
}

// ShellCommand strips the !/!! prefix.
func (e *Editor) ShellCommand() string {
	first := string(e.lines[0])
	return strings.TrimPrefix(strings.TrimPrefix(first, "!!"), "!")
}

// Insert inserts text at the cursor, splitting on newlines.
func (e *Editor) Insert(text string) {
	if text == "" {
		return
	}
	e.pushUndo()
	e.insert(text)
	e.generation++
}

func (e *Editor) insert(text string) {
	parts := strings.Split(text, "\n")
	if len(parts) == 1 {
		e.insertRunes([]rune(text))
		return
	}
	line := e.lines[e.row]
	head := append([]rune(nil), line[:e.col]...)
	tail := append([]rune(nil), line[e.col:]...)
	e.lines[e.row] = append(head, []rune(parts[0])...)
	last := len(parts) - 1
	newLines := make([][]rune, 0, last)
	for _, middle := range parts[1:last] {
		newLines = append(newLines, []rune(middle))
	}
	newLines = append(newLines, append([]rune(parts[last]), tail...))
	e.lines = append(e.lines[:e.row+1], append(newLines, e.lines[e.row+1:]...)...)
	e.row += last
	e.col = len([]rune(parts[last]))
}

func (e *Editor) insertRunes(runes []rune) {
	if len(runes) == 0 {
		return
	}
	line := e.lines[e.row]
	merged := make([]rune, 0, len(line)+len(runes))
	merged = append(merged, line[:e.col]...)
	merged = append(merged, runes...)
	merged = append(merged, line[e.col:]...)
	e.lines[e.row] = merged
	e.col += len(runes)
}

// Paste folds long pastes into a "[pasted N lines]" placeholder.
func (e *Editor) Paste(content string) {
	content = strings.ReplaceAll(content, "\r\n", "\n")
	content = strings.ReplaceAll(content, "\r", "\n")
	lines := strings.Count(content, "\n") + 1
	if strings.TrimRight(content, "\n") == "" && lines <= 1 {
		return
	}
	if lines > pasteFoldLines {
		e.pushUndo()
		placeholder := placeholderFor(lines, e.pastes)
		e.pastes = append(e.pastes, paste{placeholder: placeholder, content: content})
		e.insert(placeholder)
		e.generation++
		return
	}
	e.Insert(content)
}

func placeholderFor(lines int, pastes []paste) string {
	base := "[pasted " + itoa(lines) + " lines]"
	candidate := base
	for i := 2; ; i++ {
		used := false
		for _, p := range pastes {
			if p.placeholder == candidate {
				used = true
				break
			}
		}
		if !used {
			return candidate
		}
		candidate = "[pasted " + itoa(lines) + " lines (" + itoa(i) + ")]"
	}
}

// NewLine inserts a line break (shift+enter / ctrl+j).
func (e *Editor) NewLine() { e.Insert("\n") }

// Backspace deletes the rune before the cursor.
func (e *Editor) Backspace() {
	if e.col == 0 {
		if e.row == 0 {
			return
		}
		e.pushUndo()
		prev := e.lines[e.row-1]
		e.col = len(prev)
		e.lines[e.row-1] = append(prev, e.lines[e.row]...)
		e.lines = append(e.lines[:e.row], e.lines[e.row+1:]...)
		e.row--
		e.generation++
		return
	}
	e.pushUndo()
	line := e.lines[e.row]
	e.lines[e.row] = append(line[:e.col-1:e.col-1], line[e.col:]...)
	e.col--
	e.generation++
}

// Delete removes the rune under the cursor.
func (e *Editor) Delete() {
	line := e.lines[e.row]
	if e.col >= len(line) {
		if e.row == len(e.lines)-1 {
			return
		}
		e.pushUndo()
		e.lines[e.row] = append(line, e.lines[e.row+1]...)
		e.lines = append(e.lines[:e.row+1], e.lines[e.row+2:]...)
		e.generation++
		return
	}
	e.pushUndo()
	e.lines[e.row] = append(line[:e.col:e.col], line[e.col+1:]...)
	e.generation++
}

// MoveLeft moves one rune left.
func (e *Editor) MoveLeft() {
	if e.col > 0 {
		e.col--
		return
	}
	if e.row > 0 {
		e.row--
		e.col = len(e.lines[e.row])
	}
}

// MoveRight moves one rune right.
func (e *Editor) MoveRight() {
	if e.col < len(e.lines[e.row]) {
		e.col++
		return
	}
	if e.row < len(e.lines)-1 {
		e.row++
		e.col = 0
	}
}

// MoveUp moves one line up, keeping the column when possible.
func (e *Editor) MoveUp() bool {
	if e.row == 0 {
		return false
	}
	e.row--
	if e.col > len(e.lines[e.row]) {
		e.col = len(e.lines[e.row])
	}
	return true
}

// MoveDown moves one line down, keeping the column when possible.
func (e *Editor) MoveDown() bool {
	if e.row >= len(e.lines)-1 {
		return false
	}
	e.row++
	if e.col > len(e.lines[e.row]) {
		e.col = len(e.lines[e.row])
	}
	return true
}

// MoveLineStart moves to column 0.
func (e *Editor) MoveLineStart() { e.col = 0 }

// MoveLineEnd moves past the last rune of the line.
func (e *Editor) MoveLineEnd() { e.col = len(e.lines[e.row]) }

// MoveWordLeft moves to the start of the previous word.
func (e *Editor) MoveWordLeft() {
	line := e.lines[e.row]
	if e.col == 0 {
		e.MoveLeft()
		return
	}
	i := e.col
	for i > 0 && !isWordRune(line[i-1]) {
		i--
	}
	for i > 0 && isWordRune(line[i-1]) {
		i--
	}
	e.col = i
}

// MoveWordRight moves past the next word.
func (e *Editor) MoveWordRight() {
	line := e.lines[e.row]
	i := e.col
	for i < len(line) && !isWordRune(line[i]) {
		i++
	}
	for i < len(line) && isWordRune(line[i]) {
		i++
	}
	if i == len(line) && e.row < len(e.lines)-1 {
		e.row++
		e.col = 0
		return
	}
	e.col = i
}

// DeleteWordBackward deletes the word before the cursor.
func (e *Editor) DeleteWordBackward() {
	if e.col == 0 && e.row == 0 {
		return
	}
	e.pushUndo()
	endRow, endCol := e.row, e.col
	e.MoveWordLeft()
	e.deleteBetween(e.row, e.col, endRow, endCol)
	e.generation++
}

// DeleteWordForward deletes the word after the cursor.
func (e *Editor) DeleteWordForward() {
	if e.row == len(e.lines)-1 && e.col >= len(e.lines[e.row]) {
		return
	}
	e.pushUndo()
	startRow, startCol := e.row, e.col
	e.MoveWordRight()
	e.deleteBetween(startRow, startCol, e.row, e.col)
	e.row, e.col = startRow, startCol
	e.generation++
}

// deleteBetween removes the text between two positions, joining lines when
// the range crosses a line break.
func (e *Editor) deleteBetween(startRow, startCol, endRow, endCol int) {
	if startRow > endRow || (startRow == endRow && startCol >= endCol) {
		return
	}
	if startRow == endRow {
		line := e.lines[startRow]
		e.lines[startRow] = append(line[:startCol:startCol], line[endCol:]...)
		return
	}
	head := e.lines[startRow][:startCol]
	tail := e.lines[endRow][endCol:]
	merged := append(append([]rune(nil), head...), tail...)
	e.lines[startRow] = merged
	e.lines = append(e.lines[:startRow+1], e.lines[endRow+1:]...)
	e.row, e.col = startRow, startCol
}

// DeleteToLineStart deletes from the line start to the cursor.
func (e *Editor) DeleteToLineStart() {
	if e.col == 0 {
		return
	}
	e.pushUndo()
	e.killRing = append([]rune(nil), e.lines[e.row][:e.col]...)
	e.lines[e.row] = append([]rune(nil), e.lines[e.row][e.col:]...)
	e.col = 0
	e.generation++
}

// DeleteToLineEnd deletes from the cursor to the line end.
func (e *Editor) DeleteToLineEnd() {
	line := e.lines[e.row]
	if e.col >= len(line) {
		return
	}
	e.pushUndo()
	e.killRing = append([]rune(nil), line[e.col:]...)
	e.lines[e.row] = line[:e.col:e.col]
	e.generation++
}

// Yank inserts the most recently killed text.
func (e *Editor) Yank() {
	if len(e.killRing) == 0 {
		return
	}
	e.Insert(string(e.killRing))
}

// Undo restores the previous buffer state.
func (e *Editor) Undo() {
	if len(e.undoStack) == 0 {
		return
	}
	e.redoStack = append(e.redoStack, e.state())
	last := e.undoStack[len(e.undoStack)-1]
	e.undoStack = e.undoStack[:len(e.undoStack)-1]
	e.restore(last)
	e.generation++
}

func (e *Editor) pushUndo() {
	e.undoStack = append(e.undoStack, e.state())
	if len(e.undoStack) > undoLimit {
		e.undoStack = e.undoStack[len(e.undoStack)-undoLimit:]
	}
	e.redoStack = nil
}

func (e *Editor) state() editorState {
	lines := make([][]rune, len(e.lines))
	for i, line := range e.lines {
		lines[i] = append([]rune(nil), line...)
	}
	return editorState{lines: lines, row: e.row, col: e.col}
}

func (e *Editor) restore(state editorState) {
	e.lines = state.lines
	e.row = state.row
	e.col = state.col
}

// AddHistory records a submitted prompt.
func (e *Editor) AddHistory(text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	if len(e.history) > 0 && e.history[len(e.history)-1] == text {
		return
	}
	e.history = append(e.history, text)
	if len(e.history) > 100 {
		e.history = e.history[len(e.history)-100:]
	}
	e.historyIndex = len(e.history)
}

// History returns the recorded history.
func (e *Editor) History() []string { return append([]string(nil), e.history...) }

// HistoryPrev moves to the previous history entry. It reports false when the
// cursor is not on the first line or there is no older entry.
func (e *Editor) HistoryPrev() bool {
	if e.row != 0 || len(e.history) == 0 {
		return false
	}
	if e.historyIndex == len(e.history) {
		e.historyDraft = append([]rune(nil), e.lines[0]...)
	}
	if e.historyIndex == 0 {
		return false
	}
	e.historyIndex--
	e.SetText(e.history[e.historyIndex])
	return true
}

// HistoryNext moves to the next history entry, restoring the draft at the end.
func (e *Editor) HistoryNext() bool {
	if e.row != 0 || len(e.history) == 0 || e.historyIndex >= len(e.history) {
		return false
	}
	e.historyIndex++
	if e.historyIndex == len(e.history) {
		e.SetText(string(e.historyDraft))
		return true
	}
	e.SetText(e.history[e.historyIndex])
	return true
}

// Cursor returns the rune row/column of the cursor.
func (e *Editor) Cursor() (row, col int) { return e.row, e.col }

// Render returns the editor's display lines and the cursor position within
// them. The cursor is measured in terminal cells relative to the block.
func (e *Editor) Render() ([]string, int, int) {
	width := e.width
	if width < 10 {
		width = 10
	}
	prefix, prefixWidth := e.renderPrefix()
	textWidth := width - prefixWidth
	if textWidth < 1 {
		textWidth = 1
	}
	var (
		lines     []string
		cursorRow int
		cursorCol int
	)
	for i, logical := range e.lines {
		chunks := wrapRunes(logical, textWidth)
		runeIndex := 0
		for j, chunk := range chunks {
			rowPrefix := strings.Repeat(" ", prefixWidth)
			if i == 0 && j == 0 {
				rowPrefix = prefix
			}
			pad := ""
			if i == e.row && e.col >= runeIndex && e.col <= runeIndex+len(chunk) {
				within := e.col - runeIndex
				cursorRow = len(lines)
				cursorCol = prefixWidth + displayWidth(chunk[:within])
				if within >= len(chunk) {
					pad = " "
				}
			}
			lines = append(lines, rowPrefix+string(chunk)+pad)
			runeIndex += len(chunk)
		}
	}
	return lines, cursorRow, cursorCol
}

func (e *Editor) renderPrefix() (string, int) {
	switch e.Mode() {
	case ModeBash:
		return "! ", 2
	case ModeBashSilent:
		return "!! ", 3
	default:
		return "❯ ", 2
	}
}

func displayWidth(runes []rune) int {
	width := 0
	for _, r := range runes {
		width += runewidth.RuneWidth(r)
	}
	return width
}

func wrapRunes(line []rune, width int) [][]rune {
	if width < 1 {
		width = 1
	}
	if len(line) == 0 {
		return [][]rune{{}}
	}
	var chunks [][]rune
	current := []rune{}
	used := 0
	for _, r := range line {
		w := runewidth.RuneWidth(r)
		if used+w > width && len(current) > 0 {
			chunks = append(chunks, current)
			current = []rune{}
			used = 0
		}
		current = append(current, r)
		used += w
	}
	chunks = append(chunks, current)
	return chunks
}

func splitLines(text string) [][]rune {
	parts := strings.Split(text, "\n")
	lines := make([][]rune, len(parts))
	for i, part := range parts {
		lines[i] = []rune(part)
	}
	if len(lines) == 0 {
		lines = [][]rune{{}}
	}
	return lines
}

func isWordRune(r rune) bool {
	return r == '_' || r == '-' || (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r > 127
}

func itoa(value int) string {
	if value == 0 {
		return "0"
	}
	var digits []byte
	for value > 0 {
		digits = append([]byte{byte('0' + value%10)}, digits...)
		value /= 10
	}
	return string(digits)
}
