package cli

import (
	"os"

	"golang.org/x/term"
)

// isTerminal reports whether f is attached to a terminal.
func isTerminal(f *os.File) bool {
	return term.IsTerminal(int(f.Fd()))
}

// readPassword reads a line from the terminal without echoing it.
func readPassword(f *os.File) ([]byte, error) {
	return term.ReadPassword(int(f.Fd()))
}
