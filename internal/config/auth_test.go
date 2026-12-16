package config

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/geekjam/ezpi/internal/pi"
)

func writeAuthFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "auth.json")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAuthResolveLiteral(t *testing.T) {
	a, err := LoadAuth(writeAuthFile(t, `{"anthropic-proxy":{"type":"api_key","key":"sk-literal-123"}}`))
	if err != nil {
		t.Fatal(err)
	}
	key, err := a.Resolve(context.Background(), "anthropic-proxy")
	if err != nil {
		t.Fatal(err)
	}
	if key != "sk-literal-123" {
		t.Fatalf("key = %q", key)
	}
}

func TestAuthResolveEnv(t *testing.T) {
	t.Setenv("EZPI_TEST_AUTH_KEY", "from-env")
	a, err := LoadAuth(writeAuthFile(t, `{"p":{"type":"api_key","key":"$EZPI_TEST_AUTH_KEY"}}`))
	if err != nil {
		t.Fatal(err)
	}
	key, err := a.Resolve(context.Background(), "p")
	if err != nil {
		t.Fatal(err)
	}
	if key != "from-env" {
		t.Fatalf("key = %q", key)
	}

	empty, _ := LoadAuth(writeAuthFile(t, `{"p":{"type":"api_key","key":"$EZPI_TEST_MISSING"}}`))
	if _, err := empty.Resolve(context.Background(), "p"); !errors.Is(err, pi.ErrNoCredentials) {
		t.Fatalf("err = %v", err)
	}
}

func TestAuthResolveCommand(t *testing.T) {
	a, err := LoadAuth(writeAuthFile(t, `{"p":{"type":"api_key","key":"!echo hello"}}`))
	if err != nil {
		t.Fatal(err)
	}
	key, err := a.Resolve(context.Background(), "p")
	if err != nil {
		t.Fatal(err)
	}
	if key != "hello" {
		t.Fatalf("key = %q", key)
	}
}

func TestAuthResolveCommandCached(t *testing.T) {
	a, err := LoadAuth(writeAuthFile(t, `{"p":{"type":"api_key","key":"!keytool"}}`))
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	a.run = func(context.Context, string) (string, error) {
		calls++
		return "secret\n", nil
	}
	for i := 0; i < 3; i++ {
		key, err := a.Resolve(context.Background(), "p")
		if err != nil {
			t.Fatal(err)
		}
		if key != "secret" {
			t.Fatalf("key = %q", key)
		}
	}
	if calls != 1 {
		t.Fatalf("key command ran %d times, want 1", calls)
	}
}

func TestAuthResolveCommandFailures(t *testing.T) {
	a, _ := LoadAuth(writeAuthFile(t, `{"p":{"type":"api_key","key":"!false"}}`))
	a.run = func(context.Context, string) (string, error) { return "", errors.New("exit status 1") }
	if _, err := a.Resolve(context.Background(), "p"); err == nil {
		t.Fatal("expected an error for a failing command")
	}

	empty, _ := LoadAuth(writeAuthFile(t, `{"p":{"type":"api_key","key":"!empty"}}`))
	empty.run = func(context.Context, string) (string, error) { return "   \n", nil }
	if _, err := empty.Resolve(context.Background(), "p"); !errors.Is(err, pi.ErrNoCredentials) {
		t.Fatalf("err = %v", err)
	}
}

func TestAuthOAuthUnsupported(t *testing.T) {
	a, err := LoadAuth(writeAuthFile(t, `{"p":{"type":"oauth","key":"ignored"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Resolve(context.Background(), "p"); !errors.Is(err, pi.ErrUnsupportedAuth) {
		t.Fatalf("err = %v", err)
	}
}

func TestAuthPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not expose Unix permission bits")
	}
	path := writeAuthFile(t, `{}`)
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	a, err := LoadAuth(path)
	if err != nil {
		t.Fatal(err)
	}
	if a.PermWarning() == "" {
		t.Fatal("expected a permission warning for 0644")
	}

	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	a, err = LoadAuth(path)
	if err != nil {
		t.Fatal(err)
	}
	if a.PermWarning() != "" {
		t.Fatalf("unexpected warning: %s", a.PermWarning())
	}
}

func TestAuthSave(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "auth.json")
	if err := os.WriteFile(path, []byte(`{"other":{"type":"api_key","key":"keep-me"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := LoadAuth(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Set("p", "new-key"); err != nil {
		t.Fatal(err)
	}
	if !a.Remove("other") {
		t.Fatal("Remove should report true")
	}
	if a.Remove("absent") {
		t.Fatal("Remove should report false")
	}
	if err := a.Save(); err != nil {
		t.Fatal(err)
	}

	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("mode = %04o", perm)
		}
	}

	backups, _ := filepath.Glob(path + ".bak-*")
	if len(backups) != 1 {
		t.Fatalf("backups = %v", backups)
	}

	reloaded, err := LoadAuth(path)
	if err != nil {
		t.Fatal(err)
	}
	cred, ok := reloaded.Credential("p")
	if !ok || cred.Type != "api_key" || cred.Key != "new-key" {
		t.Fatalf("credential = %+v ok=%v", cred, ok)
	}
	if _, ok := reloaded.Credential("other"); ok {
		t.Fatal("removed entry still present")
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "\"other\"") {
		t.Fatal("removed entry still in raw JSON")
	}
}

func TestAuthMissingFile(t *testing.T) {
	a, err := LoadAuth(filepath.Join(t.TempDir(), "auth.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Providers()) != 0 {
		t.Fatalf("providers = %v", a.Providers())
	}
	if _, err := a.Resolve(context.Background(), "p"); !errors.Is(err, pi.ErrNoCredentials) {
		t.Fatalf("err = %v", err)
	}
}
