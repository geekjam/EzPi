package tui

import (
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/geekjam/ezpi/internal/text"
	"github.com/geekjam/ezpi/internal/tui/render"
)

// EntryKind identifies one transcript block.
type EntryKind int

// Transcript entry kinds.
const (
	EntryUser EntryKind = iota
	EntryAssistant
	EntryThinking
	EntryTool
	EntryNote
	EntryHeader
)

// Entry is one block in the transcript.
type Entry struct {
	Kind EntryKind
	Text string
	Tool render.ToolCall

	// expanded overrides the global fold state (ctrl+o on one entry).
	expanded *bool
	cacheKey string
	cache    []string
}

// Transcript is the scrollable message list. It caches rendered lines and
// only re-renders an entry when its fold state, the width, or the theme
// change (Standards.md §9.2).
type Transcript struct {
	entries []*Entry
	width   int
	height  int

	theme        *Theme
	themeVersion int
	keyExpand    string
	hideThinking bool

	globalExpanded bool
	kindFold       map[EntryKind]bool

	follow     bool
	anchor     int
	anchorLine int

	lines  []string
	starts []int
}

// NewTranscript returns a transcript for a theme.
func NewTranscript(theme *Theme) *Transcript {
	return &Transcript{theme: theme, follow: true, keyExpand: "ctrl+o"}
}

// SetSize updates the viewport size.
func (t *Transcript) SetSize(width, height int) {
	if width < 20 {
		width = 20
	}
	if height < 1 {
		height = 1
	}
	if t.width == width && t.height == height {
		return
	}
	t.width, t.height = width, height
	t.invalidate()
}

// SetTheme swaps the palette and invalidates every cached block.
func (t *Transcript) SetTheme(theme *Theme) {
	t.theme = theme
	t.themeVersion++
	t.invalidate()
}

// SetKeyExpand changes the hint key shown in collapsed tool output.
func (t *Transcript) SetKeyExpand(key string) {
	t.keyExpand = key
}

// SetHideThinking folds thinking blocks even when the transcript is expanded
// (settings.hideThinkingBlock).
func (t *Transcript) SetHideThinking(hidden bool) {
	if t.hideThinking == hidden {
		return
	}
	t.hideThinking = hidden
	t.invalidate()
}

// Len returns the number of entries.
func (t *Transcript) Len() int { return len(t.entries) }

// Entry returns one entry by index.
func (t *Transcript) Entry(i int) *Entry {
	if i < 0 || i >= len(t.entries) {
		return nil
	}
	return t.entries[i]
}

// Add appends an entry and scrolls to it only when the view is following the
// tail; a scrolled-up reader keeps their position.
func (t *Transcript) Add(entry *Entry) int {
	t.entries = append(t.entries, entry)
	t.invalidate()
	if t.follow {
		t.anchor = len(t.entries) - 1
	}
	return len(t.entries) - 1
}

// AppendText streams text into the last entry of the given kind, creating it
// when the transcript does not end with one.
func (t *Transcript) AppendText(kind EntryKind, text string) {
	if text == "" {
		return
	}
	if last := t.last(); last != nil && last.Kind == kind && kind != EntryTool {
		last.Text += text
		last.cacheKey = ""
		t.invalidate()
		return
	}
	t.Add(&Entry{Kind: kind, Text: text})
}

func (t *Transcript) last() *Entry {
	if len(t.entries) == 0 {
		return nil
	}
	return t.entries[len(t.entries)-1]
}

// UpdateTool replaces the data of the tool entry at index.
func (t *Transcript) UpdateTool(index int, call render.ToolCall) {
	if index < 0 || index >= len(t.entries) || t.entries[index].Kind != EntryTool {
		return
	}
	t.entries[index].Tool = call
	t.entries[index].cacheKey = ""
	t.invalidate()
}

