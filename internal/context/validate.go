package context

import (
	"fmt"

	"github.com/cnjam/ezpi/internal/pi"
)

// Validate checks the invariants from Standards.md §7.1.
func (c *Context) Validate() error {
	if c.Version != Version {
		return fmt.Errorf("unsupported context version %d", c.Version)
	}
	seenToolCalls := map[string]bool{}
	for i, message := range c.Messages {
		switch message.Role {
		case pi.RoleUser, pi.RoleAssistant, pi.RoleToolResult:
		default:
			return fmt.Errorf("message %d: invalid role %q", i, message.Role)
		}
		if message.Role == pi.RoleAssistant {
			if len(message.Content) == 0 {
				return fmt.Errorf("message %d: assistant content is empty", i)
			}
			for _, block := range message.Content {
				if block.Type != pi.BlockToolCall {
					continue
				}
				if block.ID == "" {
					return fmt.Errorf("message %d: tool call without id", i)
				}
				if seenToolCalls[block.ID] {
					return fmt.Errorf("message %d: duplicate tool call id %q", i, block.ID)
				}
				seenToolCalls[block.ID] = true
			}
		}
		if message.Role == pi.RoleToolResult {
			if message.ToolCallID == "" {
				return fmt.Errorf("message %d: tool result without toolCallId", i)
			}
			if !seenToolCalls[message.ToolCallID] {
				return fmt.Errorf("message %d: tool result refers to unknown tool call %q", i, message.ToolCallID)
			}
		}
	}
	return nil
}
