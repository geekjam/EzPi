package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
)

// LoadModelsForWrite reads models.json for editing. A missing file yields an
// empty provider set that Save writes back as a fresh file; any other problem
// (unreadable, invalid JSONC) is an error. Unlike LoadModels it does not reject
// configuration issues, so a user can fix them with the next write.
func LoadModelsForWrite(path string) (*Models, error) {
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return &Models{path: path, raw: map[string]any{}, Providers: map[string]*Provider{}}, nil
		}
		return nil, err
	}
	models, _, err := LoadModelsLenient(path)
	if err != nil {
		return nil, err
	}
	return models, nil
}

// visionInput is the "input" array written for a vision-capable model entry.
func visionInput() []any {
	return []any{"text", "image"}
}

// Save backs up and atomically writes models.json with the same rules as the
// other write-back files (Standards.md §3.3): unknown keys and other providers
// stay untouched, output is two-space indented JSON with a trailing newline,
// and comments are lost. Only the explicit configuration commands call it.
func (m *Models) Save() error {
	if m.path == "" {
		return errors.New("models.json: no path")
	}
	if _, err := backupFile(m.path, 0o644); err != nil {
		return err
	}
	data, err := marshalIndent(m.raw)
	if err != nil {
		return fmt.Errorf("models.json: %w", err)
	}
	if err := writeFileAtomic(m.path, data, 0o644); err != nil {
		return fmt.Errorf("models.json: %w", err)
	}
	return nil
}

// UpsertProvider adds or updates one provider entry. Unknown keys on an
// existing provider are preserved; api and baseUrl are only changed when
// non-empty. With replace the models array becomes the given IDs, otherwise
// new IDs are appended and existing entries (with their full settings) kept.
// New model entries get "reasoning": true when reasoning is set, so models
// configured through ezpi setup / ezpi models add think by default
// (README.md §4.2). An existing requested entry that simply has no "reasoning"
// key gains it too (its other settings are kept and an explicit false is
// never overridden); the returned notes describe those edits.
//
// contextWindow and maxTokens follow the same rule for the context window and
// the output budget: a positive value is written to new entries and added to
// requested entries that have no such key (an existing value is never
// overwritten); zero leaves every entry untouched and falls back to the
// built-in default at read time (README.md §4.2). The typed view is rebuilt
// from the written value so follow-up code sees the same data a reload would.
//
// vision writes the model's input modalities (task 041): with vision true new
// entries get "input": ["text","image"] and requested entries without an
// "input" key gain it; an existing "input" (including an explicit
// ["text"]) is never overwritten. With vision false the key is left out and
// models.json reads the entry as text-only.
func (m *Models) UpsertProvider(id, api, baseURL string, modelIDs []string, replace bool, reasoning bool, vision bool, contextWindow int, maxTokens int) ([]string, error) {
	if id == "" {
		return nil, errors.New("models.json: provider id must not be empty")
	}
	if m.raw == nil {
		m.raw = map[string]any{}
	}
	providers, _ := m.raw["providers"].(map[string]any)
	if providers == nil {
		providers = map[string]any{}
		m.raw["providers"] = providers
	}
	providerRaw, _ := providers[id].(map[string]any)
	if providerRaw == nil {
		providerRaw = map[string]any{}
	}
	if api != "" {
		providerRaw["api"] = api
	}
	if baseURL != "" {
		providerRaw["baseUrl"] = baseURL
	}

	existing, _ := providerRaw["models"].([]any)
	if replace {
		existing = nil
	}
	requested := map[string]bool{}
	for _, modelID := range modelIDs {
		if modelID != "" {
			requested[modelID] = true
		}
	}
	var notes []string
	seen := map[string]bool{}
	for _, item := range existing {
		raw := asMap(item)
		if raw == nil {
			continue
		}
		existingID := asString(raw["id"])
		if existingID == "" {
			continue
		}
		seen[existingID] = true
		if requested[existingID] {
			if _, ok := raw["reasoning"]; !ok && reasoning {
				// The entry predates the reasoning default (or was hand-written
				// without the key): add it instead of leaving thinking silently off.
				raw["reasoning"] = true
				notes = append(notes, fmt.Sprintf("model %q: added %s: true (the entry had no reasoning setting)", existingID, "\"reasoning\""))
			}
			if _, ok := raw["input"]; !ok && vision {
				// Same for the input modalities: the entry predates the vision
				// default (or was hand-written without the key), so add it
				// instead of leaving the model text-only.
				raw["input"] = visionInput()
				notes = append(notes, fmt.Sprintf("model %q: added %s: [\"text\",\"image\"] (the entry had no input setting)", existingID, "\"input\""))
			}
			if _, ok := raw["contextWindow"]; !ok && contextWindow > 0 {
				// Same for the window: fill in the chosen value without
				// overwriting an explicit setting.
				raw["contextWindow"] = contextWindow
				notes = append(notes, fmt.Sprintf("model %q: added %s: %d (the entry had no context window)", existingID, "\"contextWindow\"", contextWindow))
			}
			if _, ok := raw["maxTokens"]; !ok && maxTokens > 0 {
				// And for the output budget that belongs with the window.
				raw["maxTokens"] = maxTokens
				notes = append(notes, fmt.Sprintf("model %q: added %s: %d (the entry had no maxTokens)", existingID, "\"maxTokens\"", maxTokens))
			}
		}
	}
	models := append([]any(nil), existing...)
	for _, modelID := range modelIDs {
		if modelID == "" || seen[modelID] {
			continue
		}
		seen[modelID] = true
		entry := map[string]any{"id": modelID}
		if reasoning {
			entry["reasoning"] = true
		}
		if vision {
			entry["input"] = visionInput()
		}
		if contextWindow > 0 {
			entry["contextWindow"] = contextWindow
		}
		if maxTokens > 0 {
			entry["maxTokens"] = maxTokens
		}
		models = append(models, entry)
	}
	if len(models) > 0 {
		providerRaw["models"] = models
	}
	providers[id] = providerRaw

	provider, issues := parseProvider(id, providerRaw)
	m.issues = append(m.issues, issues...)
	if m.Providers == nil {
		m.Providers = map[string]*Provider{}
	}
	if provider != nil {
		m.Providers[id] = provider
	} else {
		delete(m.Providers, id)
	}
	return notes, nil
}
