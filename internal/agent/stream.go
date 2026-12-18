package agent

import (
	"sync"
	"time"
	"unicode/utf8"
)

// toolStream coalesces a running tool's output into EventToolOutput events.
//
// The tool delivers raw chunks from its own goroutines (bash writes them from
// os/exec's pipe copy goroutines while holding OutputBuffer's lock), so Push
// only appends to a bounded buffer and returns. A single goroutine owns the
// emit side: it flushes when 4 KiB have accumulated or 100 ms have passed,
// whichever comes first, and it is the only caller of emit. Close waits for
// that goroutine, so no tool_output can follow the tool_end the agent emits
// right after.
//
// The preview is bounded: when the buffer outgrows toolStreamCap the oldest
// bytes are dropped, keeping the tail — the same shape the TUI shows. The
// authoritative result still travels in EventToolEnd (Standards.md §6 "流式").
type toolStream struct {
	name string
	emit func(delta string)

	wake chan struct{}
	stop chan struct{}
	done chan struct{}
	once sync.Once

	mu      sync.Mutex
	pending []byte
	closed  bool
}

const (
	// toolStreamInterval is the longest a chunk waits before it is reported.
	toolStreamInterval = 100 * time.Millisecond
	// toolStreamChunkSize is the amount of buffered output that flushes early.
	toolStreamChunkSize = 4 << 10
	// toolStreamCap bounds the pending buffer; only its tail is kept.
	toolStreamCap = 64 << 10
)

// newToolStream starts the coalescing goroutine for one tool call.
func newToolStream(name string, emit func(delta string)) *toolStream {
	s := &toolStream{
		name: name,
		emit: emit,
		wake: make(chan struct{}, 1),
		stop: make(chan struct{}),
		done: make(chan struct{}),
	}
	go s.loop()
	return s
}

// Push buffers one raw chunk. It never blocks and never emits: the pipe copy
// goroutine that calls it holds a lock the rest of the tool needs.
func (s *toolStream) Push(chunk []byte) {
	if len(chunk) == 0 {
		return
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.pending = append(s.pending, chunk...)
	if over := len(s.pending) - toolStreamCap; over > 0 {
		// Keep the tail; move the cut to a rune boundary so the preview never
		// starts mid-character.
		for over < len(s.pending) && !utf8.RuneStart(s.pending[over]) {
			over++
		}
		s.pending = append(s.pending[:0], s.pending[over:]...)
	}
	full := len(s.pending) >= toolStreamChunkSize
	s.mu.Unlock()
	if full {
		select {
		case s.wake <- struct{}{}:
		default:
		}
	}
}

// Close flushes what is buffered, stops the goroutine, and returns once no
// further emit can happen. It is safe to call more than once. Chunks pushed
// after Close are dropped, which is what keeps a late write from an abandoned
// pipe (cmd.WaitDelay) out of the next tool call.
func (s *toolStream) Close() {
	s.once.Do(func() {
		s.mu.Lock()
		s.closed = true
		s.mu.Unlock()
		close(s.stop)
	})
	<-s.done
}

// loop is the only emitter: it owns the event order.
func (s *toolStream) loop() {
	defer close(s.done)
	ticker := time.NewTicker(toolStreamInterval)
	defer ticker.Stop()
	for {
		select {
		case <-s.stop:
			// Drain everything still buffered; each delta stays within
			// toolStreamChunkSize like any other.
			for {
				delta, ok := s.take(false)
				if !ok {
					return
				}
				s.emit(delta)
			}
		case <-ticker.C:
			s.flushOnce(false)
		case <-s.wake:
			s.flushOnce(true)
		}
	}
}

// flushOnce emits one chunk when the buffer qualifies and re-signals when more
// than one chunk is still waiting, so a large burst drains at chunk size.
func (s *toolStream) flushOnce(needFull bool) {
	delta, ok := s.take(needFull)
	if !ok {
		return
	}
	s.emit(delta)
	if s.buffered() >= toolStreamChunkSize {
		select {
		case s.wake <- struct{}{}:
		default:
		}
	}
}

// buffered reports how many bytes are waiting to be emitted.
func (s *toolStream) buffered() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.pending)
}

// take removes the next slice to report. With needFull it waits for a full
// toolStreamChunkSize buffer (the wake fast path); otherwise whatever is
// buffered goes out (the 100 ms tick and Close). Every delta is capped at
// toolStreamChunkSize, and a trailing incomplete rune is left behind for the
// next flush.
func (s *toolStream) take(needFull bool) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := len(s.pending)
	if n == 0 {
		return "", false
	}
	if needFull && n < toolStreamChunkSize {
		return "", false
	}
	limit := n
	if limit > toolStreamChunkSize {
		limit = toolStreamChunkSize
	}
	cut := utf8Prefix(s.pending[:limit])
	if cut == 0 {
		return "", false
	}
	delta := string(s.pending[:cut])
	s.pending = append(s.pending[:0], s.pending[cut:]...)
	return delta, true
}

// utf8Prefix returns the longest prefix of p that does not end inside a
// multi-byte rune, so every emitted delta is valid UTF-8 on its own. A rune
// split across two chunks is completed by the next one. Bytes that are not
// valid UTF-8 at all are passed through: the render layer sanitizes them.
func utf8Prefix(p []byte) int {
	n := len(p)
	for i := n - 1; i >= 0 && i >= n-utf8.UTFMax; i-- {
		if !utf8.RuneStart(p[i]) {
			continue
		}
		if utf8.FullRune(p[i:]) {
			return n
		}
		return i
	}
	return n
}
