package openai

import (
	"context"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSSEReaderMultilineAndComments(t *testing.T) {
	body := ": keep-alive\n\nevent: chunk\ndata: first\ndata: second\n\ndata: third\n\n"
	reader := NewSSEReader(context.Background(), io.NopCloser(strings.NewReader(body)), 0)
	defer reader.Close()

	first, err := reader.Next()
	if err != nil {
		t.Fatalf("first: %v", err)
	}
	if first.Event != "chunk" || first.Data != "first\nsecond" {
		t.Errorf("first = %+v", first)
	}
	second, err := reader.Next()
	if err != nil {
		t.Fatalf("second: %v", err)
	}
	if second.Event != "" || second.Data != "third" {
		t.Errorf("second = %+v", second)
	}
	if _, err := reader.Next(); err != io.EOF {
		t.Errorf("final error = %v, want EOF", err)
	}
}

func TestSSEReaderIdleTimeout(t *testing.T) {
	reader := NewSSEReader(context.Background(), &blockingReadCloser{blocked: make(chan struct{})}, 50*time.Millisecond)
	defer reader.Close()

	start := time.Now()
	_, err := reader.Next()
	if err != ErrIdleTimeout {
		t.Fatalf("error = %v, want ErrIdleTimeout", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Error("idle timeout took too long")
	}
}

type blockingReadCloser struct {
	blocked chan struct{}
	once    sync.Once
}

func (b *blockingReadCloser) Read([]byte) (int, error) {
	<-b.blocked
	return 0, io.EOF
}

func (b *blockingReadCloser) Close() error {
	b.once.Do(func() { close(b.blocked) })
	return nil
}
