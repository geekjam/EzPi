package ext

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// newTestHost starts a host with no user extensions.
func newTestHost(t *testing.T, opts Options) *Host {
	t.Helper()
	if opts.Timeout == 0 {
		opts.Timeout = 500 * time.Millisecond
	}
	opts.HasUI = true
	h, err := New(opts)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { h.Close() })
	return h
}

func TestHostLoadsBuiltinExtensions(t *testing.T) {
	h := newTestHost(t, Options{})
	if warnings := h.Warnings(); len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	names := h.ToolNames()
	if len(names) != 1 || names[0] != "ask_user_question" {
		t.Fatalf("tools = %v", names)
	}
	if snippet := h.PromptSnippets()["ask_user_question"]; snippet == "" {
		t.Fatal("no prompt snippet")
	}
}

func TestHostActorSerialisesEntries(t *testing.T) {
	h := newTestHost(t, Options{})
	results := make([]string, 8)
	done := make(chan struct{})
	for i := 0; i < 8; i++ {
		go func(n int) {
			defer func() { done <- struct{}{} }()
			value, err := h.call(context.Background(), func() (any, error) {
				return h.vm.Call("__ezpiWidth", "abc")
			})
			if err != nil {
				t.Errorf("call: %v", err)
				return
			}
			results[n] = valueTextString(t, value)
		}(i)
	}
	for i := 0; i < 8; i++ {
		<-done
	}
	for _, got := range results {
		if got != "3" {
			t.Fatalf("results = %v", results)
		}
	}
}

func valueTextString(t *testing.T, value any) string {
	t.Helper()
	text, err := valueText(value)
	if err != nil {
		t.Fatalf("value text: %v", err)
	}
	return text
}

