package tool

import (
	"context"
	"testing"
)

func TestOutputSinkFromContext(t *testing.T) {
	if sink := OutputSinkFrom(context.Background()); sink != nil {
		t.Fatalf("sink on a bare context = %v; want nil", sink)
	}
	if sink := OutputSinkFrom(nil); sink != nil { //nolint:staticcheck // nil context is part of the contract
		t.Fatalf("sink on a nil context = %v; want nil", sink)
	}
	var got []byte
	ctx := WithOutputSink(context.Background(), func(chunk []byte) { got = append(got, chunk...) })
	sink := OutputSinkFrom(ctx)
	if sink == nil {
		t.Fatal("sink missing from ctx")
	}
	sink([]byte("hi"))
	if string(got) != "hi" {
		t.Fatalf("sink received %q; want %q", got, "hi")
	}
	// A nil sink leaves the context untouched.
	ctx = WithOutputSink(context.Background(), nil)
	if sink := OutputSinkFrom(ctx); sink != nil {
		t.Fatalf("nil sink stored: %v", sink)
	}
}
