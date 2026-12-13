package pi

// SanitizeForRequest repairs the tool-call/tool-result pairing at a provider
// request boundary. Providers reject a request whose assistant tool call has
// no matching tool result, so this is the last safety net before sending;
// context.Validate deliberately stays permissive (Standards.md §7.1).
//
// The rules mirror pi-ai's transform-messages.js:
//
//   - Assistant messages with StopReason error or aborted are dropped: they
//     are display-only history and their tool calls are not registered.
//   - Assistant messages with no content blocks are dropped: a provider can
//     end a turn without producing anything, and the empty turn carries
//     nothing to replay (context.json requires non-empty assistant content).
//   - Every assistant tool call without a matching tool result gets a
//     synthetic error result right after the results that were provided,
//     keeping the call order.
//   - Tool results whose toolCallId matches no pending call (unknown, empty,
//     or belonging to a dropped assistant) are dropped.
//
// SanitizeForRequest does not modify its input; it returns a new slice that
// reuses the original Message values.
func SanitizeForRequest(messages []Message) []Message {
	out := make([]Message, 0, len(messages))
	var pending []ContentBlock

	flush := func() {
		for _, call := range pending {
			out = append(out, NewToolResultMessage(call.ID, call.Name, "No result provided", true))
		}
		pending = pending[:0]
	}

	for _, message := range messages {
		switch message.Role {
		case RoleAssistant:
			if message.StopReason == StopReasonError || message.StopReason == StopReasonAborted {
				continue
			}
			if len(message.Content) == 0 {
				continue
			}
			flush()
			out = append(out, message)
			pending = append(pending, message.ToolCalls()...)
		case RoleToolResult:
			index := -1
			for i, call := range pending {
				if call.ID != "" && call.ID == message.ToolCallID {
					index = i
					break
				}
			}
			if index < 0 {
				continue
			}
			pending = append(pending[:index], pending[index+1:]...)
			out = append(out, message)
		default:
			// A user (or system) message closes the previous tool round.
			flush()
			out = append(out, message)
		}
	}
	flush()
	return out
}
