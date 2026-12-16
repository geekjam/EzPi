package pi

import (
	"fmt"
	"strings"
)

// maxToolCallIDLength is the longest tool call id a provider accepts: the
// Anthropic limit, also used by pi's normalizeToolCallId. Longer ids are
// truncated; an id the provider rejects would fail the whole request.
const maxToolCallIDLength = 64

// SanitizeForRequest repairs the tool-call/tool-result pairing and the tool
// call ids at a provider request boundary. Providers reject a request whose
// assistant tool call has no matching tool result, or whose ids collide or are
// malformed, so this is the last safety net before sending; context.Validate
// deliberately stays permissive (Standards.md §7.1).
//
// The rules mirror pi-ai's transform-messages.js and the adapters'
// normalizeToolCallId:
//
//   - Assistant messages with StopReason error or aborted are dropped: they
//     are display-only history and their tool calls are not registered.
//   - Assistant messages with no content blocks are dropped: a provider can
//     end a turn without producing anything, and the empty turn carries
//     nothing to replay (context.json requires non-empty assistant content).
//   - Tool call ids are normalized to [A-Za-z0-9_-] and truncated to 64
//     characters. A missing id becomes call_<n>. A repeated id (some proxies
//     derive the id from the call's content hash, so the same tool with the
//     same arguments gets the same id twice, task 031) gets a _2/_3 counter
//     suffix; the first occurrence keeps its id so the prefix stays stable
//     for the prompt cache. The id is deterministic and idempotent: the same
//     input always yields the same ids, and running the repair twice is the
//     same as running it once. The repair is not written back to
//     context.json; every request derives the same ids again.
//   - Every assistant tool call without a matching tool result gets a
//     synthetic error result right after the results that were provided,
//     keeping the call order.
//   - Tool results whose toolCallId matches no pending call (unknown, empty,
//     or belonging to a dropped assistant) are dropped.
//
// SanitizeForRequest does not modify its input; it returns a new slice whose
// messages are reused as-is unless an id had to be repaired.
func SanitizeForRequest(messages []Message) []Message {
	out := make([]Message, 0, len(messages))
	var pending []pendingCall
	usedIDs := map[string]bool{}
	generated := 0

	flush := func() {
		for _, call := range pending {
			out = append(out, NewToolResultMessage(call.id, call.name, "No result provided", true))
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
			repaired := message
			renamed := false
			for index, block := range message.Content {
				if block.Type != BlockToolCall {
					continue
				}
				id := assignToolCallID(block.ID, usedIDs, &generated)
				pending = append(pending, pendingCall{originalID: block.ID, id: id, name: block.Name})
				if id == block.ID {
					continue
				}
				if !renamed {
					repaired = message.Clone()
					renamed = true
				}
				repaired.Content[index].ID = id
			}
			out = append(out, repaired)
		case RoleToolResult:
			index := -1
			for i, call := range pending {
				if call.originalID == message.ToolCallID {
					index = i
					break
				}
			}
			if index < 0 {
				continue
			}
			call := pending[index]
			pending = append(pending[:index], pending[index+1:]...)
			if message.ToolCallID != call.id {
				message = message.Clone()
				message.ToolCallID = call.id
			}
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

// pendingCall is one assistant tool call waiting for its tool result. It
// remembers both the id context.json holds (to pair the result) and the id
// sent to the provider (after normalization and de-duplication).
type pendingCall struct {
	originalID string
	id         string
	name       string
}

// normalizeToolCallID keeps only the characters Anthropic accepts and caps
// the length at the provider limit.
func normalizeToolCallID(id string) string {
	if len(id) > maxToolCallIDLength {
		id = id[:maxToolCallIDLength]
	}
	var builder strings.Builder
	builder.Grow(len(id))
	for i := 0; i < len(id); i++ {
		c := id[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '_', c == '-':
			builder.WriteByte(c)
		default:
			builder.WriteByte('_')
		}
	}
	return builder.String()
}

// withSuffix appends "_<n>" to base so the result fits the id limit: the
// suffix is counted in the 64-character budget.
func withSuffix(base string, n int) string {
	suffix := "_" + fmt.Sprintf("%d", n)
	if len(base)+len(suffix) > maxToolCallIDLength {
		base = base[:maxToolCallIDLength-len(suffix)]
	}
	return base + suffix
}

// assignToolCallID returns the id sent to the provider for one tool call. The
// first occurrence keeps its normalized id; a later collision gets "_2"/"_3"
// and so on until the name is free. An empty id becomes call_<n>, counted per
// request so the outcome stays deterministic.
func assignToolCallID(raw string, used map[string]bool, generated *int) string {
	base := normalizeToolCallID(raw)
	if base == "" {
		*generated = *generated + 1
		base = fmt.Sprintf("call_%d", *generated)
	}
	id := base
	for n := 2; used[id]; n++ {
		id = withSuffix(base, n)
	}
	used[id] = true
	return id
}