// AppendToolOutput appends a streaming preview delta to the tool entry at
// index. The preview keeps only its tail (limit bytes, cut on a rune boundary)
// because it is a display extra: the authoritative result arrives with
// EventToolEnd and replaces it (Standards.md §6 "流式").
func (t *Transcript) AppendToolOutput(index int, delta string, limit int) {
	if delta == "" || index < 0 || index >= len(t.entries) {
		return
	}
	entry := t.entries[index]
	if entry.Kind != EntryTool {
		return
	}
	output := entry.Tool.Output + delta
	if limit > 0 && len(output) > limit {
		cut := len(output) - limit
		for cut < len(output) && !utf8.RuneStart(output[cut]) {
			cut++
		}
		output = output[cut:]
	}
	entry.Tool.Output = output
	entry.cacheKey = ""
	t.invalidate()
}

// ToggleAll flips the global fold state and drops per-entry overrides, the way
// ctrl+o expands or collapses everything.
func (t *Transcript) ToggleAll() {
	t.globalExpanded = !t.globalExpanded
	for _, entry := range t.entries {
		entry.expanded = nil
	}
	t.invalidate()
}

// ToggleEntry flips one entry's fold state.
func (t *Transcript) ToggleEntry(index int) {
	entry := t.Entry(index)
	if entry == nil {
		return
	}
	value := !t.Expanded(index)
	entry.expanded = &value
	t.invalidate()
}

// AllExpanded reports the global fold state.
func (t *Transcript) AllExpanded() bool { return t.globalExpanded }

// ToggleKind flips the fold state of every entry of one kind (ctrl+t for
// thinking blocks).
func (t *Transcript) ToggleKind(kind EntryKind) {
	if t.kindFold == nil {
		t.kindFold = map[EntryKind]bool{}
	}
	current := t.globalExpanded
	if value, ok := t.kindFold[kind]; ok {
		current = value
	}
	t.kindFold[kind] = !current
	for _, entry := range t.entries {
		if entry.Kind == kind {
			entry.expanded = nil
		}
	}
	t.invalidate()
}

// Expanded reports whether an entry is currently expanded. Failed tool calls
// auto-expand; an explicit per-entry toggle wins over the global state.
func (t *Transcript) Expanded(index int) bool {
	entry := t.Entry(index)
	if entry == nil {
		return false
	}
	if entry.expanded != nil {
		return *entry.expanded
	}
	if value, ok := t.kindFold[entry.Kind]; ok {
		return value
	}
	if t.globalExpanded {
		return true
	}
	return entry.Kind == EntryTool && entry.Tool.IsError
}

// Follow reports whether the view is pinned to the tail.
func (t *Transcript) Follow() bool { return t.follow }

// ScrollToBottom pins the view back to the tail.
func (t *Transcript) ScrollToBottom() {
	t.follow = true
	if len(t.entries) > 0 {
		t.anchor = len(t.entries) - 1
		t.anchorLine = 0
	}
}

// ScrollToTop jumps to the first entry and stops following.
func (t *Transcript) ScrollToTop() {
	t.follow = false
	t.anchor = 0
	t.anchorLine = 0
}

// AnchorEntry pins a scrolled-away viewport to a row inside one entry. The row
// is clamped to the block's rendered height, so collapsing the block under the
// cursor cannot leave the anchor past its end.
func (t *Transcript) AnchorEntry(index, row int) {
	t.flatten()
	if index < 0 || index >= len(t.starts) {
		return
	}
	t.follow = false
	t.anchor = index
	t.anchorLine = clamp(row, 0, max(0, t.blockLen(index)-1))
}

// ScrollLines moves the viewport by delta lines (negative scrolls up). Landing
// on the last line re-pins the view to the tail: following is derived from the
// scroll position, the way pi's ScrollView computes it from scrollTop.
func (t *Transcript) ScrollLines(delta int) {
	t.flatten()
	start := t.startLine()
	maxStart := t.maxStart()
	target := clamp(start+delta, 0, maxStart)
	if target >= maxStart {
		t.ScrollToBottom()
		return
	}
	t.setStart(target)
}

// maxStart returns the largest valid first visible line. Callers must flatten
// the transcript first.
func (t *Transcript) maxStart() int {
	return max(0, len(t.lines)-t.height)
}

// ScrollPage moves the viewport by one page (negative scrolls up).
func (t *Transcript) ScrollPage(delta int) {
	t.ScrollLines(delta * t.pageSize())
}

func (t *Transcript) pageSize() int {
	if t.height <= 2 {
		return 1
	}
	return t.height - 1
}

