package bash

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// ResolveShell finds bash using the order from Standards.md §3.2:
// settings.shellPath, then on Windows %ProgramFiles%\Git\bin\bash.exe and
// %ProgramFiles(x86)%\Git\bin\bash.exe, then bash on PATH.
func ResolveShell(configured, goos string, env func(string) string, lookPath func(string) (string, error)) (string, error) {
	if configured != "" {
		return configured, nil
	}
	if env == nil {
		env = os.Getenv
	}
	if lookPath == nil {
		return "", errors.New("bash: lookPath is nil")
	}
	if goos == "windows" {
		for _, key := range []string{"ProgramFiles", "ProgramFiles(x86)"} {
			if root := env(key); root != "" {
				candidate := filepath.Join(root, "Git", "bin", "bash.exe")
				if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
					return candidate, nil
				}
			}
		}
		if path, err := lookPath("bash.exe"); err == nil {
			return path, nil
		}
		return "", errors.New("bash not found: install Git for Windows or set settings.shellPath")
	}
	if path, err := lookPath("bash"); err == nil {
		return path, nil
	}
	return "", fmt.Errorf("bash not found: install bash or set settings.shellPath")
}
