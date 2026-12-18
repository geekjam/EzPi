package config

import (
	"path/filepath"
	"testing"

	"github.com/geekjam/ezpi/internal/pi"
)

func envFrom(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

func TestAgentDir(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	cwd := filepath.Join(t.TempDir(), "work")
	ezpiEnvDir := filepath.Join(t.TempDir(), "ezpi-env-agent")
	piEnvDir := filepath.Join(t.TempDir(), "pi-env-agent")

	tests := []struct {
		name       string
		explicit   string
		env        map[string]string
		want       string
		wantSource string
	}{
		{
			name:       "flag wins",
			explicit:   filepath.Join(t.TempDir(), "custom-agent"),
			env:        map[string]string{"EZPI_AGENT_DIR": ezpiEnvDir, "PI_CODING_AGENT_DIR": piEnvDir},
			wantSource: SourceAgentDirFlag,
		},
		{
			name:       "ezpi env",
			env:        map[string]string{"EZPI_AGENT_DIR": ezpiEnvDir, "PI_CODING_AGENT_DIR": piEnvDir},
			want:       ezpiEnvDir,
			wantSource: SourceAgentDirEnv,
		},
		{
			name:       "pi env",
			env:        map[string]string{"PI_CODING_AGENT_DIR": piEnvDir},
			want:       piEnvDir,
			wantSource: SourceAgentDirPiEnv,
		},
		{
			name:       "default",
			want:       filepath.Join(home, ".ezpi"),
			wantSource: SourceAgentDirDefault,
		},
		{
			name:       "tilde",
			explicit:   "~/agent-dir",
			want:       filepath.Join(home, "agent-dir"),
			wantSource: SourceAgentDirFlag,
		},
		{
			name:       "relative to cwd",
			explicit:   filepath.Join("nested", "agent"),
			want:       filepath.Join(cwd, "nested", "agent"),
			wantSource: SourceAgentDirFlag,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want := tt.want
			if tt.name == "flag wins" {
				want = tt.explicit
			}
			got, source, err := AgentDirWithSource(AgentDirOptions{
				Explicit: tt.explicit,
				Env:      envFrom(tt.env),
				Home:     home,
				Cwd:      cwd,
			})
			if err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Fatalf("AgentDir = %q, want %q", got, want)
			}
			if source != tt.wantSource {
				t.Fatalf("AgentDir source = %q, want %q", source, tt.wantSource)
			}
		})
	}
}

func TestAgentDirNoHome(t *testing.T) {
	if _, err := AgentDir(AgentDirOptions{Env: envFrom(nil)}); err == nil {
		t.Fatal("expected an error without a home directory")
	}
}

func TestSessionDir(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	cwd := filepath.Join(t.TempDir(), "project")
	agentDir := filepath.Join(home, ".ezpi")
	envSessions := filepath.Join(t.TempDir(), "env-sessions")
	ezpiSessions := filepath.Join(t.TempDir(), "ezpi-env-sessions")
	settingsSessions := filepath.Join(t.TempDir(), "settings-sessions")

	tests := []struct {
		name       string
		explicit   string
		env        map[string]string
		settings   string
		want       string
		wantSource string
	}{
		{
			name:       "flag wins",
			explicit:   filepath.Join(t.TempDir(), "sessions-flag"),
			env:        map[string]string{"EZPI_SESSION_DIR": ezpiSessions, "PI_CODING_AGENT_SESSION_DIR": envSessions},
			settings:   settingsSessions,
			wantSource: SourceSessionDirFlag,
		},
		{
			name:       "ezpi env wins over pi env",
			env:        map[string]string{"EZPI_SESSION_DIR": ezpiSessions, "PI_CODING_AGENT_SESSION_DIR": envSessions},
			want:       ezpiSessions,
			settings:   settingsSessions,
			wantSource: SourceSessionDirEnv,
		},
		{
			name:       "pi env alias",
			env:        map[string]string{"PI_CODING_AGENT_SESSION_DIR": envSessions},
			want:       envSessions,
			settings:   settingsSessions,
			wantSource: SourceSessionDirPiEnv,
		},
		{
			name:       "env wins over settings",
			env:        map[string]string{"EZPI_SESSION_DIR": ezpiSessions},
			want:       ezpiSessions,
			settings:   settingsSessions,
			wantSource: SourceSessionDirEnv,
		},
		{
			name:       "settings relative to cwd",
			settings:   filepath.Join("var", "sessions"),
			want:       filepath.Join(cwd, "var", "sessions"),
			wantSource: SourceSessionDirSettings,
		},
		{
			name:       "agent dir fallback",
			want:       filepath.Join(agentDir, "sessions"),
			wantSource: SourceSessionDirDefault,
		},
		{
			name:       "settings tilde",
			settings:   "~/sessions",
			want:       filepath.Join(home, "sessions"),
			wantSource: SourceSessionDirSettings,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want := tt.want
			if tt.name == "flag wins" {
				want = tt.explicit
			}
			got, source, err := SessionDirWithSource(SessionDirOptions{
				Explicit:    tt.explicit,
				Env:         envFrom(tt.env),
				SettingsDir: tt.settings,
				AgentDir:    agentDir,
				Home:        home,
				Cwd:         cwd,
			})
			if err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Fatalf("SessionDir = %q, want %q", got, want)
			}
			if source != tt.wantSource {
				t.Fatalf("SessionDir source = %q, want %q", source, tt.wantSource)
			}
		})
	}
}

func TestSessionDirName(t *testing.T) {
	tests := []struct {
		name string
		cwd  string
		want string
	}{
		{"windows drive", `E:\MyWork\textkit`, "--E--MyWork-textkit--"},
		{"windows forward slashes", `E:/MyWork/textkit`, "--E--MyWork-textkit--"},
		{"unix absolute", "/home/me/proj", "--home-me-proj--"},
		{"spaces and dots", "/home/me/my project.v2", "--home-me-my project.v2--"},
		{"transfer root", "/", "----"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := pi.SessionDirName(tt.cwd); got != tt.want {
				t.Fatalf("SessionDirName(%q) = %q, want %q", tt.cwd, got, tt.want)
			}
		})
	}
}

func TestSessionDirForCwd(t *testing.T) {
	base := filepath.Join(t.TempDir(), "sessions")
	got := SessionDirForCwd(base, `E:\MyWork\textkit`)
	want := filepath.Join(base, "--E--MyWork-textkit--")
	if got != want {
		t.Fatalf("SessionDirForCwd = %q, want %q", got, want)
	}
}
