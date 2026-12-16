package config

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"runtime"
	"strings"

	"github.com/geekjam/ezpi/internal/pi"
)

// Credential is one provider entry in auth.json.
type Credential struct {
	Type string
	Key  string
}

// Auth is the parsed auth.json. Unknown fields and entries are preserved so a
// write-back does not disturb pi's own data. Resolved key commands are cached
// for the lifetime of the process.
type Auth struct {
	path    string
	raw     map[string]any
	entries map[string]Credential
	cache   map[string]string

	env         func(string) string
	run         func(context.Context, string) (string, error)
	permWarning string
}

// LoadAuth reads auth.json. A missing file yields an empty credential set.
func LoadAuth(path string) (*Auth, error) {
	a := &Auth{
		path:    path,
		raw:     map[string]any{},
		entries: map[string]Credential{},
		cache:   map[string]string{},
		env:     os.Getenv,
		run:     runShellCommand,
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return a, nil
		}
		return nil, err
	}
	if info, statErr := os.Stat(path); statErr == nil {
		a.permWarning = insecureAuthPermWarning(info.Mode())
	}
	var root map[string]any
	if err := UnmarshalJSONC(data, &root); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	a.raw = root
	for _, name := range sortedKeys(root) {
		if strings.HasPrefix(name, "$") {
			continue
		}
		entry, err := parseCredential(name, root[name])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		a.entries[name] = entry
	}
	return a, nil
}

func parseCredential(provider string, value any) (Credential, error) {
	raw := asMap(value)
	if raw == nil {
		return Credential{}, fmt.Errorf("entry %q is not an object", provider)
	}
	cred := Credential{Type: asString(raw["type"]), Key: asString(raw["key"])}
	if cred.Type == "" {
		return Credential{}, fmt.Errorf("entry %q is missing type", provider)
	}
	return cred, nil
}

// Path returns the auth.json path this value was loaded from.
func (a *Auth) Path() string { return a.path }

// PermWarning reports insecure file permissions, or "" when they are fine.
// Windows permission bits are emulated by Go, so the check is Unix only.
func (a *Auth) PermWarning() string { return a.permWarning }

// Providers returns the configured provider names sorted alphabetically.
func (a *Auth) Providers() []string {
	return sortedKeys(a.entries)
}

// Credential returns the stored credential for provider.
func (a *Auth) Credential(provider string) (Credential, bool) {
	c, ok := a.entries[provider]
	return c, ok
}

// Resolve returns the actual API key for provider, expanding $VAR and !command
// forms (Standards.md §3.4). Command output is cached per process.
func (a *Auth) Resolve(ctx context.Context, provider string) (string, error) {
	cred, ok := a.entries[provider]
	if !ok {
		return "", fmt.Errorf("%w: no credential for provider %q", pi.ErrNoCredentials, provider)
	}
	switch cred.Type {
	case "api_key":
		// continue below
	case "oauth":
		return "", fmt.Errorf("%w: provider %q uses OAuth; ezpi supports API keys only (use pi to log in or switch to an API key)",
			pi.ErrUnsupportedAuth, provider)
	default:
		return "", fmt.Errorf("%w: provider %q uses auth type %q", pi.ErrUnsupportedAuth, provider, cred.Type)
	}

	key := cred.Key
	switch {
	case key == "":
		return "", fmt.Errorf("%w: provider %q has an empty key", pi.ErrNoCredentials, provider)
	case strings.HasPrefix(key, "$"):
		name := strings.TrimPrefix(key, "$")
		value := a.env(name)
		if value == "" {
			return "", fmt.Errorf("%w: environment variable %s is empty for provider %q", pi.ErrNoCredentials, name, provider)
		}
		return value, nil
	case strings.HasPrefix(key, "!"):
		if value, ok := a.cache[key]; ok {
			return value, nil
		}
		value, err := a.run(ctx, strings.TrimPrefix(key, "!"))
		if err != nil {
			return "", fmt.Errorf("provider %q: key command failed: %w", provider, err)
		}
		value = strings.TrimSpace(value)
		if value == "" {
			return "", fmt.Errorf("%w: provider %q key command produced no output", pi.ErrNoCredentials, provider)
		}
		a.cache[key] = value
		return value, nil
	default:
		return key, nil
	}
}

// Set stores an api_key credential in memory. Call Save to persist it.
func (a *Auth) Set(provider, key string) error {
	if provider == "" {
		return errors.New("auth: provider must not be empty")
	}
	if key == "" {
		return errors.New("auth: key must not be empty")
	}
	a.raw[provider] = map[string]any{"type": "api_key", "key": key}
	a.entries[provider] = Credential{Type: "api_key", Key: key}
	return nil
}

// Remove deletes a provider entry. It reports whether the provider existed.
func (a *Auth) Remove(provider string) bool {
	if _, ok := a.entries[provider]; !ok {
		return false
	}
	delete(a.raw, provider)
	delete(a.entries, provider)
	return true
}

// Save backs up and atomically writes auth.json with mode 0600.
func (a *Auth) Save() error {
	if a.path == "" {
		return errors.New("auth: no path")
	}
	if _, err := backupFile(a.path, 0o600); err != nil {
		return err
	}
	data, err := marshalIndent(a.raw)
	if err != nil {
		return fmt.Errorf("auth: %w", err)
	}
	if err := writeFileAtomic(a.path, data, 0o600); err != nil {
		return fmt.Errorf("auth: %w", err)
	}
	return nil
}

// insecureAuthPermWarning returns a warning when group or other permission
// bits are set on auth.json.
func insecureAuthPermWarning(mode os.FileMode) string {
	if runtime.GOOS == "windows" {
		return ""
	}
	if perm := mode.Perm(); perm&0o077 != 0 {
		return fmt.Sprintf("auth.json has permissions %04o; expected 0600", perm)
	}
	return ""
}

// runShellCommand executes one shell command and returns its stdout.
func runShellCommand(ctx context.Context, command string) (string, error) {
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "cmd.exe", "/C", command)
	} else {
		cmd = exec.CommandContext(ctx, "/bin/sh", "-c", command)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return "", fmt.Errorf("%s: %w", msg, err)
		}
		return "", err
	}
	return stdout.String(), nil
}
