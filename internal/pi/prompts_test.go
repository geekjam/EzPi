package pi

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func mkdirWrite(dir, name, content string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644)
}

func TestDiscoverPrompts(t *testing.T) {
	dir := filepath.Join("..", "..", "testdata", "prompts")
	templates, warnings := DiscoverPrompts([]PromptDir{{Dir: dir, Scope: "user"}})
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	if len(templates) != 2 {
		t.Fatalf("templates = %v", templates)
	}
	byName := map[string]PromptTemplate{}
	for _, template := range templates {
		byName[template.Name] = template
	}
	review := byName["review"]
	if review.Description != "Review staged git changes" || review.ArgumentHint != "[focus]" {
		t.Errorf("review = %+v", review)
	}
	if !strings.Contains(review.Content, "Review the staged changes.") || strings.Contains(review.Content, "description:") {
		t.Errorf("content = %q", review.Content)
	}
	plain := byName["plain"]
	if plain.Description != "Explain the last error in one paragraph." {
		t.Errorf("plain description = %q", plain.Description)
	}
	if _, ok := byName["ignored"]; ok {
		t.Error("nested prompt was loaded")
	}
	if _, ok := byName["review.md.bak"]; ok {
		t.Error("non-markdown file was loaded")
	}
}

func TestDiscoverPromptsCollision(t *testing.T) {
	root := t.TempDir()
	first := filepath.Join(root, "first")
	second := filepath.Join(root, "second")
	for _, dir := range []string{first, second} {
		if err := mkdirWrite(dir, "same.md", "---\ndescription: from "+filepath.Base(dir)+"\n---\nbody\n"); err != nil {
			t.Fatal(err)
		}
	}
	templates, warnings := DiscoverPrompts([]PromptDir{{Dir: first, Scope: "user"}, {Dir: second, Scope: "project"}})
	if len(templates) != 1 || !strings.Contains(templates[0].Path, "first") {
		t.Fatalf("templates = %+v", templates)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "already used") {
		t.Fatalf("warnings = %v", warnings)
	}
}

func TestParseCommandArgs(t *testing.T) {
	tests := []struct {
		input string
		want  []string
	}{
		{"", nil},
		{"one two", []string{"one", "two"}},
		{`"API compatibility" fix`, []string{"API compatibility", "fix"}},
		{`doesn't split`, []string{"doesn't", "split"}},
		{`"the \"fast\" path"`, []string{`the "fast" path`}},
		{`"unclosed quote`, []string{`"unclosed`, "quote"}},
		{`"" empty`, []string{"", "empty"}},
		{`  spaced   out  `, []string{"spaced", "out"}},
		{`'single quoted'`, []string{"single quoted"}},
	}
	for _, test := range tests {
		got := ParseCommandArgs(test.input)
		if !reflect.DeepEqual(got, test.want) {
			t.Errorf("ParseCommandArgs(%q) = %#v; want %#v", test.input, got, test.want)
		}
	}
}

func TestSubstituteArgs(t *testing.T) {
	args := []string{"one", "two", "three"}
	tests := map[string]string{
		"$1":            "one",
		"$2-$3":         "two-three",
		"$9":            "",
		"$@":            "one two three",
		"$ARGUMENTS":    "one two three",
		"${1:-default}": "one",
		"${9:-default}": "default",
		"${1:-}":        "one",
		"${9:-}":        "",
		"${@:-none}":    "one two three",
		"${@:2}":        "two three",
		"${@:0}":        "one two three",
		"${@:2:2}":      "two three",
		"${@:9:2}":      "",
		"literal $1":    "literal one",
	}
	for input, want := range tests {
		if got := SubstituteArgs(input, args); got != want {
			t.Errorf("SubstituteArgs(%q) = %q; want %q", input, got, want)
		}
	}
	// Empty defaults and arguments must not recurse.
	if got := SubstituteArgs("${1:-$2}", []string{""}); got != "$2" {
		t.Errorf("default recursed: %q", got)
	}
}

func TestExpandTemplate(t *testing.T) {
	dir := filepath.Join("..", "..", "testdata", "prompts")
	templates, _ := DiscoverPrompts([]PromptDir{{Dir: dir, Scope: "user"}})
	var review PromptTemplate
	for _, template := range templates {
		if template.Name == "review" {
			review = template
		}
	}
	got := ExpandTemplate(&review, `"API compatibility"`)
	if !strings.Contains(got, "Focus on API compatibility.") {
		t.Errorf("expanded = %q", got)
	}
	if !strings.Contains(got, "All args: API compatibility.") {
		t.Errorf("expanded $@ = %q", got)
	}
	got = ExpandTemplate(&review, "")
	if !strings.Contains(got, "Focus on correctness, security, and error handling.") {
		t.Errorf("default = %q", got)
	}
}