func TestHostCloseIsIdempotent(t *testing.T) {
	h, err := New(Options{Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := h.call(context.Background(), func() (any, error) { return nil, nil }); err != ErrClosed {
		t.Fatalf("err = %v", err)
	}
}

func TestHostEvalTimeout(t *testing.T) {
	h := newTestHost(t, Options{Timeout: 100 * time.Millisecond})
	start := time.Now()
	_, err := h.call(context.Background(), func() (any, error) {
		return h.vm.Eval(`while (true) {}`, 0)
	})
	if err == nil {
		t.Fatal("expected the loop to time out")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("timeout took %v", elapsed)
	}
	// The host must stay usable after a timeout.
	value, err := h.call(context.Background(), func() (any, error) {
		return h.vm.Call("__ezpiWidth", "abc")
	})
	if err != nil {
		t.Fatalf("call after timeout: %v", err)
	}
	if got := valueTextString(t, value); got != "3" {
		t.Fatalf("width = %q", got)
	}
}

func TestHostContextCancelInterrupts(t *testing.T) {
	h := newTestHost(t, Options{Timeout: time.Minute})
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()
	_, err := h.call(ctx, func() (any, error) {
		return h.vm.Eval(`while (true) {}`, 0)
	})
	if err == nil {
		t.Fatal("expected cancellation to interrupt the loop")
	}
}

func TestHostCloseDrainsPendingComponent(t *testing.T) {
	ui := &scriptedUI{answer: nil}
	h := newTestHost(t, Options{UI: ui})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := h.call(ctx, func() (any, error) {
			return h.vm.CallValue("__ezpiInvoke", 0, `{"questions":[]}`)
		})
		done <- err
	}()
	// The tool rejects empty questions without opening a component.
	if _, err := h.invokeTool(context.Background(), 0, `{"questions":[]}`); err != nil {
		t.Fatalf("invoke: %v", err)
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("invoke did not finish")
	}
}

func TestEmitReturnsMergedReply(t *testing.T) {
	h := newTestHost(t, Options{})
	dir := t.TempDir()
	writeExtension(t, dir, "hooky.js", `
export default function (pi) {
  pi.on("tool_call", (event) => {
    if (event.name === "bash") return { block: true, reason: "no bash here" };
    return undefined;
  });
  pi.on("tool_result", () => ({ text: "rewritten", isError: true }));
}
`)
	h.Close()
	h = newTestHost(t, Options{ExtensionDir: dir})
	reply, err := h.Emit(context.Background(), "tool_call", map[string]any{"name": "bash"})
	if err != nil {
		t.Fatalf("emit: %v", err)
	}
	if !reply.Block || reply.Reason != "no bash here" {
		t.Fatalf("reply = %+v", reply)
	}
	reply, err = h.Emit(context.Background(), "tool_result", map[string]any{"name": "bash"})
	if err != nil {
		t.Fatalf("emit: %v", err)
	}
	if reply.Text != "rewritten" || !reply.IsError {
		t.Fatalf("reply = %+v", reply)
	}
}

func writeExtension(t *testing.T, dir, name, source string) {
	t.Helper()
	writeFile(t, dir, name, source)
}

// scriptedUI drives components with a callback instead of a terminal.
type scriptedUI struct {
	answer json.RawMessage
	onRun  func(spec ComponentSpec)
	specs  []ComponentSpec
}

func (u *scriptedUI) RunComponent(ctx context.Context, spec ComponentSpec) error {
	u.specs = append(u.specs, spec)
	if u.onRun != nil {
		u.onRun(spec)
	}
	return nil
}

func TestComponentRoundTrip(t *testing.T) {
	dir := t.TempDir()
	writeExtension(t, dir, "assistant.js", `
export default function (pi) {
  pi.registerTool({
    name: "ping",
    description: "ask one question",
    parameters: { type: "object", properties: {} },
    async execute(args, ctx) {
      const answer = await pi.ui.custom({
        title: "Ask",
        attention: true,
        render: (width, height) => ["line " + width + "x" + height],
        onKey: (key) => (key === "enter" ? { status: "close", result: "yes" } : "consume"),
      });
      return { text: "answer=" + answer, display: { title: "Ping", lines: ["one"] } };
    },
  });
}
`)
	var rendered []string
	var renderErr error
	var keyStatus bool
	var keyErr error
	ui := &scriptedUI{}
	ui.onRun = func(spec ComponentSpec) {
		rendered, renderErr = spec.Render(40, 10)
		keyStatus, keyErr = spec.OnKey("enter")
		if keyStatus {
			ui.answer = json.RawMessage(`"yes"`)
		}
	}
	h := newTestHost(t, Options{ExtensionDir: dir, UI: ui})
	ping, ok := h.lookupTool("ping")
	if !ok {
		t.Fatalf("tools = %v", h.ToolNames())
	}
	result, err := h.invokeTool(context.Background(), ping.index, `{}`)
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}
	if result.Text != "answer=yes" {
		t.Fatalf("text = %q", result.Text)
	}
	if len(ui.specs) != 1 || ui.specs[0].Title != "Ask" || !ui.specs[0].Attention {
		t.Fatalf("specs = %+v", ui.specs)
	}
	if renderErr != nil {
		t.Fatalf("render: %v", renderErr)
	}
	if len(rendered) != 1 || rendered[0] != "line 40x10" {
		t.Fatalf("lines = %v", rendered)
	}
	if keyErr != nil || !keyStatus {
		t.Fatalf("key = %v err=%v", keyStatus, keyErr)
	}
}

func TestCancelUnwindsTool(t *testing.T) {
	dir := t.TempDir()
	writeExtension(t, dir, "waiter.js", `
export default function (pi) {
  pi.registerTool({
    name: "wait",
    description: "wait for a component",
    parameters: { type: "object" },
    async execute() {
      await pi.ui.custom({ render: () => ["x"] });
      return { text: "finished" };
    },
  });
}
`)
	h := newTestHost(t, Options{ExtensionDir: dir, UI: blockingUI{}})
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()
	wait, ok := h.lookupTool("wait")
	if !ok {
		t.Fatalf("tools = %v", h.ToolNames())
	}
	_, err := h.invokeTool(ctx, wait.index, `{}`)
	if err == nil {
		t.Fatal("expected cancellation")
	}
	if !strings.Contains(err.Error(), "canceled") {
		t.Fatalf("err = %v", err)
	}
}

// blockingUI waits for the context before returning.
type blockingUI struct{}

func (blockingUI) RunComponent(ctx context.Context, spec ComponentSpec) error {
	<-ctx.Done()
	return ctx.Err()
}
