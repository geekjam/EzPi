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

// terminalSize reports the size of stdout's terminal, falling back to 80x24
// when it is not one (pi.ui.size).
func terminalSize() (int, int, error) {
	width, height, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil {
		return 80, 24, err
	}
	return width, height, nil
}
