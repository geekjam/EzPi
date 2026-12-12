package picker

import (
	"fmt"
	"strings"
)

// SettingsItem is one row in /settings.
type SettingsItem struct {
	Key    string
	Label  string
	Values []string
	Value  string
}

// Settings is the /settings menu: theme, thinking, compaction, status line,
// meter, and the extension host switch (README.md §5.3).
type Settings struct {
	list  *List
	items []*SettingsItem
}

// NewSettings builds the settings menu from current values.
func NewSettings(themes, thinking []string, theme, thinkingLevel string, compaction, statusLine, meter, extensions bool) *Settings {
	items := []*SettingsItem{
		{Key: "theme", Label: "Theme", Values: themes, Value: theme},
		{Key: "thinking", Label: "Thinking", Values: thinking, Value: thinkingLevel},
		{Key: "compaction", Label: "Auto compaction", Values: []string{"off", "on"}, Value: onOff(compaction)},
		{Key: "statusLine", Label: "Status line", Values: []string{"on", "off"}, Value: onOff(statusLine)},
		{Key: "meter", Label: "Meter", Values: []string{"on", "off"}, Value: onOff(meter)},
		{Key: "extensions", Label: "Extensions", Values: []string{"off", "on"}, Value: onOff(extensions)},
	}
	s := &Settings{list: NewList("Settings"), items: items}
	s.refresh()
	return s
}

func onOff(value bool) string {
	if value {
		return "on"
	}
	return "off"
}

func (s *Settings) refresh() {
	items := make([]Item, len(s.items))
	for i, item := range s.items {
		items[i] = Item{ID: item.Key, Label: item.Label, Badge: item.Value}
	}
	s.list.SetItems(items)
}

// SetSize updates the modal size.
func (s *Settings) SetSize(width, height int) { s.list.Width = width; s.list.Height = height }

// Move changes the selection.
func (s *Settings) Move(delta int) { s.list.Move(delta) }

// Cycle changes the selected value by delta. It returns the setting key and
// its new value.
func (s *Settings) Cycle(delta int) (string, string) {
	index := s.list.Index()
	if index < 0 || index >= len(s.items) {
		return "", ""
	}
	item := s.items[index]
	if len(item.Values) == 0 {
		return item.Key, item.Value
	}
	current := indexOf(item.Values, item.Value)
	next := (current + delta + len(item.Values)) % len(item.Values)
	item.Value = item.Values[next]
	s.refresh()
	s.list.index = index
	return item.Key, item.Value
}

// Value returns one setting's current value.
func (s *Settings) Value(key string) string {
	for _, item := range s.items {
		if item.Key == key {
			return item.Value
		}
	}
	return ""
}

// View renders the modal.
func (s *Settings) View(theme Colors) string {
	return s.list.View(theme) + "\n" + fg(theme, "dim", "←/→ change · esc close")
}

// Summary renders one-line settings values for tests and diagnostics.
func (s *Settings) Summary() string {
	parts := make([]string, 0, len(s.items))
	for _, item := range s.items {
		parts = append(parts, fmt.Sprintf("%s=%s", item.Key, item.Value))
	}
	return strings.Join(parts, " ")
}
