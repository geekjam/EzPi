package picker

import (
	"strings"
)

// ModelEntry is one selectable model.
type ModelEntry struct {
	Provider string
	Model    string
	Name     string
	Thinking []string // supported thinking levels, low to high
}

// ModelPicker selects a model and, with left/right, its thinking level.
type ModelPicker struct {
	list     *List
	entries  []ModelEntry
	thinking int
	levels   []string
}

// NewModelPicker builds the selector around the current model.
func NewModelPicker(entries []ModelEntry, provider, model, thinking string, levels []string) *ModelPicker {
	p := &ModelPicker{list: NewList("Select model"), entries: entries, levels: levels}
	p.thinking = indexOf(levels, thinking)
	items := make([]Item, 0, len(entries))
	selected := 0
	for i, entry := range entries {
		label := entry.Name
		if label == "" {
			label = entry.Model
		}
		description := entry.Provider
		if entry.Model != "" && entry.Model != label {
			description += "/" + entry.Model
		}
		items = append(items, Item{ID: entry.Provider + "/" + entry.Model, Label: label, Description: description})
		if entry.Provider == provider && entry.Model == model {
			selected = i
		}
	}
	p.list.SetItems(items)
	p.list.index = selected
	return p
}

// SetSize updates the modal size.
func (p *ModelPicker) SetSize(width, height int) {
	p.list.Width = width
	p.list.Height = height
}

// Move changes the model selection.
func (p *ModelPicker) Move(delta int) { p.list.Move(delta) }

// CycleThinking changes the thinking level of the selected model.
func (p *ModelPicker) CycleThinking(delta int) {
	if len(p.levels) == 0 {
		return
	}
	p.thinking = (p.thinking + delta + len(p.levels)) % len(p.levels)
}

// Thinking returns the currently highlighted thinking level.
func (p *ModelPicker) Thinking() string {
	if p.thinking < 0 || p.thinking >= len(p.levels) {
		return ""
	}
	return p.levels[p.thinking]
}

// Selected returns the highlighted model entry.
func (p *ModelPicker) Selected() (ModelEntry, bool) {
	item, ok := p.list.Selected()
	if !ok {
		return ModelEntry{}, false
	}
	for _, entry := range p.entries {
		if entry.Provider+"/"+entry.Model == item.ID {
			return entry, true
		}
	}
	return ModelEntry{}, false
}

// View renders the modal.
func (p *ModelPicker) View(theme Colors) string {
	view := p.list.View(theme)
	thinking := p.Thinking()
	if thinking != "" {
		view += "\n" + fg(theme, "dim", "thinking: "+thinking+"  (←/→ to change, enter to select)")
	}
	return view
}

func indexOf(values []string, value string) int {
	for i, candidate := range values {
		if strings.EqualFold(candidate, value) {
			return i
		}
	}
	return 0
}
