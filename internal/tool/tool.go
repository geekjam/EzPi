// Package tool defines the tool registry and the result type shared by tools.
// The registry holds bash and the tools contributed by enabled MCP servers
// (Standards.md §6).
package tool

import (
	"context"
	"fmt"

	"github.com/geekjam/ezpi/internal/provider"
)

// Image is one base64 image returned by a tool (an MCP image content block).
type Image struct {
	// Data is the base64 encoding of the image bytes.
	Data     string
	MimeType string
}

// Result is the outcome of one tool call.
type Result struct {
	Text     string
	IsError  bool
	ExitCode int
	Detached bool
	PID      int
	LogPath  string
	// Images are the images the tool returned next to its text (MCP image
	// content blocks). The agent normalizes them through internal/image and
	// attaches them to the tool result message as image blocks; Text carries
	// the text parts only.
	Images []Image
	// Display is the interface receipt an extension tool reports for its block
	// in the transcript. The model never sees it: it is not part of the tool
	// result text, the --json schema, or the session file (Standards.md §9.1).
	Display *Display
}

// Display is one tool block's interface text, supplied by an extension tool
// through renderCall/renderResult. Title heads the block; Lines are the body,
// already wrapped for the width the extension was given.
type Display struct {
	Title string
	Lines []string
}

// Describer is implemented by tools that render their own transcript block.
// The agent asks for the call snapshot before the tool runs and keeps the
// result's Display afterwards, so the render path never waits on a tool.
type Describer interface {
	DescribeCall(ctx context.Context, args map[string]any) *Display
}

// Tool is one callable tool.
type Tool interface {
	Name() string
	Description() string
	InputSchema() map[string]any
	Call(ctx context.Context, args map[string]any) (Result, error)
}

// Registry holds the tools offered to the model in a stable order.
type Registry struct {
	order []string
	tools map[string]Tool
}

// NewRegistry returns a registry containing tools.
func NewRegistry(tools ...Tool) *Registry {
	r := &Registry{tools: map[string]Tool{}}
	for _, t := range tools {
		r.Register(t)
	}
	return r
}

// Register adds or replaces one tool, keeping its original position.
func (r *Registry) Register(t Tool) {
	if t == nil || t.Name() == "" {
		return
	}
	if r.tools == nil {
		r.tools = map[string]Tool{}
	}
	if _, exists := r.tools[t.Name()]; !exists {
		r.order = append(r.order, t.Name())
	}
	r.tools[t.Name()] = t
}

// Lookup finds a tool by name.
func (r *Registry) Lookup(name string) (Tool, bool) {
	t, ok := r.tools[name]
	return t, ok
}

// Names returns tool names in registration order.
func (r *Registry) Names() []string {
	return append([]string(nil), r.order...)
}

// Len returns the number of registered tools.
func (r *Registry) Len() int { return len(r.order) }

// Specs returns the provider-facing tool specifications.
func (r *Registry) Specs() []provider.ToolSpec {
	specs := make([]provider.ToolSpec, 0, len(r.order))
	for _, name := range r.order {
		t := r.tools[name]
		schema := t.InputSchema()
		if schema == nil {
			schema = map[string]any{"type": "object"}
		}
		specs = append(specs, provider.ToolSpec{
			Name:        t.Name(),
			Description: t.Description(),
			Parameters:  schema,
		})
	}
	return specs
}

// Call runs a tool by name and converts registry errors into a helpful form.
func (r *Registry) Call(ctx context.Context, name string, args map[string]any) (Result, error) {
	t, ok := r.Lookup(name)
	if !ok {
		return Result{}, fmt.Errorf("unknown tool %q (available: %v)", name, r.Names())
	}
	return t.Call(ctx, args)
}
