package config

import (
	"path/filepath"
	"testing"
)

func TestStateDir(t *testing.T) {
	root := filepath.Join(t.TempDir(), "sessions")
	tests := []struct {
		name      string
		cwd       string
		sessionID string
		want      string
	}{
		{
			name:      "windows cwd",
			cwd:       `E:\MyWork\textkit`,
			sessionID: "01a2614e-be83-7291-9876-d10ca253abe0",
			want:      filepath.Join(root, "--E--MyWork-textkit--", "01a2614e-be83-7291-9876-d10ca253abe0"),
		},
		{
			name:      "unix cwd",
			cwd:       "/home/me/proj",
			sessionID: "s1",
			want:      filepath.Join(root, "--home-me-proj--", "s1"),
		},
		{
			name:      "empty cwd",
			cwd:       "",
			sessionID: "s2",
			want:      filepath.Join(root, "----", "s2"),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := StateDir(root, tt.cwd, tt.sessionID); got != tt.want {
				t.Fatalf("StateDir = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSessionStatePaths(t *testing.T) {
	root := filepath.Join(t.TempDir(), "sessions")
	cwd := `E:\MyWork\textkit`
	id := "s1"
	state := StateDir(root, cwd, id)
	tests := []struct {
		name string
		got  string
		want string
	}{
		{"context", ContextPath(root, cwd, id), filepath.Join(state, "context.json")},
		{"context backup", ContextBackupPath(root, cwd, id), filepath.Join(state, "context.bak.json")},
		{"journal", JournalPath(root, cwd, id), filepath.Join(state, "journal.jsonl")},
		{"outputs", OutputsDir(root, cwd, id), filepath.Join(state, "outputs")},
	}
	for _, tt := range tests {
		if tt.got != tt.want {
			t.Errorf("%s = %q, want %q", tt.name, tt.got, tt.want)
		}
	}
	// The state directory sits inside the project session directory, next to
	// the session JSONL file.
	if filepath.Dir(state) != SessionDirForCwd(root, cwd) {
		t.Errorf("StateDir parent = %q, want %q", filepath.Dir(state), SessionDirForCwd(root, cwd))
	}
}
