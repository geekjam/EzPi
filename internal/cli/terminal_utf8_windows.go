//go:build windows

package cli

import (
	"os"
	"runtime"
)

// The console code page procedures live in the kernel32 DLL already loaded by
// clipboard_windows.go. SetConsoleOutputCP/SetConsoleCP report success with a
// non-zero return value only; there is nothing to inspect on failure.
var (
	procGetConsoleOutputCP = kernel32.NewProc("GetConsoleOutputCP")
	procSetConsoleOutputCP = kernel32.NewProc("SetConsoleOutputCP")
	procSetConsoleCP       = kernel32.NewProc("SetConsoleCP")
)

// defaultUTF8Deps wires the real Windows console and process environment.
func defaultUTF8Deps() utf8Deps {
	return utf8Deps{
		OS:         runtime.GOOS,
		IsTerminal: func() bool { return isTerminal(os.Stdout) },
		ConsoleOutputCP: func() uint32 {
			cp, _, _ := procGetConsoleOutputCP.Call()
			return uint32(cp)
		},
		SetOutputCP: func(cp uint32) { procSetConsoleOutputCP.Call(uintptr(cp)) },
		SetInputCP:  func(cp uint32) { procSetConsoleCP.Call(uintptr(cp)) },
		// A failed Setenv must not block startup.
		Setenv: func(key, value string) { _ = os.Setenv(key, value) },
	}
}
