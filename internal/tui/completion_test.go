package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var testCommands = []CommandInfo{
	{Name: "model", Description: "choose a model", ArgsHint: "[provider/model]"},
	{Name: "thinking", Description: "set thinking level", ArgsHint: "[level]"},
	{Name: "quit", Description: "exit"},
	{Name: "skills", Description: "list loaded skills"},
}

func TestCompleteSlashCommands(t *testing.T) {
	completion := Complete("/", 1, testCommands, t.TempDir())
	if !completion.Visible() || completion.Kind != CompleteCommands {
		t.Fatalf("no slash completion: %+v", completion)
	}
	if len(completion.Items) != len(testCommands) {
		t.Errorf("got %d items", len(completion.Items))
	}
	completion = Complete("/mod", 4, testCommands, t.TempDir())
	if len(completion.Items) != 1 || completion.Items[0].Insert != "/model" {
		t.Fatalf("prefix filter failed: %+v", completion.Items)
	}
	if completion.Items[0].Label != "/model [provider/model]" {
		t.Errorf("args hint missing from label: %q", completion.Items[0].Label)
	}
}

func TestCompleteSlashMidSentence(t *testing.T) {
	if completion := Complete("hello /mod", 10, testCommands, t.TempDir()); completion != nil {
		t.Errorf("slash completion only applies at the start of the line: %+v", completion)
	}
}

func TestCompleteFilePrefix(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "main.go", "package main")
	writeFile(t, dir, "internal/tui/app.go", "package tui")
	writeFile(t, dir, "internal/cli/run.go", "package cli")
	writeFile(t, dir, "docs/readme.md", "docs")

	completion := Complete("look at @internal/", len("look at @internal/"), testCommands, dir)
	if !completion.Visible() || completion.Kind != CompleteFiles {
		t.Fatalf("no file completion: %+v", completion)
	}
	if len(completion.Items) != 2 {
		t.Fatalf("items = %+v", completion.Items)
	}
	inserts := []string{completion.Items[0].Insert, completion.Items[1].Insert}
	if inserts[0] != "@internal/cli/run.go" || inserts[1] != "@internal/tui/app.go" {
		t.Errorf("inserts = %v", inserts)
	}
}

func TestCompleteRespectsGitignore(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, ".gitignore", "node_modules/\n*.log\n!important.log\nbuild/\n")
	writeFile(t, dir, "keep.go", "ok")
	writeFile(t, dir, "debug.log", "ignored")
	writeFile(t, dir, "important.log", "kept by negation")
	writeFile(t, dir, "node_modules/pkg/index.js", "ignored")
	writeFile(t, dir, "build/out.bin", "ignored")

	files := ListFiles(dir, "", 100)
	joined := strings.Join(files, "\n")
	if !strings.Contains(joined, "keep.go") {
		t.Errorf("keep.go missing: %v", files)
	}
	if !strings.Contains(joined, "important.log") {
		t.Errorf("negated pattern must keep important.log: %v", files)
	}
	if strings.Contains(joined, "debug.log") {
		t.Errorf("*.log must be ignored: %v", files)
	}
	if strings.Contains(joined, "node_modules") || strings.Contains(joined, "build/") {
		t.Errorf("ignored directories must be skipped: %v", files)
	}
}

func TestCompleteLimit(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 20; i++ {
		writeFile(t, dir, filepath.Join("src", "file"+itoa(i)+".go"), "package src")
	}
	files := ListFiles(dir, "src/", 5)
	if len(files) != 5 {
		t.Errorf("limit not applied: %d", len(files))
	}
}

func TestCompletionMoveAndApply(t *testing.T) {
	completion := &Completion{Items: []CompletionItem{{Insert: "a"}, {Insert: "b"}}}
	completion.Move(1)
	if item, _ := completion.Current(); item.Insert != "b" {
		t.Errorf("move down = %q", item.Insert)
	}
	completion.Move(1)
	if item, _ := completion.Current(); item.Insert != "a" {
		t.Errorf("move wraps = %q", item.Insert)
	}
	line, cursor := ApplyCompletion("/mo", 3, 0, "/model")
	if line != "/model" || cursor != 6 {
		t.Errorf("apply = %q, %d", line, cursor)
	}
}

func writeFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
