//go:build windows

package prompt

import (
	"syscall"
	"unsafe"
)

// localeNameMaxLength mirrors LOCALE_NAME_MAX_LENGTH from winnls.h.
const localeNameMaxLength = 85

// GetUserDefaultLocaleName lives in kernel32; the syscall package is enough,
// so no x/sys dependency is added (same approach as the clipboard code).
var (
	kernel32                     = syscall.NewLazyDLL("kernel32.dll")
	procGetUserDefaultLocaleName = kernel32.NewProc("GetUserDefaultLocaleName")
)

// platformUserLocale returns the user's default locale, for example "zh-CN".
// A zero return value means the call failed, which callers treat as unknown.
func platformUserLocale() string {
	buf := make([]uint16, localeNameMaxLength)
	written, _, _ := procGetUserDefaultLocaleName.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if written == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf)
}
