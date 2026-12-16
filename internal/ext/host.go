// Package ext hosts JavaScript extensions in an embedded QuickJS VM
// (README.md §7.2, Standards.md §6.1). One Host owns one VM on one goroutine:
// every entry into JavaScript — loading, tool execution, component rendering,
// event dispatch — is a command on that goroutine, because the QuickJS binding
// panics when a VM is entered from two goroutines at once.
package ext

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"modernc.org/quickjs"

	"github.com/geekjam/ezpi/internal/tool"
)

//go:embed builtin/*.js
var builtinFS embed.FS

// Defaults for the extension host.
const (
	// DefaultTimeout bounds every single entry into JavaScript.
	DefaultTimeout = 5 * time.Second
	// memoryLimit keeps a runaway extension from exhausting the process.
	memoryLimit = 64 << 20

	// BuiltinPrefix names the modules embedded in this package; user modules
	// live directly under ezpi:ext/.
	BuiltinPrefix = "ezpi:ext/builtin/"
	// UserPrefix names modules read from <agent-dir>/extensions.
	UserPrefix = "ezpi:ext/"
	// runtimeModule holds the `pi` facade (builtin/runtime.js).
	runtimeModule = BuiltinPrefix + "runtime.js"
)

// ErrClosed reports use of a host that has been closed.
var ErrClosed = errors.New("extension host closed")

// Options configure a Host.
type Options struct {
	// Cwd, AgentDir, Session, Mode and HasUI are exposed to extensions
	Cwd      string
	AgentDir string
	Session  string
	Mode     string
	HasUI    bool

	// Timeout is the per-entry JavaScript timeout (ezpi.json extensions.timeout_s).
	Timeout time.Duration
	// ExtensionDir is <agent-dir>/extensions; missing or empty means none.
	ExtensionDir string
	// Disabled lists extension ids (file names without .js) that are skipped.
	Disabled []string
	// Config maps an extension id to its ezpi.json extensions.config object.
	Config map[string]map[string]any

	// Keys resolves a keymap action ("tui.select.up") to its bound keys.
	Keys func(action string) []string
	// Style renders text with a theme role, Bold applies bold, and Markdown
	// renders markdown to lines. The CLI supplies them so internal/ext stays
	// free of TUI imports.
	Style    func(role, text string) string
	Bold     func(text string) string
	Markdown func(text string, width int) []string

	// UI presents pi.ui.custom components. A nil UI makes pi.ui.custom reject.
	UI UI
	// Notify shows a one-line notice (pi.ui.notify).
	Notify func(text string)
	// Log writes one extension log line.
	Log func(level, message string)
	// Size reports the current terminal size (pi.ui.size).
	Size func() (width, height int)
}

// UI presents generic components created by extensions.
type UI interface {
	// RunComponent shows one component until the component closes or ctx
	// ends. The promise returned to JavaScript is settled by the host, so the
	// UI only reports how it ended.
	RunComponent(ctx context.Context, spec ComponentSpec) error
}

// ComponentSpec is one generic overlay component. Render returns plain text
// lines for the given size; OnKey and OnPaste report whether the component
// closed (see Standards.md §9.1).
type ComponentSpec struct {
	Title     string
	Attention bool
	Render    func(width, height int) ([]string, error)
	OnKey     func(key string) (bool, error)
	OnPaste   func(text string) (bool, error)
}

// Host owns the VM goroutine and the loaded extensions.
type Host struct {
	opts Options

	mu     sync.Mutex
	closed bool
	cmds   chan command
	done   chan struct{}

	vm *quickjs.VM

	toolsMu  sync.Mutex
	tools    []*Tool
	warnings []string

	// The fields below belong to the VM goroutine and need no lock.
	pending map[int]*pendingComponent
	nextID  int
	// opCtx is the context of the command currently running; components
	// created inside it inherit its cancellation.
	opCtx context.Context
}

type command struct {
	fn   func() (any, error)
	done chan commandResult
}

type commandResult struct {
	value any
	err   error
}

// pendingComponent is a component registered by pi.ui.custom whose promise is
// still unresolved.
type pendingComponent struct {
	id     int
	spec   ComponentSpec
	pc     *quickjs.PromiseCapability
	cancel context.CancelFunc
}

// New starts a host and loads the built-in and user extensions.
func New(opts Options) (*Host, error) {
	if opts.Timeout <= 0 {
		opts.Timeout = DefaultTimeout
	}
	h := &Host{
		opts:    opts,
		cmds:    make(chan command),
		done:    make(chan struct{}),
		pending: map[int]*pendingComponent{},
	}
	started := make(chan error, 1)
	go h.loop(started)
	if err := <-started; err != nil {
		h.Close()
		return nil, err
	}
	return h, nil
}

// Warnings returns load warnings, in discovery order.
func (h *Host) Warnings() []string {
	h.toolsMu.Lock()
	defer h.toolsMu.Unlock()
	return append([]string(nil), h.warnings...)
}

