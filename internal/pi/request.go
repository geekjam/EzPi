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
// This is the structural repair, shared by the request boundary and the
// persistence paths (seeding InitialHistory into context.json, /tree
// navigation, curation); it never looks at which model produced a message. A
// request built for a specific model goes through SanitizeForModel, which adds
// the cross-model thinking rule on top.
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

// ModelRef identifies the model a request is addressed to: the same triple an
// assistant message records (provider id, api name, model id). The zero value
// means "unknown": no cross-model filtering is applied.
type ModelRef struct {
	Provider string
	API      string
	Model    string
}

// SanitizeForModel is SanitizeForRequest for a request addressed to target:
// assistant messages produced by another model lose their thinking blocks.
// A thinking block carries a signature or an encrypted payload that the model
// issued for this conversation, so replaying it to a different model (a /model
// switch, or ezpi -r <id> --model X) is rejected at best and poisons the whole
// history at worst. This mirrors pi's isSameModel rule (pi CHANGELOG #10995).
//
// The test is the exact triple: message.Provider == target.Provider &&
// message.API == target.API && message.Model == target.Model. A message whose
// recorded triple is empty, and a target with an empty field, count as a
// different model — the safe direction: drop the reasoning rather than send a
// signature the model never issued. The zero target disables the cross-model
// rule and is identical to SanitizeForRequest.
//
// Only thinking blocks are dropped; text, tool calls and tool results survive,
// so the tool-call pairing and the id repair are unaffected. The input is
// never modified, and the result is deterministic and idempotent.
func SanitizeForModel(messages []Message, target ModelRef) []Message {
	if target == (ModelRef{}) {
		return SanitizeForRequest(messages)
	}
	filtered := make([]Message, 0, len(messages))
	for _, message := range messages {
		if message.Role == RoleAssistant && !sameModelAs(message, target) {
			message = withoutThinking(message)
			if len(message.Content) == 0 {
				// Nothing left to replay; SanitizeForRequest would drop the
				// empty assistant turn anyway.
				continue
			}
		}
		filtered = append(filtered, message)
	}
	return SanitizeForRequest(filtered)
}

// sameModelAs reports whether the assistant message records the target triple.
// Any empty field makes it a different model (the conservative direction).
func sameModelAs(message Message, target ModelRef) bool {
	return message.Provider == target.Provider &&
		message.API == target.API &&
		message.Model == target.Model
}

// withoutThinking returns the message without its thinking blocks, sharing the
// original when there is nothing to drop. Thinking signatures and the
// encrypted reasoning payload live on the thinking blocks, so they leave with
// them.
func withoutThinking(message Message) Message {
	thinking := false
	for _, block := range message.Content {
		if block.Type == BlockThinking {
			thinking = true
			break
		}
	}
	if !thinking {
		return message
	}
	kept := make([]ContentBlock, 0, len(message.Content))
	for _, block := range message.Content {
		if block.Type != BlockThinking {
			kept = append(kept, block)
		}
	}
	message = message.Clone()
	message.Content = kept
	return message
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
