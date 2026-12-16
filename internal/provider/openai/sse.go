// Package openai implements the openai-responses and openai-completions
// adapters and the SSE reader shared with the anthropic adapter.
package openai

import (
	"bufio"
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/geekjam/ezpi/internal/provider"
)

// ErrIdleTimeout reports a stream that produced no SSE bytes within the idle
// window (settings.httpIdleTimeoutMs, relaxed 4x after a keep-alive comment).
var ErrIdleTimeout = errors.New("provider: SSE idle timeout")

// SSEEvent is one dispatched server-sent event. Data lines are joined with
// newlines, matching the EventSource spec.
type SSEEvent struct {
	Event string
	Data  string
}

// SSEReader reads text/event-stream responses. It is cancellable through the
// context passed to NewSSEReader and enforces an idle timeout by closing the
// underlying body.
type SSEReader struct {
	ctx       context.Context
	rc        io.ReadCloser
	br        *bufio.Reader
	idle      time.Duration
	timedOut  atomic.Bool
	timer     *time.Timer
	done      chan struct{}
	closeOnce sync.Once
	closeErr  error
}

// NewSSEReader wraps body. An idle timeout <= 0 disables the idle watchdog.
func NewSSEReader(ctx context.Context, body io.ReadCloser, idle time.Duration) *SSEReader {
	r := &SSEReader{
		ctx:  ctx,
		rc:   body,
		br:   bufio.NewReaderSize(body, 64*1024),
		idle: idle,
		done: make(chan struct{}),
	}
	if idle > 0 {
		r.timer = time.AfterFunc(idle, r.onIdle)
	}
	go func() {
		select {
		case <-ctx.Done():
			_ = r.Close()
		case <-r.done:
		}
	}()
	return r
}

func (r *SSEReader) onIdle() {
	r.timedOut.Store(true)
	_ = r.rc.Close()
}

// Next returns the next dispatched event, io.EOF at the end of the stream, or
// ErrIdleTimeout when the idle watchdog fired.
func (r *SSEReader) Next() (SSEEvent, error) {
	var event SSEEvent
	var data []string
	wait := r.idle
	arm := func() {
		if r.timer != nil {
			r.timer.Reset(wait)
		}
	}
	for {
		arm()
		line, err := r.br.ReadString('\n')
		if line != "" {
			line = strings.TrimRight(line, "\r\n")
			switch {
			case line == "":
				if event.Event != "" || len(data) > 0 {
					event.Data = strings.Join(data, "\n")
					return event, nil
				}
			case strings.HasPrefix(line, ":"):
				// Comment / keep-alive: relax the idle window.
				wait = 4 * r.idle
			default:
				field, value, hasValue := strings.Cut(line, ":")
				if !hasValue {
					value = ""
				} else {
					value = strings.TrimPrefix(value, " ")
				}
				switch field {
				case "event":
					event.Event = value
					wait = r.idle
				case "data":
					data = append(data, value)
					wait = r.idle
				}
			}
		}
		if err != nil {
			if r.timedOut.Load() {
				return SSEEvent{}, ErrIdleTimeout
			}
			if errors.Is(err, io.EOF) {
				if event.Event != "" || len(data) > 0 {
					event.Data = strings.Join(data, "\n")
					return event, nil
				}
			}
			if r.ctx.Err() != nil {
				return SSEEvent{}, r.ctx.Err()
			}
			return SSEEvent{}, err
		}
	}
}

// Close stops the watchdog and closes the underlying body.
func (r *SSEReader) Close() error {
	r.closeOnce.Do(func() {
		if r.timer != nil {
			r.timer.Stop()
		}
		close(r.done)
		r.closeErr = r.rc.Close()
	})
	return r.closeErr
}

// streamBase is the shared plumbing for adapters that parse SSE into a
// provider event channel.
type streamBase struct {
	ctx       context.Context
	events    chan provider.Event
	reader    *SSEReader
	body      io.ReadCloser
	closeOnce sync.Once
}

func newStreamBase(ctx context.Context, body io.ReadCloser, idle time.Duration) *streamBase {
	return &streamBase{
		ctx:    ctx,
		events: make(chan provider.Event, 32),
		reader: NewSSEReader(ctx, body, idle),
		body:   body,
	}
}

func (s *streamBase) Events() <-chan provider.Event { return s.events }

func (s *streamBase) Close() error {
	s.closeOnce.Do(func() {
		_ = s.reader.Close()
		_ = s.body.Close()
	})
	return nil
}

func (s *streamBase) emit(event provider.Event) bool {
	select {
	case s.events <- event:
		return true
	case <-s.ctx.Done():
		return false
	}
}
