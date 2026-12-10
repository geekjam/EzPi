package cli

import "fmt"

// cmdSkills is the placeholder for skill discovery (task 006).
func cmdSkills(_ globalFlags, _ []string, _ Streams) error {
	return fmt.Errorf("%w: ezpi skills arrives with milestone M5", ErrNotImplemented)
}
