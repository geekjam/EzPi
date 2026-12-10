package cli

import "fmt"

// cmdMCP is the placeholder for the MCP client commands (task 006).
func cmdMCP(_ globalFlags, _ []string, _ Streams) error {
	return fmt.Errorf("%w: ezpi mcp arrives with milestone M5", ErrNotImplemented)
}
