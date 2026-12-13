package ext

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestBadExtensionsProduceWarnings(t *testing.T) {
	dir := t.TempDir()
	writeExtension(t, dir, "a-syntax.js", `export default function ( { oops`)
	writeExtension(t, dir, "b-throw.js", `export default function () { throw new Error("boom"); }`)
	writeExtension(t, dir, "c-loop.js", `export default function () { while (true) {} }`)
	writeExtension(t, dir, "d-good.js", `
export default function (pi) {
  pi.registerTool({
    name: "good",
    description: "still works",
    parameters: { type: "object" },
    async execute() { return { text: "good" }; },
  });
}
`)
	// The 100ms eval timeout must only bound the bad user extensions: the
	// built-in one is larger and its load alone can exceed it under -race, which
	// would add a fourth "interrupted" warning and make the test flaky.
	h := newTestHost(t, Options{ExtensionDir: dir, Timeout: 100 * time.Millisecond, Disabled: []string{"ask-user-question"}})
	warnings := h.Warnings()
	if len(warnings) != 3 {
		t.Fatalf("warnings = %v", warnings)
	}
	joined := strings.Join(warnings, "\n")
	for _, want := range []string{"a-syntax", "b-throw", "c-loop"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("warning for %s missing: %v", want, warnings)
		}
	}
	if _, ok := h.lookupTool("good"); !ok {
		t.Fatalf("good extension did not load: %v", h.ToolNames())
	}
	good, _ := h.lookupTool("good")
	out, err := h.invokeTool(context.Background(), good.index, `{}`)
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}
	if out.Text != "good" {
		t.Fatalf("out = %+v", out)
	}
}

func TestDisabledExtensionSkipped(t *testing.T) {
	dir := t.TempDir()
	writeExtension(t, dir, "off.js", `
export default function (pi) {
  pi.registerTool({ name: "off", description: "", parameters: { type: "object" }, async execute() { return "off"; } });
}
`)
	h := newTestHost(t, Options{ExtensionDir: dir, Disabled: []string{"off", "ask-user-question"}})
	if _, ok := h.lookupTool("off"); ok {
		t.Fatal("disabled extension loaded")
	}
	if names := h.ToolNames(); len(names) != 0 {
		t.Fatalf("tools = %v", names)
	}
}

func TestUserExtensionCanImportSibling(t *testing.T) {
	dir := t.TempDir()
	writeExtension(t, dir, "shared.js", `export const hello = () => "from sibling";`)
	writeExtension(t, dir, "uses.js", `
import { hello } from "ezpi:ext/shared.js";
export default function (pi) {
  pi.registerTool({
    name: "sibling",
    description: "",
    parameters: { type: "object" },
    async execute() { return { text: hello() }; },
  });
}
`)
	h := newTestHost(t, Options{ExtensionDir: dir, Disabled: []string{"ask-user-question"}})
	tool, ok := h.lookupTool("sibling")
	if !ok {
		t.Fatalf("tools = %v warnings=%v", h.ToolNames(), h.Warnings())
	}
	out, err := h.invokeTool(context.Background(), tool.index, `{}`)
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}
	if out.Text != "from sibling" {
		t.Fatalf("out = %+v", out)
	}
}

func TestTwoToolCallsDoNotMix(t *testing.T) {
	dir := t.TempDir()
	writeExtension(t, dir, "pair.js", `
export default function (pi) {
  for (const name of ["first", "second"]) {
    pi.registerTool({
      name: name,
      description: "",
      parameters: { type: "object" },
      async execute(args) {
        for (let i = 0; i < args.delay; i++) await null;
        return { text: name + ":" + args.tag };
      },
    });
  }
}
`)
	h := newTestHost(t, Options{ExtensionDir: dir, Disabled: []string{"ask-user-question"}})
	first, _ := h.lookupTool("first")
	second, _ := h.lookupTool("second")
	type outcome struct {
		text string
		err  error
	}
	results := map[string]outcome{}
	var mu sync.Mutex
	done := make(chan string, 2)
	go func() {
		out, err := h.invokeTool(context.Background(), first.index, `{"delay":40,"tag":"a"}`)
		mu.Lock()
		results["first"] = outcome{out.Text, err}
		mu.Unlock()
		done <- "first"
	}()
	go func() {
		out, err := h.invokeTool(context.Background(), second.index, `{"delay":5,"tag":"b"}`)
		mu.Lock()
		results["second"] = outcome{out.Text, err}
		mu.Unlock()
		done <- "second"
	}()
	for i := 0; i < 2; i++ {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("tool calls did not finish")
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if results["first"].err != nil || results["first"].text != "first:a" {
		t.Fatalf("first = %+v", results["first"])
	}
	_ = strings.TrimSpace("")
	if results["second"].err != nil || results["second"].text != "second:b" {
		t.Fatalf("second = %+v", results["second"])
	}
}

func TestHostRejectsModuleOutsideExtensionDir(t *testing.T) {
	dir := t.TempDir()
	writeExtension(t, dir, "evil.js", `
import * as secret from "ezpi:ext/../../secret.js";
export default function (pi) { pi.registerTool({ name: "x", description: "", parameters: {}, async execute() { return {}; } }); }
`)
	h := newTestHost(t, Options{ExtensionDir: dir})
	// The import fails at load time, so the extension is skipped with a warning
	// and the built-in one still loads.
	if names := h.ToolNames(); len(names) != 1 || names[0] != "ask_user_question" {
		t.Fatalf("tools = %v", names)
	}
	found := false
	for _, warning := range h.Warnings() {
		if strings.Contains(warning, "outside the extension directory") || strings.Contains(warning, "evil.js") {
			found = true
		}
	}
	if !found {
		t.Fatalf("warnings = %v", h.Warnings())
	}
}
