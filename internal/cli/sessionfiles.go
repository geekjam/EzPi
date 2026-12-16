package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/geekjam/ezpi/internal/pi"
)

// sessionRecord is one session file discovered under the session root.
type sessionRecord struct {
	Path         string
	Header       pi.SessionHeader
	ModTime      time.Time
	Messages     int
	FirstMessage string
	Name         string
}

// resolveSessionTarget returns the session file selected by -c/--resume/--fork,
// or "" when a new session should be created.
func resolveSessionTarget(root, cwd string, flags runFlags) (string, error) {
	if flags.Resume != "" {
		return findSessionRef(root, flags.Resume)
	}
	if flags.Continue || flags.ResumeSet || flags.Fork {
		return latestSessionForCwd(root, cwd)
	}
	return "", nil
}

// latestSessionForCwd finds the most recently modified session for cwd.
func latestSessionForCwd(root, cwd string) (string, error) {
	dir := filepath.Join(root, pi.SessionDirName(cwd))
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("%w: no session found for %s", ErrUsage, cwd)
		}
		return "", err
	}
	var newest string
	var newestTime time.Time
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".jsonl") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if newest == "" || info.ModTime().After(newestTime) {
			newest = filepath.Join(dir, entry.Name())
			newestTime = info.ModTime()
		}
	}
	if newest == "" {
		return "", fmt.Errorf("%w: no session found for %s", ErrUsage, cwd)
	}
	return newest, nil
}

// findSessionRef resolves a session by file path, full id, or id prefix. The
// search covers every project directory under the session root.
func findSessionRef(root, ref string) (string, error) {
	if info, err := os.Stat(ref); err == nil && !info.IsDir() {
		path, err := filepath.Abs(ref)
		if err != nil {
			return "", err
		}
		return path, nil
	}
	records, err := listSessions(root)
	if err != nil {
		return "", err
	}
	var matches []sessionRecord
	for _, record := range records {
		base := filepath.Base(record.Path)
		idPart := base
		if underscore := strings.Index(base, "_"); underscore >= 0 {
			idPart = base[underscore+1:]
		}
		idPart = strings.TrimSuffix(idPart, ".jsonl")
		if record.Header.ID == ref || strings.HasPrefix(record.Header.ID, ref) ||
			strings.HasPrefix(idPart, ref) || strings.Contains(base, ref) {
			matches = append(matches, record)
		}
	}
	switch len(matches) {
	case 0:
		return "", fmt.Errorf("%w: session %q not found under %s", ErrUsage, ref, root)
	case 1:
		return matches[0].Path, nil
	default:
		var names []string
		for _, match := range matches {
			names = append(names, match.Header.ID)
		}
		sort.Strings(names)
		return "", fmt.Errorf("%w: session %q is ambiguous (matches %s)", ErrUsage, ref, strings.Join(names, ", "))
	}
}

// listSessions returns every session under root, newest first.
func listSessions(root string) ([]sessionRecord, error) {
	dirs, err := os.ReadDir(root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var records []sessionRecord
	for _, dir := range dirs {
		if !dir.IsDir() || !strings.HasPrefix(dir.Name(), "--") {
			continue
		}
		files, err := os.ReadDir(filepath.Join(root, dir.Name()))
		if err != nil {
			continue
		}
		for _, file := range files {
			if file.IsDir() || !strings.HasSuffix(file.Name(), ".jsonl") {
				continue
			}
			path := filepath.Join(root, dir.Name(), file.Name())
			info, err := file.Info()
			if err != nil {
				continue
			}
			session, err := pi.ReadSession(path)
			if err != nil {
				continue
			}
			record := sessionRecord{Path: path, Header: session.Header(), ModTime: info.ModTime()}
			for _, entry := range session.Entries() {
				switch {
				case entry.Type == pi.EntryTypeMessage && entry.Message != nil:
					record.Messages++
					if record.FirstMessage == "" && entry.Message.Role == pi.RoleUser {
						record.FirstMessage = entry.Message.TextContent()
					}
				case entry.Type == pi.EntryTypeSessionInfo && entry.Name != "":
					record.Name = entry.Name
				}
			}
			records = append(records, record)
		}
	}
	sort.Slice(records, func(i, j int) bool {
		if records[i].ModTime.Equal(records[j].ModTime) {
			return records[i].Path > records[j].Path
		}
		return records[i].ModTime.After(records[j].ModTime)
	})
	return records, nil
}
