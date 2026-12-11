// Package tool defines the tool registry and the result type shared by tools.
// The registry holds bash and the tools contributed by enabled MCP servers
// (Standards.md §6).
package tool

import (
	"context"
	"fmt"

	"github.com/cnjam/ezpi/internal/provider"
)

// Result is the outcome of one tool call.
type Result struct {
	Text     string
	IsError  bool
	ExitCode int
	Detached bool
	PID      int
	LogPath  string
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
