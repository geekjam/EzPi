package cli

import (
	"os"
	"path/filepath"
	"testing"
)

// fakeUTF8Deps scripts a Windows console so ensureWindowsUTF8 can be tested
// without touching the host console.
type fakeUTF8Deps struct {
	deps   utf8Deps
	cp     uint32
	output []uint32
	input  []uint32
	env    map[string]string
}

func newFakeUTF8Deps(cp uint32, terminal bool) *fakeUTF8Deps {
	f := &fakeUTF8Deps{cp: cp, env: map[string]string{}}
	f.deps = utf8Deps{
		OS:              "windows",
		IsTerminal:      func() bool { return terminal },
		ConsoleOutputCP: func() uint32 { return f.cp },
		SetOutputCP: func(v uint32) {
			f.output = append(f.output, v)
			f.cp = v
		},
		SetInputCP: func(v uint32) { f.input = append(f.input, v) },
		Setenv:     func(k, v string) { f.env[k] = v },
	}
	return f
}

func TestEnsureWindowsUTF8Skips(t *testing.T) {
	cases := []struct {
		name     string
		enabled  bool
		os       string
		terminal bool
		cp       uint32
	}{
		{"disabled", false, "windows", true, 936},
		{"not windows", true, "linux", true, 936},
		{"not a terminal", true, "windows", false, 936},
		{"already utf-8", true, "windows", true, utf8ConsoleCodePage},
		{"no console", true, "windows", true, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeUTF8Deps(tc.cp, tc.terminal)
			f.deps.OS = tc.os
			if ensureWindowsUTF8(tc.enabled, f.deps) {
				t.Error("ensureWindowsUTF8 = true, want false")
			}
			if len(f.output) != 0 || len(f.input) != 0 || len(f.env) != 0 {
				t.Errorf("side effects = %v %v %v", f.output, f.input, f.env)
			}
		})
	}
}

func TestEnsureWindowsUTF8MissingDeps(t *testing.T) {
	f := newFakeUTF8Deps(936, true)
	deps := f.deps
	deps.IsTerminal = nil
	if ensureWindowsUTF8(true, deps) {
		t.Error("nil IsTerminal should skip")
	}
	deps = f.deps
	deps.ConsoleOutputCP = nil
	if ensureWindowsUTF8(true, deps) {
		t.Error("nil ConsoleOutputCP should skip")
	}
}

func TestEnsureWindowsUTF8Switches(t *testing.T) {
	f := newFakeUTF8Deps(936, true)
	f.env[envPythonUTF8] = "0"
	f.env[envPythonIOEncoding] = "cp936"
	if !ensureWindowsUTF8(true, f.deps) {
		t.Fatal("ensureWindowsUTF8 = false, want true")
	}
	if len(f.output) != 1 || f.output[0] != utf8ConsoleCodePage {
		t.Errorf("output code page = %v", f.output)
	}
	if len(f.input) != 1 || f.input[0] != utf8ConsoleCodePage {
		t.Errorf("input code page = %v", f.input)
	}
	if f.env[envPythonUTF8] != "1" || f.env[envPythonIOEncoding] != "utf-8" {
		t.Errorf("env = %v", f.env)
	}
	// The switch is idempotent: the console now reads 65001.
	if ensureWindowsUTF8(true, f.deps) {
		t.Error("second call = true, want false")
	}
	if len(f.output) != 1 || len(f.input) != 1 {
		t.Errorf("second call wrote again: %v %v", f.output, f.input)
	}
}

func TestWindowsUTF8Enabled(t *testing.T) {
	dir := t.TempDir()
	if !windowsUTF8Enabled(dir) {
		t.Error("missing ezpi.json should leave the hook enabled")
	}
	path := filepath.Join(dir, "ezpi.json")
	if err := os.WriteFile(path, []byte(`{"windows_utf8": false}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if windowsUTF8Enabled(dir) {
		t.Error("windows_utf8: false should disable the hook")
	}
	if err := os.WriteFile(path, []byte(`{"windows_utf8":`), 0o644); err != nil {
		t.Fatal(err)
	}
	if windowsUTF8Enabled(dir) {
		t.Error("corrupt ezpi.json should disable the hook")
	}
}
