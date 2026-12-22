package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestClipboardUTF16(t *testing.T) {
	tests := []struct {
		name string
		text string
		want []uint16
	}{
		{
			name: "ascii",
			text: "abc",
			want: []uint16{97, 98, 99, 0},
		},
		{
			name: "cjk",
			text: "中文",
			want: []uint16{20013, 25991, 0},
		},
		{
			name: "emoji needs a surrogate pair",
			text: "🙂",
			want: []uint16{55357, 56898, 0},
		},
		{
			name: "empty still terminates",
			text: "",
			want: []uint16{0},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := clipboardUTF16(tt.text)
			if len(got) != len(tt.want) {
				t.Fatalf("clipboardUTF16(%q) = %v; want %v", tt.text, got, tt.want)
			}
			for i := range tt.want {
				if got[i] != tt.want[i] {
					t.Fatalf("clipboardUTF16(%q) = %v; want %v", tt.text, got, tt.want)
				}
			}
		})
	}
}

func TestWriteClipboardImageFile(t *testing.T) {
	path, err := writeClipboardImageFile([]byte("png-bytes"))
	if err != nil {
		t.Fatalf("writeClipboardImageFile: %v", err)
	}
	defer os.Remove(path)
	if !strings.HasPrefix(filepath.Base(path), "ezpi-clipboard-") || !strings.HasSuffix(path, ".png") {
		t.Errorf("path = %q", path)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "png-bytes" {
		t.Errorf("content = %q, %v", data, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", info.Mode().Perm())
	}
}
