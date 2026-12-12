package bash

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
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

	// spillDir is where the full output is written when the buffer truncates;
	// the marker in String() then names the file (FreeHand's
	// tool_output_max_chars behavior). Empty disables spilling.
	spillDir string
	spill    *os.File
	spillErr error
	spillAt  string
}

// NewOutputBuffer returns a buffer bounded to max characters. max <= 0 means
// unbounded. onChunk, when set, receives every chunk as it is written.
func NewOutputBuffer(max int, onChunk func([]byte)) *OutputBuffer {
	return NewOutputBufferWithSpill(max, "", onChunk)
}

// NewOutputBufferWithSpill behaves like NewOutputBuffer and writes the full
// output to dir when the bounded buffer has to drop the middle. The file is
// removed again when nothing was dropped, so ordinary commands leave no files.
func NewOutputBufferWithSpill(max int, dir string, onChunk func([]byte)) *OutputBuffer {
	headCap := 0
	tailCap := 0
	if max > 0 {
		headCap = max / 2
		tailCap = max - headCap
	}
	return &OutputBuffer{
		max:      max,
		headCap:  headCap,
		tailCap:  tailCap,
		onChunk:  onChunk,
		spillDir: dir,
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
	if b.max > 0 && b.spillDir != "" {
		if b.spill == nil && b.spillErr == nil && len(b.head) >= b.headCap {
			// The head is full: everything up to here is exactly b.head, and
			// every later byte can be streamed to the spill file.
			b.openSpill()
		}
		if b.spill != nil && len(p) > 0 {
			_, _ = b.spill.Write(p)
		}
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

// String returns the bounded output.
func (b *OutputBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.max <= 0 {
		return string(b.head)
	}
	b.finishSpill()
	tail := make([]byte, 0, b.tailLen)
	for i := 0; i < b.tailLen; i++ {
		tail = append(tail, b.tail[(b.tailPos+i)%b.tailCap])
	}
	if b.total <= int64(b.max) {
		return string(b.head) + string(tail)
	}
	dropped := b.total - int64(b.headCap) - int64(b.tailLen)
	if dropped < 0 {
		dropped = 0
	}
	marker := fmt.Sprintf("\n… [truncated %d chars] …\n", dropped)
	if b.spillAt != "" {
		marker = fmt.Sprintf("\n… [truncated %d chars; full output: %s] …\n", dropped, b.spillAt)
	}
	return string(b.head) + marker + string(tail)
}

// openSpill starts the full-output file and writes the head captured so far.
func (b *OutputBuffer) openSpill() {
	if err := os.MkdirAll(b.spillDir, 0o755); err != nil {
		b.spillErr = err
		return
	}
	path := filepath.Join(b.spillDir, fmt.Sprintf("bash-%d.log", time.Now().UnixNano()))
	file, err := os.Create(path)
	if err != nil {
		b.spillErr = err
		return
	}
	if _, err := file.Write(b.head); err != nil {
		file.Close()
		os.Remove(path)
		b.spillErr = err
		return
	}
	b.spill = file
	b.spillAt = path
}

// finishSpill closes the spill file. When nothing was actually dropped the
// file is removed again so ordinary commands leave no artifacts behind.
func (b *OutputBuffer) finishSpill() {
	if b.spill == nil && b.spillAt == "" {
		return
	}
	if b.spill != nil {
		b.spill.Close()
		b.spill = nil
	}
	if b.total <= int64(b.max) {
		if b.spillAt != "" {
			os.Remove(b.spillAt)
		}
		b.spillAt = ""
	}
}

// Total returns the number of bytes written.
func (b *OutputBuffer) Total() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.total
}
