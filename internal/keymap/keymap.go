package keymap

import (
	"fmt"
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/geekjam/ezpi/internal/config"
)

// implemented reports whether ezpi has code for an action id. Overrides for
// the rest of pi's actions are ignored instead of creating dead bindings.
func implemented(action Action) bool {
	_, ok := knownActions[action]
	return ok
}

// Map resolves keystrokes to the actions bound in keybindings.json.
type Map struct {
	bindings map[Action][]string
	lookup   map[string][]Action
	warnings []string
}

// New builds a Map from the platform defaults and keybindings.json overrides.
// A configured value replaces the default for that action; an empty list
// disables the action. Unknown action ids are ignored with a warning.
func New(base []Binding, overrides map[string][]string) *Map {
	m := &Map{
		bindings: map[Action][]string{},
		lookup:   map[string][]Action{},
	}
	for _, binding := range base {
		keys := normalizeAll(m, binding.Keys)
		m.bindings[binding.Action] = keys
	}
	actions := make([]string, 0, len(overrides))
	for action := range overrides {
		actions = append(actions, action)
	}
	sort.Strings(actions)
	for _, action := range actions {
		if strings.HasPrefix(action, "$") {
			continue
		}
		if !implemented(Action(action)) {
			m.warnf("keybindings: ignoring action %q (not implemented)", action)
			continue
		}
		keys := overrides[action]
		if len(keys) == 0 {
			m.bindings[Action(action)] = nil
			continue
		}
		m.bindings[Action(action)] = normalizeAll(m, keys)
	}
	m.buildLookup()
	return m
}

func normalizeAll(m *Map, keys []string) []string {
	out := make([]string, 0, len(keys))
	for _, key := range keys {
		canonical, ok := Normalize(key)
		if !ok {
			m.warnf("keybindings: ignoring invalid key %q", key)
			continue
		}
		out = append(out, canonical)
	}
	return out
}

func (m *Map) buildLookup() {
	type claim struct {
		action   Action
		priority int
	}
	claims := map[string][]claim{}
	for action, keys := range m.bindings {
		for _, key := range keys {
			claims[key] = append(claims[key], claim{action: action, priority: action.Priority()})
		}
	}
	keys := make([]string, 0, len(claims))
	for key := range claims {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		list := claims[key]
		sort.SliceStable(list, func(i, j int) bool {
			if list[i].priority != list[j].priority {
				return list[i].priority < list[j].priority
			}
			return list[i].action < list[j].action
		})
		actions := make([]Action, 0, len(list))
		for _, item := range list {
			actions = append(actions, item.action)
		}
		m.lookup[key] = actions
		// Overlaps across groups are intentional (pick an overlay and the
		// editor both use enter). Only same-level collisions are ambiguous.
		if len(list) > 1 && list[0].priority == list[1].priority {
			names := make([]string, len(list))
			for i, item := range list {
				names[i] = string(item.action)
			}
			m.warnf("keybindings: %s is bound to %s; %s wins", key, strings.Join(names, ", "), list[0].action)
		}
	}
}

func (m *Map) warnf(format string, args ...any) {
	m.warnings = append(m.warnings, fmt.Sprintf(format, args...))
}

// Warnings returns the loader warnings (invalid keys, conflicts, unknown
// actions). The TUI shows them in the startup header.
func (m *Map) Warnings() []string { return append([]string(nil), m.warnings...) }

// Actions returns the actions bound to a keystroke, highest priority first.
func (m *Map) Actions(key string) []Action {
	actions, ok := m.lookup[key]
	if !ok {
		return nil
	}
	return append([]Action(nil), actions...)
}

// ActionsFor resolves the actions bound to one key press. Terminals without
// the Kitty keyboard protocol report shifted letters as uppercase text, so the
// lowercase spelling is tried as a fallback.
func (m *Map) ActionsFor(msg tea.KeyPressMsg) []Action {
	key := msg.Key().Keystroke()
	if actions := m.Actions(key); len(actions) > 0 {
		return actions
	}
	return m.Actions(strings.ToLower(key))
}

// Bound reports whether the action currently has at least one key.
func (m *Map) Bound(action Action) bool { return len(m.bindings[action]) > 0 }

// Keys returns the keys bound to an action.
func (m *Map) Keys(action Action) []string {
	return append([]string(nil), m.bindings[action]...)
}

