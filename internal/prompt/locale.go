package prompt

import (
	"os"
	"runtime"
	"strings"
)

// The environment block carries the OS default language so the model knows
// which language to answer in before the user says anything (the skills
// declare the same convention). Everything here is read-only and cheap: one
// Win32 call on Windows, three env lookups elsewhere, no files, no network.

// normalizeLocale turns a platform locale into BCP-47 form: "zh_CN.UTF-8"
// becomes "zh-CN", "en_US.UTF-8@euro" becomes "en-US". The charset suffix and
// any @modifier are dropped, underscores become hyphens, the language subtag is
// lowercased, a 4-letter script is title-cased and a 2-3 character region is
// uppercased. The C and POSIX locales carry no language, so they return "".
func normalizeLocale(raw string) string {
	value := strings.TrimSpace(raw)
	if i := strings.IndexAny(value, ".@"); i >= 0 {
		value = value[:i]
	}
	value = strings.ReplaceAll(value, "_", "-")
	if value == "" || value == "C" || value == "POSIX" {
		return ""
	}
	parts := strings.Split(value, "-")
	for i, part := range parts {
		switch {
		case i == 0:
			parts[i] = strings.ToLower(part)
		case len(part) == 4:
			parts[i] = strings.ToUpper(part[:1]) + strings.ToLower(part[1:])
		case len(part) == 2 || len(part) == 3:
			parts[i] = strings.ToUpper(part)
		default:
			parts[i] = strings.ToLower(part)
		}
	}
	return strings.Join(parts, "-")
}

// detectLanguage finds the OS default locale. Windows answers through the
// Win32 API; every other platform reads LC_ALL, then LC_MESSAGES, then LANG.
// A nil userLocale skips the platform call, which keeps the tests free of the
// host's real locale. The empty result means "unknown": the caller omits the
// environment line instead of printing a placeholder.
func detectLanguage(goos string, env func(string) string, userLocale func() string) string {
	if env == nil {
		env = os.Getenv
	}
	if goos == "windows" && userLocale != nil {
		if locale := normalizeLocale(userLocale()); locale != "" {
			return locale
		}
	}
	for _, key := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if locale := normalizeLocale(env(key)); locale != "" {
			return locale
		}
	}
	return ""
}

// DetectLanguage reports the OS default locale of the running process.
func DetectLanguage() string {
	return detectLanguage(runtime.GOOS, os.Getenv, platformUserLocale)
}
