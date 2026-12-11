//go:build windows

package cli

import (
	"fmt"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

// Windows clipboard formats and flags.
const (
	cfUnicodeText = 13
	gmemMoveable  = 0x0002

	clipboardRetries = 10
	clipboardDelay   = 10 * time.Millisecond
)

var (
	user32               = syscall.NewLazyDLL("user32.dll")
	kernel32             = syscall.NewLazyDLL("kernel32.dll")
	procOpenClipboard    = user32.NewProc("OpenClipboard")
	procCloseClipboard   = user32.NewProc("CloseClipboard")
	procEmptyClipboard   = user32.NewProc("EmptyClipboard")
	procSetClipboardData = user32.NewProc("SetClipboardData")
	procGlobalAlloc      = kernel32.NewProc("GlobalAlloc")
	procGlobalFree       = kernel32.NewProc("GlobalFree")
	procGlobalLock       = kernel32.NewProc("GlobalLock")
	procGlobalUnlock     = kernel32.NewProc("GlobalUnlock")
	procRtlMoveMemory    = kernel32.NewProc("RtlMoveMemory")
)

// writeClipboard stores text as CF_UNICODETEXT through the Win32 clipboard.
// clip.exe and PowerShell stdin decode piped bytes with the console code page,
// which mangles non-ASCII UTF-8 (CJK, emoji); the native API does not.
func writeClipboard(text string) error {
	units := clipboardUTF16(text)
	size := uintptr(len(units) * 2)
	handle, _, callErr := procGlobalAlloc.Call(gmemMoveable, size)
	if handle == 0 {
		return fmt.Errorf("clipboard: GlobalAlloc: %w", callErr)
	}
	ptr, _, callErr := procGlobalLock.Call(handle)
	if ptr == 0 {
		procGlobalFree.Call(handle)
		return fmt.Errorf("clipboard: GlobalLock: %w", callErr)
	}
	procRtlMoveMemory.Call(ptr, uintptr(unsafe.Pointer(&units[0])), size)
	runtime.KeepAlive(units)
	procGlobalUnlock.Call(handle)

	if err := openClipboard(); err != nil {
		procGlobalFree.Call(handle)
		return err
	}
	defer procCloseClipboard.Call()

	if ret, _, callErr := procEmptyClipboard.Call(); ret == 0 {
		procGlobalFree.Call(handle)
		return fmt.Errorf("clipboard: EmptyClipboard: %w", callErr)
	}
	if ret, _, callErr := procSetClipboardData.Call(cfUnicodeText, handle); ret == 0 {
		procGlobalFree.Call(handle)
		return fmt.Errorf("clipboard: SetClipboardData: %w", callErr)
	}
	// The system owns the memory after a successful SetClipboardData.
	return nil
}

// openClipboard retries because another process may hold the clipboard
// briefly (a browser or terminal finishing its own copy).
func openClipboard() error {
	var lastErr error
	for attempt := 0; attempt < clipboardRetries; attempt++ {
		if ret, _, callErr := procOpenClipboard.Call(0); ret != 0 {
			return nil
		} else {
			lastErr = callErr
		}
		time.Sleep(clipboardDelay)
	}
	return fmt.Errorf("clipboard: OpenClipboard: %w", lastErr)
}
