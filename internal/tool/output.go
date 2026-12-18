package tool

import "context"

// OutputSink receives raw output chunks a tool produces while it runs. A chunk
// may arrive from any goroutine (bash delivers them from os/exec's pipe copy
// goroutines, inside OutputBuffer's lock), so an implementation must not block:
// buffer the chunk and hand the work to another goroutine.
type OutputSink func(chunk []byte)

type outputSinkKey struct{}

// WithOutputSink attaches sink to ctx so the tool called with that context can
// stream its output to the caller. The agent installs a per-call sink in
// runTool; tools fall back to their own configuration when ctx carries none.
func WithOutputSink(ctx context.Context, sink OutputSink) context.Context {
	if sink == nil {
		return ctx
	}
	return context.WithValue(ctx, outputSinkKey{}, sink)
}

// OutputSinkFrom returns the sink attached to ctx, or nil when there is none.
func OutputSinkFrom(ctx context.Context) OutputSink {
	if ctx == nil {
		return nil
	}
	sink, _ := ctx.Value(outputSinkKey{}).(OutputSink)
	return sink
}
