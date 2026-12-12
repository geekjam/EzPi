package bash

import (
	"os"
	"strings"
	"testing"
)

func TestOutputBufferSpillsFullOutputWhenTruncated(t *testing.T) {
	dir := t.TempDir()
	buffer := NewOutputBufferWithSpill(20, dir, nil)
	full := strings.Repeat("a", 100) + "MIDDLE" + strings.Repeat("z", 100)
	if _, err := buffer.Write([]byte(full)); err != nil {
		t.Fatal(err)
	}
	text := buffer.String()
	if !strings.Contains(text, "[truncated") || !strings.Contains(text, "full output: ") {
		t.Fatalf("text = %q", text)
	}
	path := ""
	if i := strings.Index(text, "full output: "); i >= 0 {
		rest := text[i+len("full output: "):]
		if j := strings.Index(rest, "]"); j >= 0 {
			path = rest[:j]
		}
	}
	if path == "" {
		t.Fatalf("no spill path in %q", text)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read spill: %v", err)
	}
	if string(data) != full {
		t.Errorf("spill has %d bytes, want the full %d", len(data), len(full))
	}
}

func TestOutputBufferRemovesSpillWhenNothingDropped(t *testing.T) {
	dir := t.TempDir()
	buffer := NewOutputBufferWithSpill(100, dir, nil)
	if _, err := buffer.Write([]byte(strings.Repeat("a", 60))); err != nil {
		t.Fatal(err)
	}
	text := buffer.String()
	if strings.Contains(text, "full output") {
		t.Fatalf("unexpected spill marker: %q", text)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("left %d spill files behind", len(entries))
	}
}
