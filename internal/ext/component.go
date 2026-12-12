package ext

import (
	"context"
	"encoding/json"
	"fmt"

	"modernc.org/quickjs"
)

// size returns the terminal size the UI last reported.
func (h *Host) size() (int, int) {
	if h.opts.Size != nil {
		if width, height := h.opts.Size(); width > 0 && height > 0 {
			return width, height
		}
	}
	return 80, 24
}

// componentHostFunc implements pi.ui.custom. It runs inside JavaScript, so it
// must not block: it registers a pending component and returns the promise the
// caller awaits. The presenter runs on its own goroutine; when it finishes,
// the promise is settled on the VM goroutine and the caller's async function
// resumes during the next job drain.
func (h *Host) componentHostFunc(spec quickjs.Value) quickjs.Value {
	fail := func(err error) quickjs.Value {
		pc, pcErr := h.vm.NewPromiseCapability()
		if pcErr != nil {
			// Without a capability there is no way to report the failure to
			// JavaScript; return an already-settled promise-like value.
			return quickjs.Value{}
		}
		_, _ = pc.Reject.Call(quickjs.UndefinedValue, err.Error())
		pc.Resolve.Free()
		pc.Reject.Free()
		return pc.Promise
	}
	if h.opts.UI == nil || !h.opts.HasUI {
		return fail(fmt.Errorf("this run has no interactive UI"))
	}
	pc, err := h.vm.NewPromiseCapability()
	if err != nil {
		return fail(err)
	}
	id := h.nextID
	h.nextID++

	title := stringProperty(spec, "title")
	attention := boolProperty(spec, "attention")

	if _, err := h.vm.CallValue("__ezpiComponentRegister", id, spec); err != nil {
		_, _ = pc.Reject.Call(quickjs.UndefinedValue, err.Error())
		pc.Resolve.Free()
		pc.Reject.Free()
		return pc.Promise
	}

	parent := h.opCtx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)

	comp := &pendingComponent{
		id:     id,
		pc:     pc,
		cancel: cancel,
		spec: ComponentSpec{
			Title:     title,
			Attention: attention,
			Render:    h.componentRender(ctx, id),
			OnKey:     h.componentKey(ctx, id),
			OnPaste:   h.componentPaste(ctx, id),
		},
	}
	h.pending[id] = comp

	go func() {
		h.finishComponent(id, h.opts.UI.RunComponent(ctx, comp.spec))
	}()
	return pc.Promise
}

// componentRender returns the Render callback for one component.
func (h *Host) componentRender(ctx context.Context, id int) func(int, int) ([]string, error) {
	return func(width, height int) ([]string, error) {
		value, err := h.call(ctx, func() (any, error) {
			return h.vm.CallValue("__ezpiComponentRender", id, width, height)
		})
		if err != nil {
			return nil, err
		}
		text, err := valueText(value)
		if err != nil {
			return nil, err
		}
		var payload struct {
			Lines   []string `json:"lines"`
			Error   string   `json:"error"`
			Missing bool     `json:"missing"`
		}
		if err := json.Unmarshal([]byte(text), &payload); err != nil {
			return nil, fmt.Errorf("component render: %w", err)
		}
		if payload.Error != "" {
			return payload.Lines, fmt.Errorf("%s", payload.Error)
		}
		if payload.Missing {
			return nil, ErrClosed
		}
		return payload.Lines, nil
	}
}

// componentKey returns the OnKey callback for one component.
func (h *Host) componentKey(ctx context.Context, id int) func(string) (bool, error) {
	return func(key string) (bool, error) {
		value, err := h.call(ctx, func() (any, error) {
			return h.vm.CallValue("__ezpiComponentKey", id, key)
		})
		if err != nil {
			return false, err
		}
		return componentClosed(value)
	}
}

// componentPaste returns the OnPaste callback for one component.
func (h *Host) componentPaste(ctx context.Context, id int) func(string) (bool, error) {
	return func(text string) (bool, error) {
		value, err := h.call(ctx, func() (any, error) {
			return h.vm.CallValue("__ezpiComponentPaste", id, text)
		})
		if err != nil {
			return false, err
		}
		return componentClosed(value)
	}
}

// componentClosed reads the status the runtime reported.
func componentClosed(value any) (bool, error) {
	text, err := valueText(value)
	if err != nil {
		return false, err
	}
	var payload struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal([]byte(text), &payload); err != nil {
		return false, fmt.Errorf("component key: %w", err)
	}
	return payload.Status == "close", nil
}

// finishComponent settles one component promise on the VM goroutine. The
// component's own state decided the value already (runtime.js resolves it from
// the last key result), so the host only reports how the component ended.
func (h *Host) finishComponent(id int, runErr error) {
	_, _ = h.call(context.Background(), func() (any, error) {
		comp, ok := h.pending[id]
		if !ok {
			return nil, nil
		}
		delete(h.pending, id)
		comp.cancel()
		pc := comp.pc
		comp.pc = nil
		if pc == nil {
			return nil, nil
		}
		defer pc.Resolve.Free()
		defer pc.Reject.Free()
		encoded, _ := h.vm.Call("__ezpiComponentValue", id)
		text, _ := encoded.(string)
		_, _ = h.vm.CallValue("__ezpiComponentRelease", id)
		if runErr != nil {
			_, _ = pc.Reject.Call(quickjs.UndefinedValue, runErr.Error())
			return nil, nil
		}
		parsed, parseErr := h.vm.Call("__ezpiParseValue", text)
		if parseErr != nil {
			_, _ = pc.Reject.Call(quickjs.UndefinedValue, parseErr.Error())
			return nil, parseErr
		}
		if _, err := pc.Resolve.Call(quickjs.UndefinedValue, parsed); err != nil {
			return nil, err
		}
		return nil, nil
	})
}

// valueText reads a string result from one VM call.
func valueText(value any) (string, error) {
	switch v := value.(type) {
	case string:
		return v, nil
	case nil:
		return "", nil
	case quickjs.Value:
		text, err := v.Any()
		if err != nil {
			return "", err
		}
		return valueText(text)
	case *quickjs.Object:
		return v.String(), nil
	default:
		data, err := json.Marshal(value)
		if err != nil {
			return "", err
		}
		return string(data), nil
	}
}

// stringProperty reads a string property from a JS object, tolerating absence.
func stringProperty(value quickjs.Value, name string) string {
	atom, err := value.VM().NewAtom(name)
	if err != nil {
		return ""
	}
	prop, err := value.GetPropertyValue(atom)
	if err != nil {
		return ""
	}
	defer prop.Free()
	text, err := prop.Any()
	if err != nil {
		return ""
	}
	out, _ := text.(string)
	return out
}

// boolProperty reads a boolean property from a JS object.
func boolProperty(value quickjs.Value, name string) bool {
	atom, err := value.VM().NewAtom(name)
	if err != nil {
		return false
	}
	prop, err := value.GetPropertyValue(atom)
	if err != nil {
		return false
	}
	defer prop.Free()
	out, err := prop.Any()
	if err != nil {
		return false
	}
	flag, _ := out.(bool)
	return flag
}
