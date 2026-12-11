//go:build windows

package cli

import (
	"os"
	"runtime"
	"syscall"
	"testing"
	"unsafe"
)

var (
	procGetClipboardData = user32.NewProc("GetClipboardData")
	procGlobalSize       = kernel32.NewProc("GlobalSize")
)

// readClipboardText reads CF_UNICODETEXT back through the Win32 API. It is a
// test helper so the round trip does not depend on another process.
func readClipboardText(t *testing.T) (string, bool) {
	t.Helper()
	if ret, _, _ := procOpenClipboard.Call(0); ret == 0 {
		return "", false
	}
	defer procCloseClipboard.Call()
	handle, _, _ := procGetClipboardData.Call(cfUnicodeText)
	if handle == 0 {
		return "", false
	}
	size, _, _ := procGlobalSize.Call(handle)
	if size < 2 {
		return "", false
	}
	ptr, _, _ := procGlobalLock.Call(handle)
	if ptr == 0 {
		return "", false
	}
	defer procGlobalUnlock.Call(handle)
	units := make([]uint16, size/2)
	procRtlMoveMemory.Call(uintptr(unsafe.Pointer(&units[0])), ptr, size)
	runtime.KeepAlive(units)
	return syscall.UTF16ToString(units), true
}

func TestWriteClipboardRoundTrip(t *testing.T) {
	if os.Getenv("CI") != "" {
		t.Skip("the clipboard is not reliable in headless CI sessions")
	}
	previous, hadPrevious := readClipboardText(t)
	text := "中文🙂 mixed 123"
	if err := writeClipboard(text); err != nil {
		t.Fatalf("writeClipboard: %v", err)
	}
	got, ok := readClipboardText(t)
	if !ok {
		t.Fatal("cannot read the clipboard back")
	}
	if got != text {
		t.Errorf("clipboard = %q; want %q", got, text)
	}
	if hadPrevious {
		if err := writeClipboard(previous); err != nil {
			t.Errorf("restore clipboard: %v", err)
		}
	}
}
