package pi

import "fmt"

// compactionSummaryPrefix marks the user message that replaces summarized
// history after a compaction.
const compactionSummaryPrefix = "Summary of earlier conversation:\n\n"

// BuildContext projects the active branch of a session into model messages,
// applying the latest compaction's firstKeptEntryId semantics
// (session-format.md). System messages are not part of the projection; the
// caller sends the current prompt separately.
func BuildContext(session *Session) ([]Message, error) {
	path, err := session.PathToLeaf()
	if err != nil {
		return nil, err
	}
	return ProjectEntries(path)
}

// BuildRequestContext is BuildContext for a context that is about to be sent:
// besides the projection it drops the usage reports of messages generated
// before the latest compaction on the branch. Those reports describe a request
// that still held the offloaded messages, so they must not anchor the
// compaction threshold (Standards.md §7.3).
func BuildRequestContext(session *Session) ([]Message, error) {
	path, err := session.PathToLeaf()
	if err != nil {
		return nil, err
	}
	messages, ids, err := ProjectEntriesWithIDs(path)
	if err != nil {
		return nil, err
	}
	ClearStaleUsage(path, messages, ids)
	return messages, nil
}

// ClearStaleUsage drops the usage reports of messages generated before the
// latest compaction entry on path. messages and ids are the projection of the
// same path, so index i of both refers to the same session entry.
func ClearStaleUsage(path []*Entry, messages []Message, ids []string) {
	compaction := -1
	for i, entry := range path {
		if entry.Type == EntryTypeCompaction {
			compaction = i
		}
	}
	if compaction < 0 {
		return
	}
	positions := make(map[string]int, len(path))
	for i, entry := range path {
		positions[entry.ID] = i
	}
	for i := range messages {
		if i >= len(ids) {
			break
		}
		if position, ok := positions[ids[i]]; ok && position < compaction {
			messages[i].Usage = nil
		}
	}
}

// ProjectEntries converts session entries in root-to-leaf order into model
// messages. It returns an error when a compaction points at an entry that is
// not on the branch.
func ProjectEntries(entries []*Entry) ([]Message, error) {
	messages, _, err := ProjectEntriesWithIDs(entries)
	return messages, err
}

// ProjectEntriesWithIDs is ProjectEntries plus the session entry behind each
// projected message. Synthesized messages (the compaction summary) carry the
// compaction entry's id; callers use the ids to map context messages back to
// the branch without guessing by text.
func ProjectEntriesWithIDs(entries []*Entry) ([]Message, []string, error) {
	compactionIndex := -1
	for i, entry := range entries {
		if entry.Type == EntryTypeCompaction {
			compactionIndex = i
		}
	}
	keepFrom := 0
	var messages []Message
	var ids []string
	if compactionIndex >= 0 {
		compaction := entries[compactionIndex]
		keepFrom = compactionIndex
		if compaction.FirstKeptEntryID != "" && compaction.FirstKeptEntryID != compaction.ID {
			found := -1
			for i := 0; i < compactionIndex; i++ {
				if entries[i].ID == compaction.FirstKeptEntryID {
					found = i
					break
				}
			}
			if found < 0 {
				return nil, nil, fmt.Errorf("%w: compaction %s keeps unknown entry %q",
					ErrInvalidSession, compaction.ID, compaction.FirstKeptEntryID)
			}
			keepFrom = found
		}
		messages = append(messages, NewUserMessage(compactionSummaryPrefix+compaction.Summary))
		ids = append(ids, compaction.ID)
		for i := keepFrom; i < compactionIndex; i++ {
			if message, ok := projectEntry(entries[i]); ok {
				messages = append(messages, message)
				ids = append(ids, entries[i].ID)
			}
		}
		for i := compactionIndex + 1; i < len(entries); i++ {
			if message, ok := projectEntry(entries[i]); ok {
				messages = append(messages, message)
				ids = append(ids, entries[i].ID)
			}
		}
		return messages, ids, nil
	}
	for _, entry := range entries {
		if message, ok := projectEntry(entry); ok {
			messages = append(messages, message)
			ids = append(ids, entry.ID)
		}
	}
	return messages, ids, nil
}

func projectEntry(entry *Entry) (Message, bool) {
	switch entry.Type {
	case EntryTypeMessage:
		if entry.Message == nil {
			return Message{}, false
		}
		return projectMessage(*entry.Message)
	case EntryTypeCustomMessage:
		return NewUserMessage(entry.ContentText()), true
	default:
		return Message{}, false
	}
}

// projectMessage maps a stored message onto a model-visible role. System
// messages travel in the request's System field; extension messages become
// user text, matching pi's conversion.
func projectMessage(message Message) (Message, bool) {
	switch message.Role {
	case RoleSystem:
		return Message{}, false
	case RoleCustom, "hookMessage":
		converted := message.Clone()
		converted.Role = RoleUser
		return converted, true
	case RoleUser, RoleAssistant, RoleToolResult:
		return message, true
	default:
		return Message{}, false
	}
}