// Tools returns the extension tools in registration order.
func (h *Host) Tools() []tool.Tool {
	h.toolsMu.Lock()
	defer h.toolsMu.Unlock()
	out := make([]tool.Tool, len(h.tools))
	for i, t := range h.tools {
		out[i] = t
	}
	return out
}

// ToolNames returns the registered extension tool names.
func (h *Host) ToolNames() []string {
	h.toolsMu.Lock()
	defer h.toolsMu.Unlock()
	names := make([]string, len(h.tools))
	for i, t := range h.tools {
		names[i] = t.name
	}
	return names
}

// PromptSnippets returns one prompt line per registered tool that declared a
// snippet, keyed by tool name.
func (h *Host) PromptSnippets() map[string]string {
	h.toolsMu.Lock()
	defer h.toolsMu.Unlock()
	out := map[string]string{}
	for _, t := range h.tools {
		if t.snippet != "" {
			out[t.name] = t.snippet
		}
	}
	return out
}

// Close stops the VM goroutine. It is safe to call multiple times.
func (h *Host) Close() error {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		<-h.done
		return nil
	}
	h.closed = true
	close(h.cmds)
	h.mu.Unlock()
	<-h.done
	return nil
}

// call posts one command to the VM goroutine and waits for it. When ctx ends
// first, the VM is interrupted and call still waits for the command to finish,
// so the next caller never observes a half-entered VM.
func (h *Host) call(ctx context.Context, fn func() (any, error)) (any, error) {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return nil, ErrClosed
	}
	res := make(chan commandResult, 1)
	wrapped := command{fn: func() (any, error) {
		prev := h.opCtx
		h.opCtx = ctx
		defer func() { h.opCtx = prev }()
		return fn()
	}, done: res}
	select {
	case h.cmds <- wrapped:
	case <-ctx.Done():
		h.mu.Unlock()
		return nil, ctx.Err()
	}
	vm := h.vm
	h.mu.Unlock()

	select {
	case r := <-res:
		return r.value, r.err
	case <-ctx.Done():
		if vm != nil {
			vm.Interrupt()
		}
		r := <-res
		if r.err == nil {
			r.err = ctx.Err()
		}
		return r.value, r.err
	}
}

// loop owns the VM for its whole life.
func (h *Host) loop(started chan error) {
	defer close(h.done)
	vm, err := quickjs.NewVM()
	if err != nil {
		started <- fmt.Errorf("create JavaScript VM: %w", err)
		return
	}
	h.vm = vm
	defer vm.Close()
	vm.SetMemoryLimit(memoryLimit)
	vm.SetEvalTimeout(h.opts.Timeout)
	vm.SetModuleLoader(h.loadModule, nil)

	if err := h.installBridge(); err != nil {
		started <- err
		return
	}
	h.loadExtensions()
	started <- nil

	for cmd := range h.cmds {
		value, err := cmd.fn()
		if err == nil {
			if drainErr := h.drain(); drainErr != nil {
				err = drainErr
			}
		}
		cmd.done <- commandResult{value: value, err: err}
	}
	h.rejectAllPending(ErrClosed)
}

// drain runs pending JavaScript jobs (promise reactions, async continuations)
// to completion. A failure also rejects every unresolved component so a
// component promise can never keep a tool call waiting.
func (h *Host) drain() error {
	err := h.drainJobs()
	if err != nil {
		h.rejectAllPending(err)
	}
	return err
}

// drainJobs runs the job queue, reporting the first job failure.
func (h *Host) drainJobs() error {
	_, err := h.vm.ExecutePendingJobs()
	return err
}

// loadModule resolves in-memory ES modules for SetModuleLoader.
func (h *Host) loadModule(vm *quickjs.VM, name string) (string, error) {
	if strings.HasPrefix(name, BuiltinPrefix) {
		return h.readBuiltin(strings.TrimPrefix(name, BuiltinPrefix))
	}
	if strings.HasPrefix(name, UserPrefix) {
		rel := strings.TrimPrefix(name, UserPrefix)
		if h.opts.ExtensionDir == "" {
			return "", fmt.Errorf("module %q: no extension directory", name)
		}
		path := filepath.Join(h.opts.ExtensionDir, filepath.FromSlash(rel))
		// A module name is user-supplied code, not a path: keep it inside the
		// extension directory so `ezpi:ext/../x` cannot read arbitrary files.
		if inside, err := withinDir(h.opts.ExtensionDir, path); err != nil || !inside {
			return "", fmt.Errorf("module %q: outside the extension directory", name)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return "", fmt.Errorf("module %q: %w", name, err)
		}
		return string(data), nil
	}
	return "", fmt.Errorf("module %q: unknown module name", name)
}

// withinDir reports whether path resolves inside dir.
func withinDir(dir, path string) (bool, error) {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return false, err
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return false, err
	}
	rel, err := filepath.Rel(absDir, absPath)
	if err != nil {
		return false, err
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)), nil
}

