package prompt

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// InstructionFiles returns the AGENTS.md chain in load order:
// <agent-dir>/AGENTS.md first, then from the repository root down to cwd. At
// each project level AGENTS.override.md wins over AGENTS.md, which wins over
// CLAUDE.md. Project files are only returned when trusted is true
// (Standards.md §8.2).
func InstructionFiles(agentDir, cwd string, trusted bool) []string {
	var files []string
	if agentDir != "" {
		appendIfExists(&files, filepath.Join(agentDir, "AGENTS.md"))
	}
	if !trusted || cwd == "" {
		return files
	}
	root := GitRoot(cwd)
	if root == "" {
		root = filepath.Clean(cwd)
	}
	for _, dir := range directoriesFrom(root, cwd) {
		for _, name := range []string{"AGENTS.override.md", "AGENTS.md", "CLAUDE.md"} {
			path := filepath.Join(dir, name)
			if exists(path) {
				files = append(files, path)
				break
			}
		}
	}
	return files
}

// GitRoot walks up from cwd until it finds a .git entry. It returns "" when
// the directory is not inside a repository.
func GitRoot(cwd string) string {
	if cwd == "" {
		return ""
	}
	dir := filepath.Clean(cwd)
	for {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// directoriesFrom returns root followed by every directory down to cwd.
func directoriesFrom(root, cwd string) []string {
	rel, err := filepath.Rel(root, cwd)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return []string{filepath.Clean(cwd)}
	}
	dirs := []string{root}
	dir := root
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if part == "" || part == "." {
			continue
		}
		dir = filepath.Join(dir, part)
		dirs = append(dirs, dir)
	}
	return dirs
}

// LoadInstructions reads and concatenates instruction files. Each file is
// prefixed with its path so the model can tell the sources apart.
func LoadInstructions(files []string) (string, error) {
	var b strings.Builder
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return "", fmt.Errorf("read %s: %w", file, err)
		}
		text := strings.TrimSpace(string(data))
		if text == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		fmt.Fprintf(&b, "Instructions from %s:\n%s", file, text)
	}
	return b.String(), nil
}

func appendIfExists(files *[]string, path string) {
	if exists(path) {
		*files = append(*files, path)
	}
}

func exists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
