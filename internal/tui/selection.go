package tui

import (
	"strings"
	"time"
	"unicode"

	"github.com/charmbracelet/x/ansi"

	"github.com/geekjam/ezpi/internal/text"
)

// Selection highlight markers. Reverse video works with every theme and keeps
// the colors underneath, the way pi highlights a fullscreen selection.
const (
	selectionReverseOn  = "\x1b[7m"
	selectionReverseOff = "\x1b[27m"
)

// selPoint is one endpoint of a text selection: the grapheme under the
// pointer. start and end are half-open display-cell bounds so double-width
// characters and emoji graphemes are never split.
type selPoint struct {
	line  int
	start int
	end   int
}

// before reports whether p starts earlier than q.
func (p selPoint) before(q selPoint) bool {
	return p.line < q.line || (p.line == q.line && p.start < q.start)
}

// selection tracks a mouse selection over the flattened transcript. The
// covered range is [start, end): the ordered() endpoints, where the first
// endpoint contributes start and the second contributes end.
type selection struct {
	anchor selPoint
	focus  selPoint

	press        bool
	dragged      bool
	clickCount   int
	lastClickAt  time.Time
	lastClick    selPoint
	lastWordFrom int
	lastWordTo   int
	autoScroll   int
}

// clear drops the covered range and drag state but keeps the multi-click
// history, so a second click after a plain click can still select a word.
func (s *selection) clear() {
	history := selection{
		clickCount:   s.clickCount,
		lastClickAt:  s.lastClickAt,
		lastClick:    s.lastClick,
		lastWordFrom: s.lastWordFrom,
		lastWordTo:   s.lastWordTo,
	}
	*s = history
}

// active reports whether the selection is being dragged or covers text.
func (s *selection) active() bool {
	return s.press || s.anchor != s.focus
}

// ordered returns the selection endpoints in document order. It reports false
// when both endpoints cover the same cell.
func (s *selection) ordered() (start, end selPoint, ok bool) {
	a, b := s.anchor, s.focus
	if a.line == b.line && a.start == b.start {
		return selPoint{}, selPoint{}, false
	}
	if b.before(a) {
		a, b = b, a
	}
	return a, b, true
}

// text extracts the selected text from rendered lines: styles are stripped,
// trailing padding is trimmed (user message bars are full width), and lines
// are joined with a newline. A selection covering only whitespace returns "".
func (s *selection) text(lines []string) string {
	start, end, ok := s.ordered()
	if !ok || len(lines) == 0 {
		return ""
	}
	start.line = clamp(start.line, 0, len(lines)-1)
	end.line = clamp(end.line, 0, len(lines)-1)
	parts := make([]string, 0, end.line-start.line+1)
	for line := start.line; line <= end.line; line++ {
		width := text.Width(lines[line])
		from := 0
		if line == start.line {
			from = clamp(start.start, 0, width)
		}
		to := width
		if line == end.line {
			to = clamp(end.end, 0, width)
		}
		if to <= from {
			parts = append(parts, "")
			continue
		}
		content := strings.TrimRight(ansi.Strip(text.Cut(lines[line], from, to)), " \t")
		if from == 0 {
			// A selection that starts at the line start drops the block chrome,
			// so pasted text holds the content and not the rail (Standards.md §9.1).
			content = stripBlockChrome(content)
		}
		parts = append(parts, content)
	}
	text := strings.Join(parts, "\n")
	if strings.TrimSpace(text) == "" {
		return ""
	}
	return text
}

// blockChrome lists the decorations render.go puts in front of a transcript
// block: the tool rail, the closed rail, the note bullet, and the thinking
// glyph. They are drawn for the eye, not for the clipboard.
var blockChrome = []string{"│ ", "└ ", "· ", "◇ "}

// stripBlockChrome removes one leading block decoration. Tool output carries a
// second indent under its rail, which goes too.
func stripBlockChrome(text string) string {
	for _, prefix := range blockChrome {
		if !strings.HasPrefix(text, prefix) {
			continue
		}
		text = strings.TrimPrefix(text, prefix)
		if prefix == "│ " {
			text = strings.TrimPrefix(text, "  ")
		}
		return text
	}
	return text
}

// cellRange returns the half-open display-cell span of the grapheme at col.
// Columns past the end of the line collapse to the line width.
func cellRange(line string, col int) (int, int) {
	plain := ansi.Strip(line)
	width := text.Width(plain)
	if col < 0 {
		col = 0
	}
	if col >= width {
		return width, width
	}
	pos := 0
	for i := 0; i < len(plain); {
		cluster, w := ansi.FirstGraphemeCluster(plain[i:], ansi.WcWidth)
		if cluster == "" {
			break
		}
		i += len(cluster)
		if col < pos+w {
			return pos, pos + w
		}
		pos += w
	}
	return width, width
}

