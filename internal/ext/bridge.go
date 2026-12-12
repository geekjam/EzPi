package ext

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"modernc.org/quickjs"
)

// bridgeFuncs returns the host functions runtime.js calls. They all run on the
// VM goroutine: a component host function registers a pending promise and
// returns it, so the caller's async function suspends and the VM goroutine goes
// back to its command loop instead of blocking inside JavaScript.
func (h *Host) bridgeFuncs() map[string]quickjs.HostFunc {
	return map[string]quickjs.HostFunc{
		"__ezpiContext":      h.hostContext,
		"__ezpiKeys":         h.hostKeys,
		"__ezpiStyle":        h.hostStyle,
		"__ezpiBold":         h.hostBold,
		"__ezpiMarkdown":     h.hostMarkdown,
		"__ezpiWidth":        h.hostWidth,
		"__ezpiTruncate":     h.hostTruncate,
		"__ezpiWrap":         h.hostWrap,
		"__ezpiPad":          h.hostPad,
		"__ezpiSize":         h.hostSize,
		"__ezpiNotify":       h.hostNotify,
		"__ezpiLog":          h.hostLog,
		"__ezpiRegisterTool": h.hostRegisterTool,
	}
}

// jsonArg converts one host-function argument to a Go value. Host functions
// receive plain Go values, so a JSON string is the transport for structured
// data and a JSON-encoded result is the way back.
func jsonArg(args []any, index int) (string, error) {
	if index >= len(args) || args[index] == nil {
		return "", fmt.Errorf("argument %d: missing", index+1)
	}
	switch value := args[index].(type) {
	case string:
		return value, nil
	case json.Marshaler:
		data, err := value.MarshalJSON()
		if err != nil {
			return "", fmt.Errorf("argument %d: %w", index+1, err)
		}
		return string(data), nil
	case *quickjs.Object:
		return value.String(), nil
	default:
		data, err := json.Marshal(value)
		if err != nil {
			return "", fmt.Errorf("argument %d: %w", index+1, err)
		}
		return string(data), nil
	}
}

func intArg(args []any, index int, fallback int) int {
	if index >= len(args) || args[index] == nil {
		return fallback
	}
	switch value := args[index].(type) {
	case int:
		return value
	case int64:
		return int(value)
	case float64:
		return int(value)
	}
	return fallback
}

// marshalResult renders one Go value as the JSON string a host function
// returns. A string passes through unchanged.
func marshalResult(value any) (any, error) {
	if value == nil {
		return "", nil
	}
	if text, ok := value.(string); ok {
		return text, nil
	}
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return string(data), nil
}

func (h *Host) hostContext(args []any) (any, error) {
	return marshalResult(map[string]any{
		"cwd":      h.opts.Cwd,
		"agentDir": h.opts.AgentDir,
		"session":  h.opts.Session,
		"mode":     h.opts.Mode,
		"hasUI":    h.opts.HasUI,
	})
}

func (h *Host) hostKeys(args []any) (any, error) {
	action, err := jsonArg(args, 0)
	if err != nil {
		return nil, err
	}
	var keys []string
	if h.opts.Keys != nil {
		keys = h.opts.Keys(action)
	}
	if keys == nil {
		keys = []string{}
	}
	return marshalResult(keys)
}

func (h *Host) hostStyle(args []any) (any, error) {
	role, err := jsonArg(args, 0)
	if err != nil {
		return nil, err
	}
	text, err := jsonArg(args, 1)
	if err != nil {
		return nil, err
	}
	if h.opts.Style == nil {
		return text, nil
	}
	return h.opts.Style(role, text), nil
}

func (h *Host) hostBold(args []any) (any, error) {
	text, err := jsonArg(args, 0)
	if err != nil {
		return nil, err
	}
	if h.opts.Bold == nil {
		return text, nil
	}
	return h.opts.Bold(text), nil
}

