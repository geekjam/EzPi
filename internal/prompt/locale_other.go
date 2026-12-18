//go:build !windows

package prompt

// platformUserLocale has no non-Windows equivalent worth a syscall: POSIX
// systems publish the locale through LC_ALL / LC_MESSAGES / LANG, which
// detectLanguage reads directly.
func platformUserLocale() string { return "" }
