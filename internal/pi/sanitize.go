package pi

import (
	"strings"
	"time"
)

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

// sessionFileTimeLayout is the UTC timestamp written into session file names.
// pi uses an ISO 8601 timestamp with the colons replaced by dashes, e.g.
// 2026-12-11T00-43-12.345Z.
const sessionFileTimeLayout = "2006-01-02T15-04-05.000Z"

// SessionFileName returns the pi session file name for a timestamp and id:
// <ISO8601 with dashes>_<session-id>.jsonl (Standards.md §4.1).
func SessionFileName(now time.Time, sessionID string) string {
	return now.UTC().Format(sessionFileTimeLayout) + "_" + sessionID + ".jsonl"
}
