package pi

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestProbeCompat(t *testing.T) {
	agentDir := t.TempDir()
	if compat := ProbeCompat(agentDir, nil); !compat.Empty() {
		t.Fatalf("empty agent dir = %+v", compat)
	}
	if err := os.MkdirAll(filepath.Join(agentDir, "extensions", "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"tools.ts", ".hidden", "nested"} {
		path := filepath.Join(agentDir, "extensions", name)
		if name == "nested" {
			continue
		}
		if err := os.WriteFile(path, []byte("// ext"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	compat := ProbeCompat(agentDir, []string{"npm:@acme/pi-tools", "git:github.com/acme/z"})
	if !reflect.DeepEqual(compat.Extensions, []string{"nested", "tools.ts"}) {
		t.Errorf("extensions = %v", compat.Extensions)
	}
	if !reflect.DeepEqual(compat.Packages, []string{"git:github.com/acme/z", "npm:@acme/pi-tools"}) {
		t.Errorf("packages = %v", compat.Packages)
	}
	if compat.Empty() {
		t.Error("compat should not be empty")
	}
}
