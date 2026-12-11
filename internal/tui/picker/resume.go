package picker

import (
	"fmt"
	"strings"
	"time"
)

// SessionItem is one row in the /resume picker.
type SessionItem struct {
	ID       string
	Name     string
	Path     string
	Modified time.Time
	Messages int
}

// Resume lists sessions with rename and delete affordances.
type Resume struct {
	list   *List
	items  []SessionItem
	rename bool
	text   string
}

// NewResume builds the resume picker.
func NewResume(sessions []SessionItem) *Resume {
	r := &Resume{list: NewList("Resume session"), items: sessions}
	items := make([]Item, len(sessions))
	for i, session := range sessions {
		label := session.Name
		if label == "" {
			label = session.ID
			if len(label) > 8 {
				label = label[:8]
			}
		}
		description := session.Modified.Format("2006-01-02 15:04")
		if session.Messages > 0 {
			description += fmt.Sprintf(" · %d msgs", session.Messages)
		}
		items[i] = Item{ID: session.ID, Label: label, Description: description}
	}
	r.list.SetItems(items)
	return r
}

// SetSize updates the modal size.
func (r *Resume) SetSize(width, height int) { r.list.Width = width; r.list.Height = height }

// Move changes the selection.
func (r *Resume) Move(delta int) { r.list.Move(delta) }

// Selected returns the highlighted session.
func (r *Resume) Selected() (SessionItem, bool) {
	item, ok := r.list.Selected()
	if !ok {
		return SessionItem{}, false
	}
	for _, session := range r.items {
		if session.ID == item.ID {
			return session, true
		}
	}
	return SessionItem{}, false
}

// BeginRename starts editing the selected session's name.
func (r *Resume) BeginRename() {
	session, ok := r.Selected()
	if !ok {
		return
	}
	r.rename = true
	r.text = session.Name
}

// Renaming reports whether the name editor is open.
func (r *Resume) Renaming() bool { return r.rename }

// RenameText returns the in-progress name.
func (r *Resume) RenameText() string { return r.text }

// SetRenameText updates the in-progress name.
func (r *Resume) SetRenameText(text string) { r.text = text }

// CancelRename closes the name editor without changing anything.
func (r *Resume) CancelRename() {
	r.rename = false
	r.text = ""
}

// CommitRename applies the typed name to the selected session.
func (r *Resume) CommitRename() (string, string) {
	if !r.rename {
		return "", ""
	}
	session, ok := r.Selected()
	r.rename = false
	if !ok {
		return "", ""
	}
	name := strings.TrimSpace(r.text)
	for i := range r.items {
		if r.items[i].ID == session.ID {
			r.items[i].Name = name
		}
	}
	r.refresh()
	return session.ID, name
}

// DeleteSelected removes the highlighted session from the list and returns
// its id so the host can move the file to the trash directory.
func (r *Resume) DeleteSelected() (string, bool) {
	session, ok := r.Selected()
	if !ok {
		return "", false
	}
	filtered := r.items[:0]
	for _, item := range r.items {
		if item.ID != session.ID {
			filtered = append(filtered, item)
		}
	}
	r.items = filtered
	r.refresh()
	return session.ID, true
}

func (r *Resume) refresh() {
	current := r.list.Items
	if len(current) == 0 {
		return
	}
	items := make([]Item, len(r.items))
	for i, session := range r.items {
		label := session.Name
		if label == "" {
			label = session.ID
			if len(label) > 8 {
				label = label[:8]
			}
		}
		description := session.Modified.Format("2006-01-02 15:04")
		if session.Messages > 0 {
			description += fmt.Sprintf(" · %d msgs", session.Messages)
		}
		items[i] = Item{ID: session.ID, Label: label, Description: description}
	}
	r.list.SetItems(items)
}

// View renders the modal.
func (r *Resume) View(theme Colors) string {
	view := r.list.View(theme)
	if r.rename {
		view += "\n" + fg(theme, "accent", "name: "+r.text+"█")
	}
	view += "\n" + fg(theme, "dim", "ctrl+r rename · ctrl+d delete · enter resume · esc close")
	return view
}
