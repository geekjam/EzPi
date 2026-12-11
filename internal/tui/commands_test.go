package tui

import "testing"

func TestParseCommand(t *testing.T) {
	tests := []struct {
		input string
		name  string
		args  string
		ok    bool
	}{
		{"/model", "model", "", true},
		{"/model anthropic/claude", "model", "anthropic/claude", true},
		{"  /NAME  my session  ", "name", "my session", true},
		{"/compact keep the diff", "compact", "keep the diff", true},
		{"/", "", "", false},
		{"hello", "", "", false},
		{"/mod el", "mod", "el", true},
	}
	for _, test := range tests {
		name, args, ok := ParseCommand(test.input)
		if ok != test.ok || name != test.name || args != test.args {
			t.Errorf("ParseCommand(%q) = (%q, %q, %v); want (%q, %q, %v)",
				test.input, name, args, ok, test.name, test.args, test.ok)
		}
	}
}

func TestBuiltinCommandsAreUnique(t *testing.T) {
	seen := map[string]bool{}
	for _, command := range builtinCommands {
		if command.Name == "" || command.Description == "" {
			t.Errorf("command missing name/description: %+v", command)
		}
		if seen[command.Name] {
			t.Errorf("duplicate command %q", command.Name)
		}
		seen[command.Name] = true
	}
	for _, required := range []string{"model", "thinking", "settings", "resume", "name", "fork",
		"compact", "context", "skills", "mcp", "trust", "init", "reload", "quit"} {
		if !seen[required] {
			t.Errorf("command /%s is missing", required)
		}
	}
}

func TestSplitModelRef(t *testing.T) {
	if provider, model := splitModelRef("anthropic/claude-sonnet-5", "p"); provider != "anthropic" || model != "claude-sonnet-5" {
		t.Errorf("split = %q, %q", provider, model)
	}
	if provider, model := splitModelRef("gpt-5", "openai"); provider != "openai" || model != "gpt-5" {
		t.Errorf("split = %q, %q", provider, model)
	}
}

func TestCompletionCommandsIncludeHints(t *testing.T) {
	completion := Complete("/thi", 4, builtinCommands, t.TempDir())
	if !completion.Visible() {
		t.Fatal("no completion for /thi")
	}
	if completion.Items[0].Insert != "/thinking" {
		t.Errorf("insert = %q", completion.Items[0].Insert)
	}
}

func TestCommandInfosIncludeResources(t *testing.T) {
	app := &App{meta: Meta{
		Templates: []TemplateInfo{{Name: "review", Description: "Review changes", Hint: "[focus]"}},
		Skills:    []SkillInfo{{Name: "foo", Description: "Demo skill"}},
	}}
	infos := app.commandInfos()
	found := map[string]bool{}
	for _, info := range infos {
		found[info.Name] = true
	}
	if !found["review"] || !found["skill:foo"] {
		t.Fatalf("commandInfos missing resources: %v", found)
	}
}
