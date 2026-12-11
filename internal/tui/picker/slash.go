package picker

import "strings"

// SlashItem is one slash command row.
type SlashItem struct {
	Command     string // without the slash
	Args        string
	Description string
}

// SlashMenu is the "/" command menu with argument hints.
type SlashMenu struct {
	list *List
}

// NewSlashMenu builds the menu from command metadata.
func NewSlashMenu(items []SlashItem) *SlashMenu {
	rows := make([]Item, 0, len(items))
	for _, item := range items {
		label := "/" + item.Command
		if item.Args != "" {
			label += " " + item.Args
		}
		rows = append(rows, Item{ID: item.Command, Label: label, Description: item.Description})
	}
	menu := &SlashMenu{list: NewList("Commands")}
	menu.list.SetItems(rows)
	return menu
}

// SetSize updates the modal size.
func (m *SlashMenu) SetSize(width, height int) { m.list.Width = width; m.list.Height = height }

// SetFilter narrows the menu to commands matching the typed prefix.
func (m *SlashMenu) SetFilter(filter string) { m.list.SetFilter(strings.TrimPrefix(filter, "/")) }

// Move changes the selection.
func (m *SlashMenu) Move(delta int) { m.list.Move(delta) }

// Selected returns the highlighted command name.
func (m *SlashMenu) Selected() (string, bool) {
	item, ok := m.list.Selected()
	if !ok {
		return "", false
	}
	return item.ID, true
}

// Visible reports whether any row matches.
func (m *SlashMenu) Visible() bool {
	_, ok := m.list.Selected()
	return ok
}

// View renders the menu.
func (m *SlashMenu) View(theme Colors) string {
	return m.list.View(theme) + "\n" + fg(theme, "dim", "enter run · tab complete · esc close")
}
