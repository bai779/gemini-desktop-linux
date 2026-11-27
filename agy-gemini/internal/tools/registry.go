package tools

import (
	"context"
	"fmt"
	"strings"
	"sync"
)

type registeredTool struct {
	spec    ToolSpec
	handler ToolHandler
}

// Registry stores tool declarations and dispatches tool executions.
type Registry struct {
	mu    sync.RWMutex
	order []string
	tools map[string]registeredTool
}

// NewRegistry creates an empty tool Registry.
func NewRegistry() *Registry {
	return &Registry{
		tools: make(map[string]registeredTool),
	}
}

// Register registers or replaces a tool specification and handler by spec.Name.
func (r *Registry) Register(spec ToolSpec, h ToolHandler) {
	if spec.Name == "" || h == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.tools[spec.Name]; !exists {
		r.order = append(r.order, spec.Name)
	}
	r.tools[spec.Name] = registeredTool{spec: spec, handler: h}
}

// Unregister removes a tool from the registry.
func (r *Registry) Unregister(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.tools[name]; !exists {
		return
	}
	delete(r.tools, name)
	filtered := r.order[:0]
	for _, n := range r.order {
		if n != name {
			filtered = append(filtered, n)
		}
	}
	r.order = filtered
}

// Has reports whether a tool with the given name is registered.
func (r *Registry) Has(name string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if _, ok := r.tools[name]; ok {
		return true
	}
	if trimmed, ok := strings.CutPrefix(name, "client:"); ok {
		_, exists := r.tools[trimmed]
		return exists
	}
	return false
}

// Declarations returns all registered tool specifications in deterministic registration order.
func (r *Registry) Declarations() []ToolSpec {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]ToolSpec, 0, len(r.order))
	for _, name := range r.order {
		if rt, ok := r.tools[name]; ok {
			out = append(out, rt.spec)
		}
	}
	return out
}

// Execute invokes the handler registered for name. Accepts optional "client:" prefix.
func (r *Registry) Execute(ctx context.Context, ectx *ExecContext, name string, args map[string]any) ToolResult {
	r.mu.RLock()
	rt, ok := r.tools[name]
	if !ok {
		if trimmed, hasPrefix := strings.CutPrefix(name, "client:"); hasPrefix {
			rt, ok = r.tools[trimmed]
		}
	}
	r.mu.RUnlock()

	if !ok || rt.handler == nil {
		return ErrorResult(fmt.Sprintf("unknown tool: %s", name))
	}
	if args == nil {
		args = map[string]any{}
	}
	if ectx == nil {
		ectx = &ExecContext{}
	}
	return rt.handler(ctx, ectx, args)
}
