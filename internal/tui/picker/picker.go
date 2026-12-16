// Package picker implements the modal list widgets used by the TUI: model,
// settings, session resume, and the slash command menu (FileTree.md §1).
package picker

import (
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/geekjam/ezpi/internal/text"
)

// Colors is the subset of the TUI theme the pickers need.
type Colors interface {
	Color(role string) color.Color
}

func fg(theme Colors, role, text string) string {
	if theme == nil {
		return text
	}
	c := theme.Color(role)
	if c == nil {
		return text
	}
	return lipgloss.NewStyle().Foreground(c).Render(text)
}

// Item is one row in a picker list.
type Item struct {
	ID          string
	Label       string
	Description string
	Badge       string
}

// List is a filtered, scrollable selection list shared by all pickers.
type List struct {
	Title    string
	Items    []Item
	Filter   string
	index    int
	Width    int
	Height   int
	EmptyMsg string
}

// NewList creates an empty list.
func NewList(title string) *List { return &List{Title: title, Width: 60, Height: 12} }

// SetItems replaces the rows and clamps the selection.
func (l *List) SetItems(items []Item) {
	l.Items = items
	if l.index >= len(l.items()) {
		l.index = max(0, len(l.items())-1)
	}
}

// SetFilter sets the fuzzy filter text.
func (l *List) SetFilter(filter string) {
	l.Filter = filter
	l.index = 0
}

// Index returns the selected index.
func (l *List) Index() int { return l.index }

// Move changes the selection by delta, wrapping around.
func (l *List) Move(delta int) {
	items := l.items()
	if len(items) == 0 {
		return
	}
	l.index = (l.index + delta + len(items)) % len(items)
}

// Selected returns the selected item.
func (l *List) Selected() (Item, bool) {
	items := l.items()
	if len(items) == 0 {
		return Item{}, false
	}
	if l.index >= len(items) {
		l.index = len(items) - 1
	}
	return items[l.index], true
}

func (l *List) items() []Item {
	if l.Filter == "" {
		return l.Items
	}
	needle := strings.ToLower(l.Filter)
	filtered := make([]Item, 0, len(l.Items))
	for _, item := range l.Items {
		haystack := strings.ToLower(item.Label + " " + item.Description + " " + item.ID)
		if strings.Contains(haystack, needle) || fuzzy(haystack, needle) {
			filtered = append(filtered, item)
		}
	}
	return filtered
}

func fuzzy(haystack, needle string) bool {
	index := 0
	for _, r := range haystack {
		if index < len(needle) && byte(r) == needle[index] {
			index++
		}
	}
	return index == len(needle)
}

// View renders the list as a bordered panel.
func (l *List) View(theme Colors) string {
	width := l.Width
	if width < 30 {
		width = 30
	}
	items := l.items()
	height := l.Height
	if height < 3 {
		height = 3
	}
	// Keep the selection visible.
	start := 0
	if l.index >= height {
		start = l.index - height + 1
	}
	end := start + height
	if end > len(items) {
		end = len(items)
	}
	var rows []string
	for i := start; i < end; i++ {
		item := items[i]
		label := item.Label
		if item.Badge != "" {
			label += "  " + item.Badge
		}
		line := "  " + text.SanitizeLine(label)
		if item.Description != "" {
			line += "  " + fg(theme, "dim", text.SanitizeLine(item.Description))
		}
		if i == l.index {
			// The selected row is padded by hand: lipgloss pads by grapheme
			// width, which overflows the row on a ZWJ emoji (Standards.md §9.2).
			line = fg(theme, "accent", "❯ "+text.SanitizeLine(label))
			if item.Description != "" {
				line += "  " + fg(theme, "dim", text.SanitizeLine(item.Description))
			}
			if c := colorOf(theme, "selectedBg"); c != nil {
				line = lipgloss.NewStyle().Background(c).Render(text.PadRight(line, width-2))
			}
		} else {
			line = "  " + line[2:]
		}
		rows = append(rows, line)
	}
	if len(items) == 0 {
		rows = append(rows, "  "+fg(theme, "dim", l.EmptyMsg))
	}
	body := strings.Join(rows, "\n")
	title := l.Title
	if l.Filter != "" {
		title += " · " + l.Filter
	}
	box := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(colorOf(theme, "border")).
		Width(width).
		Padding(0, 1)
	return fg(theme, "borderAccent", title) + "\n" + box.Render(body)
}

func colorOf(theme Colors, role string) color.Color {
	if theme == nil {
		return nil
	}
	return theme.Color(role)
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
