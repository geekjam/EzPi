package cli

import (
	"fmt"

	"github.com/geekjam/ezpi/internal/version"
)

// cmdVersion prints the version and, when injected at build time, the commit.
func cmdVersion(s Streams) error {
	fmt.Fprintln(s.Out, version.Version)
	if version.Commit != "" {
		fmt.Fprintf(s.Out, "commit %s\n", version.Commit)
	}
	return nil
}