// TotalLines returns the number of rendered lines.
func (t *Transcript) TotalLines() int {
	t.flatten()
	return len(t.lines)
}

// Lines returns every rendered line of the transcript. Callers must not
// mutate the slice or its strings; rendered blocks are cached.
func (t *Transcript) Lines() []string {
	t.flatten()
	return t.lines
}

// EntryAtLine maps an absolute rendered line to the entry that contains it and
// the row inside that entry's block (mouse click-to-toggle folding). It
// reports false for lines outside the transcript; zero-line entries fall
// through to the neighbouring block because starts repeats their position.
func (t *Transcript) EntryAtLine(line int) (index, row int, ok bool) {
	t.flatten()
	if line < 0 || line >= len(t.lines) || len(t.starts) == 0 {
		return 0, 0, false
	}
	index = sort.Search(len(t.starts), func(i int) bool { return t.starts[i] > line }) - 1
	if index < 0 {
		return 0, 0, false
	}
	return index, line - t.starts[index], true
}

// blockLen returns the number of rendered lines of one entry. Callers must
// flatten the transcript first.
func (t *Transcript) blockLen(index int) int {
	if index < 0 || index >= len(t.starts) {
		return 0
	}
	if index+1 < len(t.starts) {
		return t.starts[index+1] - t.starts[index]
	}
	return max(0, len(t.lines)-t.starts[index])
}

// VisibleLines returns the rendered lines currently inside the viewport and
// the absolute line number of the first one, so callers can map a screen row
// to a line (mouse selection).
func (t *Transcript) VisibleLines() ([]string, int) {
	t.flatten()
	if len(t.lines) == 0 {
		return nil, 0
	}
	start := t.startLine()
	end := start + t.height
	if end > len(t.lines) {
		end = len(t.lines)
	}
	return t.lines[start:end], start
}

// View renders the visible slice of the transcript.
func (t *Transcript) View() string {
	lines, _ := t.VisibleLines()
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n")
}

func (t *Transcript) startLine() int {
	if t.follow {
		return t.maxStart()
	}
	start := 0
	if t.anchor < len(t.starts) {
		start = t.starts[t.anchor] + t.anchorLine
	}
	return clamp(start, 0, t.maxStart())
}

// setStart anchors the viewport to an absolute line. Callers only use it while
// the view is scrolled away from the tail; ScrollLines pins to the bottom
// through ScrollToBottom instead of calling this at the end of the transcript.
func (t *Transcript) setStart(target int) {
	t.follow = false
	if len(t.entries) == 0 {
		return
	}
	// Find the entry that contains the target line.
	index := len(t.entries) - 1
	for i := len(t.starts) - 1; i >= 0; i-- {
		if t.starts[i] <= target {
			index = i
			break
		}
	}
	t.anchor = index
	t.anchorLine = target - t.starts[index]
}

func (t *Transcript) invalidate() {
	t.lines = nil
	t.starts = nil
}

// gapMatrix decides where a blank line separates two transcript blocks. Blocks
// of the same kind stream together (assistant deltas, back-to-back commands),
// while a switch of kind gets breathing room — except when prose simply
// continues, so an expanded tool chain does not float away from its answer
// (Standards.md §9.1). Rows are the previous kind, columns the next one.
var gapMatrix = [6][6]bool{
	/* user      */ {true, true, true, true, true, false},
	/* assistant */ {false, false, true, true, true, false},
	/* thinking  */ {false, false, false, true, true, false},
	/* tool      */ {true, true, true, false, true, false},
	/* note      */ {true, true, true, true, false, false},
	/* header    */ {true, false, false, false, false, false},
}

// needsGap reports whether a blank line belongs between two block kinds.
func needsGap(prev, next EntryKind) bool {
	if prev < 0 || prev >= EntryKind(len(gapMatrix)) || next < 0 || next >= EntryKind(len(gapMatrix)) {
		return false
	}
	return gapMatrix[prev][next]
}

