package pi

import (
	"strings"
	"testing"
	"time"
)

func TestSessionDirName(t *testing.T) {
	tests := []struct {
		name string
		cwd  string
		want string
	}{
		{"windows drive", `E:\MyWork\textkit`, `--E--MyWork-textkit--`},
		{"windows drive slash", `C:/Users/me/proj`, `--C--Users-me-proj--`},
		{"unix absolute", `/home/me/proj`, `--home-me-proj--`},
		{"leading backslash", `\temp\proj`, `--temp-proj--`},
		{"spaces and dots", `/home/me/my project.v2`, `--home-me-my project.v2--`},
		{"relative", `work/dir`, `--work-dir--`},
		{"empty", ``, `----`},
		{"only separator", `/`, `----`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := SessionDirName(test.cwd); got != test.want {
				t.Errorf("SessionDirName(%q) = %q, want %q", test.cwd, got, test.want)
			}
		})
	}
}

func TestSessionFileName(t *testing.T) {
	now := time.Date(2026, 12, 11, 0, 43, 12, 345_000_000, time.UTC)
	const id = "0192f3a1-7c2e-7b3d-9a10-1234567890ab"
	got := SessionFileName(now, id)
	want := "2026-12-11T00-43-12.345Z_" + id + ".jsonl"
	if got != want {
		t.Fatalf("SessionFileName = %q, want %q", got, want)
	}
	if strings.ContainsAny(got, ":") {
		t.Errorf("file name contains a colon: %q", got)
	}
	if !strings.HasSuffix(got, ".jsonl") {
		t.Errorf("file name does not end in .jsonl: %q", got)
	}
}
