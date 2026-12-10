package pi

import "strings"

// SessionDirName encodes a working directory into pi's session directory name.
//
// The rule is byte-for-byte the one in pi's getDefaultSessionDirPath: strip a
// single leading path separator, replace every '/', '\' and ':' with '-', and
// wrap the result in "--". For example:
//
//	E:\MyWork\textkit -> --E--MyWork-textkit--
//	/home/me/proj     -> --home-me-proj--
func SessionDirName(cwd string) string {
	name := cwd
	if len(name) > 0 && (name[0] == '/' || name[0] == '\\') {
		name = name[1:]
	}
	name = strings.Map(func(r rune) rune {
		switch r {
		case '/', '\\', ':':
			return '-'
		default:
			return r
		}
	}, name)
	return "--" + name + "--"
}
