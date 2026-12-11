package pi

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestDiscoverSkills(t *testing.T) {
	user := SkillDir{Dir: filepath.Join("..", "..", "testdata", "skills", "user"), Scope: "user"}
	project := SkillDir{Dir: filepath.Join("..", "..", "testdata", "skills", "project"), Scope: "project"}
	skills, warnings := DiscoverSkills([]SkillDir{user, project})

	names := map[string]Skill{}
	for _, skill := range skills {
		names[skill.Name] = skill
	}
	if len(skills) != 4 {
		t.Fatalf("skills = %v", names)
	}
	for _, want := range []string{"alpha", "Bad_Name", "beta", "deep"} {
		if _, ok := names[want]; !ok {
			t.Errorf("missing skill %q in %v", want, names)
		}
	}
	if names["alpha"].Scope != "user" || !strings.Contains(names["alpha"].Path, filepath.Join("user", "alpha", "SKILL.md")) {
		t.Errorf("alpha = %+v; user skill must win the collision", names["alpha"])
	}
	if !names["deep"].DisableModelInvocation {
		t.Error("disable-model-invocation was not parsed")
	}
	if _, ok := names["hidden"]; ok {
		t.Error("hidden directory was scanned")
	}
	if _, ok := names["ignored"]; ok {
		t.Error("node_modules was scanned")
	}

	all := strings.Join(warnings, "\n")
	for _, want := range []string{
		`skill "alpha" at`,
		"description is required",
		"name contains invalid characters",
		"unterminated frontmatter",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("warnings missing %q:\n%s", want, all)
		}
	}
}

func TestReadSkillInstructions(t *testing.T) {
	body, err := ReadSkillInstructions(filepath.Join("..", "..", "testdata", "skills", "user", "alpha", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(body, "# Alpha") || strings.Contains(body, "description:") {
		t.Errorf("body = %q", body)
	}
}

func TestDiscoverSkillsEmpty(t *testing.T) {
	skills, warnings := DiscoverSkills([]SkillDir{{Dir: filepath.Join(t.TempDir(), "missing")}})
	if len(skills) != 0 || len(warnings) != 0 {
		t.Fatalf("skills=%v warnings=%v", skills, warnings)
	}
}

func TestParseFrontmatter(t *testing.T) {
	values, body, err := parseFrontmatter([]byte("\ufeff---\nname: \"quoted name\"\nflag: true\ncount: 3\n---\nbody\n"))
	if err != nil {
		t.Fatal(err)
	}
	if values["name"] != "quoted name" || values["flag"] != true || values["count"] != float64(3) {
		t.Errorf("values = %#v", values)
	}
	if body != "body\n" {
		t.Errorf("body = %q", body)
	}
	if _, _, err := parseFrontmatter([]byte("no frontmatter")); err != nil {
		t.Errorf("plain markdown must not error: %v", err)
	}
}

func TestParseFrontmatterBlockScalar(t *testing.T) {
	values, _, err := parseFrontmatter([]byte("---\nname: x\ndescription: >-\n  line one\n  line two\n\n  second paragraph\nmetadata:\n  nested: true\nallowed-tools:\n  - read\n---\nbody\n"))
	if err != nil {
		t.Fatal(err)
	}
	if values["name"] != "x" {
		t.Errorf("name = %v", values["name"])
	}
	description, _ := values["description"].(string)
	if !strings.Contains(description, "line one line two") || !strings.Contains(description, "\n") {
		t.Errorf("folded description = %q", description)
	}
	if _, ok := values["nested"]; ok {
		t.Error("nested mapping leaked into top-level values")
	}

	values, _, err = parseFrontmatter([]byte("---\ndescription: |\n  keep\n  newlines\n---\n"))
	if err != nil {
		t.Fatal(err)
	}
	if values["description"] != "keep\nnewlines" {
		t.Errorf("literal description = %q", values["description"])
	}
}
