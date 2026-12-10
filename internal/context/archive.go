package context

import (
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// ArchiveContext writes the pre-compaction context to
// outputs/compaction-<timestamp>.json and returns the path.
func ArchiveContext(dir string, at time.Time, ctx *Context) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	data, err := ctx.Marshal()
	if err != nil {
		return "", err
	}
	base := "compaction-" + at.UTC().Format("20060102T150405.000Z")
	path := filepath.Join(dir, base+".json")
	for attempt := 1; ; attempt++ {
		if _, err := os.Stat(path); os.IsNotExist(err) {
			break
		}
		path = filepath.Join(dir, fmt.Sprintf("%s-%d.json", base, attempt))
	}
	if err := WriteFileAtomic(path, data, 0o644); err != nil {
		return "", err
	}
	return path, nil
}