// flatten renders every entry into lines, reusing cached blocks. Blocks are
// joined with the gaps from gapMatrix; a trailing blank line is dropped so an
// empty tail cannot eat a viewport row (Standards.md §9.2).
func (t *Transcript) flatten() {
	if t.lines != nil {
		return
	}
	t.lines = make([]string, 0, 64)
	t.starts = make([]int, 0, len(t.entries))
	lastKind := EntryHeader
	hasBlock := false
	for i, entry := range t.entries {
		t.starts = append(t.starts, len(t.lines))
		block := t.renderEntry(i, entry)
		if len(block) > 0 {
			last := ""
			if len(t.lines) > 0 {
				last = t.lines[len(t.lines)-1]
			}
			if hasBlock && needsGap(lastKind, entry.Kind) && last != "" {
				t.lines = append(t.lines, "")
			}
			lastKind = entry.Kind
			hasBlock = true
		}
		for _, line := range block {
			t.lines = append(t.lines, line)
		}
	}
	if len(t.entries) == 0 {
		t.starts = nil
	}
	for len(t.lines) > 0 && t.lines[len(t.lines)-1] == "" {
		t.lines = t.lines[:len(t.lines)-1]
	}
}

func (t *Transcript) renderEntry(index int, entry *Entry) []string {
	key := fmt.Sprintf("%d|%d|%v", t.themeVersion, t.width, t.Expanded(index))
	if entry.cacheKey == key && entry.cache != nil {
		return entry.cache
	}
	width := t.width
	expanded := t.Expanded(index)
	var text string
	switch entry.Kind {
	case EntryUser:
		text = render.UserMessage(t.theme, entry.Text, width)
	case EntryAssistant:
		text = render.AssistantMessage(t.theme, entry.Text, width)
	case EntryThinking:
		text = render.Thinking(t.theme, entry.Text, width, expanded, t.hideThinking, t.keyExpand)
	case EntryTool:
		text = render.Tool(t.theme, entry.Tool, width, expanded, t.keyExpand)
	case EntryNote:
		text = render.Note(t.theme, entry.Text, width)
	case EntryHeader:
		text = entry.Text
	}
	var lines []string
	if entry.Kind == EntryHeader {
		lines = wrapHeader(text, width)
	} else {
		lines = wrapLines(text, width)
	}
	entry.cacheKey = key
	entry.cache = lines
	return lines
}

// wrapHeader wraps startup header lines while keeping their leading
// indentation on continuation lines, so a joined resource list stays aligned
// under its [Section] label.
func wrapHeader(s string, width int) []string {
	s = strings.TrimRight(s, "\n")
	if s == "" {
		return nil
	}
	lines := strings.Split(s, "\n")
	if width <= 0 {
		return lines
	}
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		line = text.SanitizeLine(line)
		if text.Width(line) <= width {
			out = append(out, line)
			continue
		}
		indent := line[:len(line)-len(strings.TrimLeft(line, " "))]
		if text.Width(indent) >= width {
			indent = ""
		}
		out = append(out, wrapWords(strings.TrimSpace(line), width-text.Width(indent), indent)...)
	}
	return out
}

// wrapWords greedily wraps text to width, prefixing every line with indent and
// hard-breaking words that are wider than the available space.
func wrapWords(s string, width int, indent string) []string {
	if width < 1 {
		width = 1
	}
	var (
		out       []string
		line      strings.Builder
		lineWidth int
	)
	flush := func() {
		if line.Len() > 0 {
			out = append(out, indent+line.String())
			line.Reset()
			lineWidth = 0
		}
	}
	for _, word := range strings.Fields(s) {
		wordWidth := text.Width(word)
		if wordWidth > width {
			for _, r := range word {
				rw := text.RuneWidth(r)
				if lineWidth > 0 && lineWidth+rw > width {
					flush()
				}
				line.WriteRune(r)
				lineWidth += rw
			}
			continue
		}
		if lineWidth > 0 && lineWidth+1+wordWidth > width {
			flush()
		}
		if lineWidth > 0 {
			line.WriteByte(' ')
			lineWidth++
		}
		line.WriteString(word)
		lineWidth += wordWidth
	}
	flush()
	return out
}

func wrapLines(s string, width int) []string {
	s = strings.TrimRight(s, "\n")
	if s == "" {
		return nil
	}
	return text.Wrap(s, width)
}

func clamp(value, low, high int) int {
	if value < low {
		return low
	}
	if value > high {
		return high
	}
	return value
}
