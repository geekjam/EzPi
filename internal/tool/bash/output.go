package bash

import (
	"fmt"
	"sync"
	"unicode/utf8"
)

// OutputBuffer merges stdout and stderr into one buffer. When the output
// exceeds max characters it keeps the first and last half and inserts a
// truncation marker (Standards.md §6). Writes are safe from concurrent
// stdout/stderr copies.
type OutputBuffer struct {
	mu      sync.Mutex
	max     int
	headCap int
	tailCap int
	head    []byte
	tail    []byte
	tailPos int
	tailLen int
	total   int64
	onChunk func([]byte)
}

// NewOutputBuffer returns a buffer bounded to max characters. max <= 0 means
// unbounded. onChunk, when set, receives every chunk as it is written.
func NewOutputBuffer(max int, onChunk func([]byte)) *OutputBuffer {
	headCap := 0
	tailCap := 0
	if max > 0 {
		headCap = max / 2
		tailCap = max - headCap
	}
	return &OutputBuffer{
		max:     max,
		headCap: headCap,
		tailCap: tailCap,
		onChunk: onChunk,
	}
}

// Write implements io.Writer.
func (b *OutputBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(p)
	b.total += int64(n)
	if b.onChunk != nil && n > 0 {
		chunk := make([]byte, n)
		copy(chunk, p)
		b.onChunk(chunk)
	}
	if b.max <= 0 {
		b.head = append(b.head, p...)
		return n, nil
	}
	if len(b.head) < b.headCap && len(p) > 0 {
		take := b.headCap - len(b.head)
		if take > len(p) {
			take = len(p)
		}
		b.head = append(b.head, p[:take]...)
		p = p[take:]
	}
	for _, c := range p {
		if b.tailLen < b.tailCap {
			b.tail = append(b.tail, c)
			b.tailLen++
			continue
		}
		b.tail[b.tailPos] = c
		b.tailPos = (b.tailPos + 1) % b.tailCap
	}
	return n, nil
}

// String returns the bounded output. The head/tail split is moved to UTF-8
// rune boundaries so a multi-byte character is never cut in half (the same
// rule tool.Truncate follows).
func (b *OutputBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.max <= 0 {
		return string(b.head)
	}
	tail := make([]byte, 0, b.tailLen)
	for i := 0; i < b.tailLen; i++ {
		tail = append(tail, b.tail[(b.tailPos+i)%b.tailCap])
	}
	if b.total <= int64(b.max) {
		return string(b.head) + string(tail)
	}
	head := trimPartialTail(b.head)
	tail = trimPartialHead(tail)
	dropped := b.total - int64(len(head)) - int64(len(tail))
	if dropped < 0 {
		dropped = 0
	}
	marker := fmt.Sprintf("\n… [truncated %d chars] …\n", dropped)
	return string(head) + marker + string(tail)
}

// trimPartialTail drops a trailing incomplete UTF-8 sequence. The head is cut
// at an arbitrary byte, so the last rune may be missing its continuation
// bytes; printing it would make the whole result invalid UTF-8.
func trimPartialTail(p []byte) []byte {
	for i := len(p) - 1; i >= 0 && i >= len(p)-utf8.UTFMax; i-- {
		if !utf8.RuneStart(p[i]) {
			continue
		}
		if !utf8.FullRune(p[i:]) {
			return p[:i]
		}
		return p
	}
	return p
}

// trimPartialHead drops leading continuation bytes so the tail starts on a rune
// boundary.
func trimPartialHead(p []byte) []byte {
	for len(p) > 0 && !utf8.RuneStart(p[0]) {
		p = p[1:]
	}
	return p
}

// Total returns the number of bytes written.
func (b *OutputBuffer) Total() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.total
}