// wordSelectionJoiners are the path-like characters pi keeps inside a
// double-click selection when a word sits next to them.
var wordSelectionJoiners = map[rune]bool{
	'/': true, '-': true, '+': true, '\\': true, '~': true, '_': true, '.': true,
}

// cellSegment is one grapheme of a line and whether it participates in word
// selection.
type cellSegment struct {
	start  int
	end    int
	word   bool
	joiner bool
}

func (s cellSegment) selectable() bool { return s.word || s.joiner }

// lineSegments splits a rendered line into word and symbol segments measured
// in display cells. Consecutive word characters form one segment, the way
// pi's Intl.Segmenter groups them; joiners stay separate so they can bridge
// words (path/to/file.go).
func lineSegments(line string) []cellSegment {
	plain := ansi.Strip(line)
	segments := make([]cellSegment, 0, len(plain))
	pos := 0
	wordOpen := false
	for i := 0; i < len(plain); {
		cluster, w := ansi.FirstGraphemeCluster(plain[i:], ansi.WcWidth)
		if cluster == "" {
			break
		}
		i += len(cluster)
		word := isWordCluster(cluster)
		if word && wordOpen && len(segments) > 0 {
			segments[len(segments)-1].end = pos + w
			pos += w
			continue
		}
		seg := cellSegment{start: pos, end: pos + w, word: word}
		if !word {
			runes := []rune(cluster)
			if len(runes) == 1 {
				seg.joiner = wordSelectionJoiners[runes[0]]
			}
		}
		segments = append(segments, seg)
		wordOpen = word
		pos += w
	}
	return segments
}

// isWordCluster reports whether a grapheme belongs to a word.
func isWordCluster(cluster string) bool {
	return strings.ContainsFunc(cluster, func(r rune) bool {
		return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
	})
}

// joinable reports whether two segments belong to the same double-click
// selection: both must be selectable and at least one must be a joiner.
func joinable(left, right cellSegment) bool {
	return left.selectable() && right.selectable() && (left.joiner || right.joiner)
}

// wordRange expands a click at col to the surrounding word, keeping the
// path-like joiners pi allows. Clicking punctuation selects that grapheme.
func wordRange(line string, col int) (int, int, bool) {
	segments := lineSegments(line)
	clicked := -1
	for i, seg := range segments {
		if col >= seg.start && col < seg.end {
			clicked = i
			break
		}
	}
	if clicked < 0 {
		return 0, 0, false
	}
	from, to := segments[clicked].start, segments[clicked].end
	for i := clicked; i > 0 && joinable(segments[i-1], segments[i]); i-- {
		from = segments[i-1].start
	}
	for i := clicked; i < len(segments)-1 && joinable(segments[i], segments[i+1]); i++ {
		to = segments[i+1].end
	}
	return from, to, true
}

// highlightSelection wraps [from,to) of a rendered line in reverse video
// without disturbing the surrounding styles. SGR sequences inside the range
// re-apply the reverse so nested resets cannot cancel the highlight.
func highlightSelection(line string, from, to int) string {
	if from < 0 {
		from = 0
	}
	if to <= from {
		return line
	}
	var b strings.Builder
	var state byte
	pos := 0
	active := false
	for i := 0; i < len(line); {
		seq, width, n, newState := ansi.DecodeSequence(line[i:], state, nil)
		if n <= 0 {
			break
		}
		state = newState
		if width > 0 {
			if !active && pos >= from && pos < to {
				b.WriteString(selectionReverseOn)
				active = true
			}
			if active && pos+width > to {
				b.WriteString(selectionReverseOff)
				active = false
			}
			b.WriteString(seq)
			pos += width
			i += n
			continue
		}
		if active && pos >= to {
			b.WriteString(selectionReverseOff)
			active = false
		}
		b.WriteString(seq)
		if active && isSGR(seq) {
			b.WriteString(selectionReverseOn)
		}
		i += n
	}
	if active {
		b.WriteString(selectionReverseOff)
	}
	return b.String()
}

// isSGR reports whether seq is a CSI Select Graphic Rendition sequence.
func isSGR(seq string) bool {
	return strings.HasPrefix(seq, "\x1b[") && strings.HasSuffix(seq, "m")
}
