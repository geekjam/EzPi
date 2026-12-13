package config

import (
	"path/filepath"
)

// Per-session state lives next to the session JSONL file, inside the same
// --<path>-- project directory (README.md §5.6). Keeping it there means one
// directory holds everything about a session and `sessions rm` can clean up
// both halves.
//
//	<session-dir>/--<path>--/
//	├── <timestamp>_<session-id>.jsonl
//	└── <session-id>/
//	    ├── context.json
//	    ├── context.bak.json
//	    ├── journal.jsonl
//	    └── outputs/

// StateDir returns the state directory of one session:
// <session-dir>/<--cwd-->-<session-id>.
func StateDir(sessionDir, cwd, sessionID string) string {
	return filepath.Join(SessionDirForCwd(sessionDir, cwd), sessionID)
}

// ContextPath returns the framework-owned context file of a session.
func ContextPath(sessionDir, cwd, sessionID string) string {
	return filepath.Join(StateDir(sessionDir, cwd, sessionID), "context.json")
}

// MemoryDir returns where curated memory pages of a session are written
// (README.md §6.4).
func MemoryDir(sessionDir, cwd, sessionID string) string {
	return filepath.Join(StateDir(sessionDir, cwd, sessionID), "memory")
}

// ContextBackupPath returns the last known-good context file of a session.
func ContextBackupPath(sessionDir, cwd, sessionID string) string {
	return filepath.Join(StateDir(sessionDir, cwd, sessionID), "context.bak.json")
}

// JournalPath returns the model-call journal of a session.
func JournalPath(sessionDir, cwd, sessionID string) string {
	return filepath.Join(StateDir(sessionDir, cwd, sessionID), "journal.jsonl")
}

// OutputsDir returns where detached command logs and pre-curation context
// archives of a session are written.
func OutputsDir(sessionDir, cwd, sessionID string) string {
	return filepath.Join(StateDir(sessionDir, cwd, sessionID), "outputs")
}