func (h *Host) readBuiltin(name string) (string, error) {
	data, err := builtinFS.ReadFile("builtin/" + name)
	if err != nil {
		return "", fmt.Errorf("built-in module %q: %w", name, err)
	}
	return string(data), nil
}

// installBridge registers the host functions the runtime facade calls and
// evaluates the runtime module in global scope.
func (h *Host) installBridge() error {
	for name, fn := range h.bridgeFuncs() {
		if err := h.vm.RegisterHostFunc(name, fn); err != nil {
			return fmt.Errorf("register host function %s: %w", name, err)
		}
	}
	if err := h.vm.RegisterFunc("__ezpiCustom", h.componentHostFunc, false); err != nil {
		return fmt.Errorf("register host function __ezpiCustom: %w", err)
	}
	runtime, err := h.readBuiltin("runtime.js")
	if err != nil {
		return err
	}
	if _, err := h.vm.Eval(runtime, quickjs.EvalGlobal); err != nil {
		return fmt.Errorf("evaluate runtime.js: %w", err)
	}
	return nil
}

// loadExtensions loads the built-in extensions and then the user extensions,
// one file each, sorted by name. A failure in one extension becomes a warning;
// it never stops the others or the host.
func (h *Host) loadExtensions() {
	disabled := map[string]bool{}
	for _, id := range h.opts.Disabled {
		disabled[id] = true
	}
	builtin, err := builtinFS.ReadDir("builtin")
	if err != nil {
		h.addWarning(fmt.Sprintf("extensions: %v", err))
	}
	names := make([]string, 0, len(builtin))
	for _, entry := range builtin {
		names = append(names, entry.Name())
	}
	sort.Strings(names)
	for _, name := range names {
		if name == "runtime.js" || !strings.HasSuffix(name, ".js") {
			continue
		}
		id := strings.TrimSuffix(name, ".js")
		if disabled[id] {
			continue
		}
		if err := h.evalExtension(id, BuiltinPrefix+name); err != nil {
			h.addWarning(err.Error())
		}
	}

	entries, err := os.ReadDir(h.opts.ExtensionDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		h.addWarning(fmt.Sprintf("extensions: %v", err))
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".js") {
			continue
		}
		id := strings.TrimSuffix(name, ".js")
		if disabled[id] {
			continue
		}
		if err := h.evalExtension(id, UserPrefix+name); err != nil {
			h.addWarning(err.Error())
		}
	}
}

// evalExtension imports one extension module and calls its default export with
// a per-extension `pi` facade.
func (h *Host) evalExtension(id, module string) error {
	config := "{}"
	if values, ok := h.opts.Config[id]; ok {
		if data, err := json.Marshal(values); err == nil {
			config = string(data)
		}
	}
	call, err := h.vm.EvalValue(fmt.Sprintf(`globalThis.__ezpiRuntime.load(%q, %q)`, module, config), quickjs.EvalGlobal)
	if err != nil {
		return fmt.Errorf("extension %s: %v", id, err)
	}
	defer call.Free()

	var loadErr error
	settled := false
	if _, err := call.Then(func(v quickjs.Value) {
		settled = true
		if v.IsUndefined() {
			loadErr = errors.New("default export is not a function")
		}
	}, func(v quickjs.Value) {
		settled = true
		e := quickjs.ErrorFromValue(v)
		loadErr = errors.New(errorText(e))
	}); err != nil {
		return fmt.Errorf("extension %s: %v", id, err)
	}
	if err := h.drainJobs(); err != nil {
		return fmt.Errorf("extension %s: %v", id, err)
	}
	if loadErr != nil && !settled {
		return fmt.Errorf("extension %s: %v", id, loadErr)
	}
	if loadErr != nil {
		return fmt.Errorf("extension %s: %v", id, loadErr)
	}
	if !settled {
		return fmt.Errorf("extension %s: module did not finish loading", id)
	}
	return nil
}

// errorText renders a JavaScript exception the way it reads in a console.
func errorText(e *quickjs.Error) string {
	switch {
	case e == nil:
		return "unknown error"
	case e.Message != "":
		return e.Message
	case e.Name != "":
		return e.Name
	case e.Error() != "":
		return e.Error()
	}
	return "unknown error"
}

func (h *Host) addWarning(message string) {
	h.toolsMu.Lock()
	h.warnings = append(h.warnings, message)
	h.toolsMu.Unlock()
}

// rejectAllPending rejects every unresolved component promise; used on close
// and when a job drain aborts.
func (h *Host) rejectAllPending(err error) {
	for id, comp := range h.pending {
		comp.cancel()
		if comp.pc != nil {
			_, _ = comp.pc.Reject.Call(quickjs.UndefinedValue, err.Error())
			comp.pc.Resolve.Free()
			comp.pc.Reject.Free()
			comp.pc = nil
		}
		delete(h.pending, id)
	}
}
