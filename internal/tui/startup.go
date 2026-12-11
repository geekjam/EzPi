package tui

import (
	"fmt"
	"sort"
	"strings"
)

// StartupOptions is the data behind the startup header (README.md §3.2).
type StartupOptions struct {
	Version      string
	Cwd          string
	ContextFiles []string
	Skills       []string
	Prompts      []string
	Themes       []string
	Compat       []string
	Trusted      bool
	Warnings     []string
}

// Header renders the startup block. Empty sections are omitted so a fresh
// install shows only what is actually loaded.
func (o StartupOptions) Header() []string {
	version := o.Version
	if version == "" {
		version = "dev"
	}
	lines := []string{
		"ezpi v" + version,
		"escape interrupt · ctrl+c/ctrl+d clear/exit · / commands · ! bash · ctrl+o more",
		"Press ctrl+o to show full startup help and loaded resources.",
	}
	if len(o.Warnings) > 0 {
		lines = append(lines, "")
		for _, warning := range o.Warnings {
			lines = append(lines, "warning: "+warning)
		}
	}
	lines = append(lines, "")
	if section := section("Context", o.ContextFiles, ""); section != nil {
		lines = append(lines, section...)
	}
	if section := section("Skills", o.Skills, ""); section != nil {
		lines = append(lines, section...)
	}
	if section := section("Prompts", o.Prompts, "/"); section != nil {
		lines = append(lines, section...)
	}
	if section := section("Themes", o.Themes, ""); section != nil {
		lines = append(lines, section...)
	}
	if section := section("Compat", o.Compat, ""); section != nil {
		lines = append(lines, section...)
	}
	return lines
}

// section renders a resource list as a label line plus one indented line of
// comma-separated values, so long lists stay horizontal instead of stacking.
func section(name string, values []string, prefix string) []string {
	values = compact(values)
	if len(values) == 0 {
		return nil
	}
	sorted := append([]string(nil), values...)
	sort.Strings(sorted)
	for i, value := range sorted {
		sorted[i] = prefix + value
	}
	return []string{"[" + name + "]", "  " + strings.Join(sorted, ", ")}
}

func compact(values []string) []string {
	out := values[:0]
	seen := map[string]bool{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

// CompatLine formats the [Compat] warning for extensions and packages, which
// ezpi lists but never executes (README.md §4.5).
func CompatLine(extensions []string, packages []string) []string {
	var lines []string
	if len(extensions) > 0 {
		lines = append(lines, fmt.Sprintf("extensions: %d 个（%s）未加载 —— ezpi 不执行 TypeScript 扩展",
			len(extensions), strings.Join(extensions, ", ")))
	}
	if len(packages) > 0 {
		lines = append(lines, fmt.Sprintf("packages: %d 个（%s）未加载 —— ezpi 不执行 TypeScript 扩展",
			len(packages), strings.Join(packages, ", ")))
	}
	return lines
}
