//go:build !windows

package cli

import "runtime"

// defaultUTF8Deps leaves the console hooks empty: ensureWindowsUTF8 returns on
// the OS check before calling any of them.
func defaultUTF8Deps() utf8Deps {
	return utf8Deps{OS: runtime.GOOS}
}