func (h *Host) hostMarkdown(args []any) (any, error) {
	text, err := jsonArg(args, 0)
	if err != nil {
		return nil, err
	}
	width := intArg(args, 1, 80)
	if h.opts.Markdown == nil {
		return marshalResult(strings.Split(strings.TrimRight(text, "\n"), "\n"))
	}
	return marshalResult(h.opts.Markdown(text, width))
}

func (h *Host) hostWidth(args []any) (any, error) {
	text, err := jsonArg(args, 0)
	if err != nil {
		return nil, err
	}
	return displayWidth(text), nil
}

func (h *Host) hostTruncate(args []any) (any, error) {
	text, err := jsonArg(args, 0)
	if err != nil {
		return nil, err
	}
	return truncateCells(text, intArg(args, 1, 0)), nil
}

func (h *Host) hostWrap(args []any) (any, error) {
	text, err := jsonArg(args, 0)
	if err != nil {
		return nil, err
	}
	return marshalResult(wrapCells(text, intArg(args, 1, 80)))
}

func (h *Host) hostPad(args []any) (any, error) {
	text, err := jsonArg(args, 0)
	if err != nil {
		return nil, err
	}
	return padCells(text, intArg(args, 1, 0)), nil
}

func (h *Host) hostSize(args []any) (any, error) {
	width, height := h.size()
	return marshalResult(map[string]any{"width": width, "height": height})
}

func (h *Host) hostNotify(args []any) (any, error) {
	text, err := jsonArg(args, 0)
	if err != nil {
		return nil, err
	}
	if h.opts.Notify != nil && text != "" {
		h.opts.Notify(text)
	}
	return "", nil
}

func (h *Host) hostLog(args []any) (any, error) {
	level, err := jsonArg(args, 0)
	if err != nil {
		return nil, err
	}
	message, err := jsonArg(args, 1)
	if err != nil {
		return nil, err
	}
	if h.opts.Log != nil {
		h.opts.Log(level, message)
	}
	return "", nil
}

// hostRegisterTool records one registered tool. The tool implementation stays
// in JavaScript; Go keeps only the index into the runtime's registry.
func (h *Host) hostRegisterTool(args []any) (any, error) {
	decl, err := jsonArg(args, 0)
	if err != nil {
		return nil, err
	}
	index := intArg(args, 1, -1)
	if index < 0 {
		return nil, fmt.Errorf("tool registration needs an index")
	}
	var spec struct {
		Name        string         `json:"name"`
		Description string         `json:"description"`
		Parameters  map[string]any `json:"parameters"`
		Snippet     string         `json:"snippet"`
	}
	if err := json.Unmarshal([]byte(decl), &spec); err != nil {
		return nil, fmt.Errorf("tool declaration: %w", err)
	}
	if spec.Name == "" {
		return nil, fmt.Errorf("tool declaration needs a name")
	}
	if _, exists := h.lookupTool(spec.Name); exists {
		return nil, fmt.Errorf("tool %q is already registered", spec.Name)
	}
	t := &Tool{
		host:        h,
		name:        spec.Name,
		description: spec.Description,
		parameters:  spec.Parameters,
		snippet:     spec.Snippet,
		index:       index,
	}
	h.toolsMu.Lock()
	h.tools = append(h.tools, t)
	h.toolsMu.Unlock()
	return "", nil
}

func (h *Host) lookupTool(name string) (*Tool, bool) {
	h.toolsMu.Lock()
	defer h.toolsMu.Unlock()
	for _, t := range h.tools {
		if t.name == name {
			return t, true
		}
	}
	return nil, false
}

// toolEntry is one registered tool's host-side view, used by the prompt.
type toolEntry struct {
	Name    string
	Snippet string
}

// toolEntries returns the registered tools sorted by name (diagnostics).
func (h *Host) toolEntries() []toolEntry {
	h.toolsMu.Lock()
	defer h.toolsMu.Unlock()
	entries := make([]toolEntry, 0, len(h.tools))
	for _, t := range h.tools {
		entries = append(entries, toolEntry{Name: t.name, Snippet: t.snippet})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	return entries
}