// Key returns the first key bound to an action, or "" when unbound. It is used
// for hint lines such as "ctrl+o to expand".
func (m *Map) Key(action Action) string {
	keys := m.bindings[action]
	if len(keys) == 0 {
		return ""
	}
	return keys[0]
}

// Bindings returns every binding in a stable order for /hotkeys.
func (m *Map) Bindings() []Binding {
	actions := make([]string, 0, len(m.bindings))
	for action := range m.bindings {
		actions = append(actions, string(action))
	}
	sort.Strings(actions)
	out := make([]Binding, 0, len(actions))
	for _, action := range actions {
		out = append(out, Binding{Action: Action(action), Keys: m.Keys(Action(action))})
	}
	return out
}

// Load reads base <agent-dir>/keybindings.json overrides on top of the
// platform defaults.
func Load(path, goos string) (*Map, error) {
	overrides := map[string][]string{}
	if path != "" {
		loaded, err := config.LoadKeybindings(path)
		if err != nil {
			return nil, err
		}
		overrides = loaded.Bindings
	}
	return New(Defaults(goos), overrides), nil
}

// Normalize canonicalizes one key specification such as "ctrl+shift+x" or
// "pageUp" into the spelling bubbletea uses for Key.Keystroke. Unknown keys
// report false so the caller can warn and ignore them.
func Normalize(spec string) (string, bool) {
	spec = strings.TrimSpace(strings.ToLower(spec))
	if spec == "" {
		return "", false
	}
	if spec == "+" {
		return "+", true
	}
	mods := map[string]bool{}
	base := spec
	if strings.HasSuffix(spec, "++") {
		// "ctrl++" or "+" itself: the trailing plus is the key.
		base = "+"
		spec = strings.TrimSuffix(spec, "+")
		parts := strings.Split(spec, "+")
		for _, part := range parts[:len(parts)-1] {
			if !addModifier(mods, part) {
				return "", false
			}
		}
		return joinKey(mods, base), true
	}
	parts := strings.Split(spec, "+")
	base = parts[len(parts)-1]
	for _, part := range parts[:len(parts)-1] {
		if !addModifier(mods, part) {
			return "", false
		}
	}
	name, ok := normalizeBase(base)
	if !ok {
		return "", false
	}
	return joinKey(mods, name), true
}

func addModifier(mods map[string]bool, part string) bool {
	switch part {
	case "ctrl", "control":
		mods["ctrl"] = true
	case "alt", "opt", "option":
		mods["alt"] = true
	case "shift":
		mods["shift"] = true
	case "meta":
		mods["meta"] = true
	case "hyper":
		mods["hyper"] = true
	case "super":
		mods["super"] = true
	default:
		return false
	}
	return true
}

func joinKey(mods map[string]bool, base string) string {
	order := []string{"ctrl", "alt", "shift", "meta", "hyper", "super"}
	parts := make([]string, 0, len(order)+1)
	for _, mod := range order {
		if mods[mod] {
			parts = append(parts, mod)
		}
	}
	parts = append(parts, base)
	return strings.Join(parts, "+")
}

// baseAliases maps pi's key names to the names bubbletea reports.
var baseAliases = map[string]string{
	"escape":    "esc",
	"esc":       "esc",
	"return":    "enter",
	"enter":     "enter",
	"space":     "space",
	"spacebar":  "space",
	"pageup":    "pgup",
	"pgup":      "pgup",
	"pagedown":  "pgdown",
	"pgdown":    "pgdown",
	"backspace": "backspace",
	"delete":    "delete",
	"del":       "delete",
	"insert":    "insert",
	"ins":       "insert",
	"home":      "home",
	"end":       "end",
	"tab":       "tab",
	"up":        "up",
	"down":      "down",
	"left":      "left",
	"right":     "right",
}

func normalizeBase(base string) (string, bool) {
	if alias, ok := baseAliases[base]; ok {
		return alias, true
	}
	if len(base) == 1 {
		switch {
		case base >= "a" && base <= "z", base >= "0" && base <= "9":
			return base, true
		case strings.ContainsRune("`-=[]\\;',./!@#$%^&*()_+|~{}:<>?", rune(base[0])):
			return base, true
		}
		return "", false
	}
	if len(base) >= 2 && base[0] == 'f' {
		var n int
		if _, err := fmt.Sscanf(base[1:], "%d", &n); err == nil && n >= 1 && n <= 24 {
			return base, true
		}
	}
	return "", false
}
