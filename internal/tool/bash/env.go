package bash

import (
	"path"
	"sort"
	"strings"
)

// EnvPolicy mirrors the shell_environment_policy object in ezpi.json.
type EnvPolicy struct {
	Inherit               string
	Exclude               []string
	IncludeOnly           []string
	Set                   map[string]string
	IgnoreDefaultExcludes bool
}

// defaultExcludes keep common secrets out of child processes unless the user
// opts out with ignore_default_excludes.
var defaultExcludes = []string{"*KEY*", "*SECRET*", "*TOKEN*", "*PASSWORD*"}

// coreEnv is the small set inherited for inherit=core.
var coreEnv = []string{
	"HOME", "LOGNAME", "PATH", "SHELL", "USER", "TMPDIR", "TMP", "TEMP",
	"LANG", "LC_ALL", "TERM", "SYSTEMROOT", "COMSPEC", "PATHEXT", "WINDIR",
}

// BuildEnv filters the parent environment and applies policy overrides and
// injected PI_* variables. Names are compared case-insensitively; the last
// value for a name wins.
func BuildEnv(parent []string, policy EnvPolicy, inject map[string]string) []string {
	inherit := policy.Inherit
	if inherit == "" {
		inherit = "all"
	}
	values := map[string]string{}
	names := map[string]string{}
	add := func(name, value string) {
		if name == "" {
			return
		}
		key := strings.ToUpper(name)
		values[key] = value
		names[key] = name
	}
	drop := func(key string) {
		delete(values, key)
		delete(names, key)
	}

	switch inherit {
	case "none":
		// start empty
	case "core":
		for _, entry := range parent {
			name, value, ok := strings.Cut(entry, "=")
			if !ok || !isCoreName(name) {
				continue
			}
			add(name, value)
		}
	default:
		for _, entry := range parent {
			name, value, ok := strings.Cut(entry, "=")
			if !ok {
				continue
			}
			add(name, value)
		}
	}

	if inherit != "none" {
		if len(policy.IncludeOnly) > 0 {
			for key := range names {
				if !matchesAny(names[key], policy.IncludeOnly) {
					drop(key)
				}
			}
		} else {
			patterns := policy.Exclude
			if !policy.IgnoreDefaultExcludes {
				patterns = append(append([]string{}, defaultExcludes...), policy.Exclude...)
			}
			for key := range names {
				if matchesAny(names[key], patterns) {
					drop(key)
				}
			}
		}
	}

	for name, value := range policy.Set {
		add(name, value)
	}
	for name, value := range inject {
		add(name, value)
	}

	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	env := make([]string, 0, len(keys))
	for _, key := range keys {
		env = append(env, names[key]+"="+values[key])
	}
	return env
}

func isCoreName(name string) bool {
	upper := strings.ToUpper(name)
	for _, core := range coreEnv {
		if upper == core {
			return true
		}
	}
	return false
}

func matchesAny(name string, patterns []string) bool {
	upper := strings.ToUpper(name)
	for _, pattern := range patterns {
		if pattern == "" {
			continue
		}
		if matched, err := path.Match(strings.ToUpper(pattern), upper); err == nil && matched {
			return true
		}
	}
	return false
}
