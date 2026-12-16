package context

import (
	"fmt"

	"github.com/geekjam/ezpi/internal/pi"
)

// Validate checks the structural invariants from Standards.md §7.1. Tool call
// ids are not required to be unique or even present: a proxy can derive the id
// from the call's content hash and hand out the same id twice, and providers
// accept the replay. Normalizing, de-duplicating and synthesizing ids is the
// request boundary's job (pi.SanitizeForRequest), so loading a context that
// already contains such ids must not fail (task 031).
func (c *Context) Validate() error {
	if c.Version != Version {
		return fmt.Errorf("unsupported context version %d", c.Version)
	}
	// seenToolCalls is a set of every id issued so far: a tool result must
	// point back to one of them, but an id may repeat and may be empty (an
	// empty result then pairs with an empty call).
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
				if block.Type == pi.BlockToolCall {
					seenToolCalls[block.ID] = true
				}
			}
		}
		if message.Role == pi.RoleToolResult && !seenToolCalls[message.ToolCallID] {
			return fmt.Errorf("message %d: tool result refers to unknown tool call %q", i, message.ToolCallID)
		}
	}
	return nil
}
