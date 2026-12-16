package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/geekjam/ezpi/internal/config"
)

func TestMaskCredential(t *testing.T) {
	tests := []struct {
		name       string
		cred       config.Credential
		wantSource string
		wantMasked string
	}{
		{"literal", config.Credential{Type: "api_key", Key: "sk-1234567890"}, "literal", "sk-1…7890"},
		{"short literal", config.Credential{Type: "api_key", Key: "abc"}, "literal", "***"},
		{"env", config.Credential{Type: "api_key", Key: "$ANTHROPIC_API_KEY"}, "env", "$ANTHROPIC_API_KEY"},
		{"command", config.Credential{Type: "api_key", Key: "!gh auth token"}, "command", "!gh auth token"},
		{"empty", config.Credential{Type: "api_key"}, "empty", "***"},
		{"oauth", config.Credential{Type: "oauth"}, "oauth", "(unsupported)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			source, masked := maskCredential(tt.cred)
			if source != tt.wantSource || masked != tt.wantMasked {
				t.Fatalf("= %q %q, want %q %q", source, masked, tt.wantSource, tt.wantMasked)
			}
		})
	}
}

func TestAuthSetListRemove(t *testing.T) {
	dir := t.TempDir()
	const key = "sk-abcdefghijklmnop"

	err, out, _ := runCommand(t, []string{"auth", "set", "anthropic-proxy", "--agent-dir", dir}, strings.NewReader(key+"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), key) {
		t.Fatalf("set output leaked the key: %q", out.String())
	}
	if !strings.Contains(out.String(), "saved api key") {
		t.Fatalf("output = %q", out.String())
	}

	authPath := filepath.Join(dir, "auth.json")
	data, err := os.ReadFile(authPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), key) {
		t.Fatal("auth.json does not contain the key")
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(authPath)
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("mode = %04o", perm)
		}
	}

	err, out, _ = runCommand(t, []string{"auth", "list", "--agent-dir", dir}, nil)
	if err != nil {
		t.Fatal(err)
	}
	list := out.String()
	if strings.Contains(list, key) {
		t.Fatalf("list output leaked the key: %q", list)
	}
	if !strings.Contains(list, "sk-a…mnop") {
		t.Fatalf("list output = %q", list)
	}

	err, out, _ = runCommand(t, []string{"auth", "remove", "anthropic-proxy", "--agent-dir", dir}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "removed credential") {
		t.Fatalf("output = %q", out.String())
	}
	err, out, _ = runCommand(t, []string{"auth", "list", "--agent-dir", dir}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "no credentials") {
		t.Fatalf("output = %q", out.String())
	}
}

func TestAuthSetNoInput(t *testing.T) {
	dir := t.TempDir()
	err, _, _ := runCommand(t, []string{"auth", "set", "p", "--agent-dir", dir}, strings.NewReader(""))
	if err == nil {
		t.Fatal("expected an error for an empty key")
	}
}

func TestAuthRemoveMissing(t *testing.T) {
	dir := t.TempDir()
	err, _, _ := runCommand(t, []string{"auth", "remove", "absent", "--agent-dir", dir}, nil)
	if err == nil || !strings.Contains(err.Error(), "no credential") {
		t.Fatalf("err = %v", err)
	}
}

func TestAuthListOAuthWarning(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "auth.json"), []byte(`{"radius":{"type":"oauth"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	err, out, _ := runCommand(t, []string{"auth", "list", "--agent-dir", dir}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "(unsupported)") {
		t.Fatalf("output = %q", out.String())
	}
}
