package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
)

// Keybindings is the parsed keybindings.json: an action id to key list map.
// ezpi only implements a subset of pi's actions; unknown ids are kept so that
// later milestones can use them.
type Keybindings struct {
	Bindings map[string][]string
}

// LoadKeybindings reads keybindings.json. A missing file yields an empty map.
func LoadKeybindings(path string) (*Keybindings, error) {
	k := &Keybindings{Bindings: map[string][]string{}}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return k, nil
		}
		return nil, err
	}
	var root map[string]any
	if err := UnmarshalJSONC(data, &root); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	for key, value := range root {
		if strings.HasPrefix(key, "$") {
			continue
		}
		switch v := value.(type) {
		case string:
			k.Bindings[key] = []string{v}
		case []any:
			bindings := make([]string, 0, len(v))
			for _, item := range v {
				if s, ok := item.(string); ok {
					bindings = append(bindings, s)
				}
			}
			k.Bindings[key] = bindings
		}
	}
	return k, nil
}
