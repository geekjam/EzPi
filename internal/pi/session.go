package pi

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// SessionVersion is the pi session format version ezpi writes.
const SessionVersion = 3

// Entry types stored in a pi v3 session (Standards.md §4.2).
const (
	EntryTypeSession             = "session"
	EntryTypeMessage             = "message"
	EntryTypeModelChange         = "model_change"
	EntryTypeThinkingLevelChange = "thinking_level_change"
	EntryTypeSessionInfo         = "session_info"
	EntryTypeCompaction          = "compaction"
	EntryTypeCustomMessage       = "custom_message"
	EntryTypeCustom              = "custom"
	EntryTypeLabel               = "label"
)

// Custom entry types written by ezpi.
const (
	// CustomTypeTreePosition marks the active position in the session tree.
	// The marker is internal bookkeeping: it never reaches the model context
	// (projectEntry ignores custom entries) and the tree view hides it.
	CustomTypeTreePosition = "ezpi.tree"
	// CustomTypeBranchPointer carries a curated branch pointer when navigation
	// leaves a branch behind (`custom_message`, display:false).
	CustomTypeBranchPointer = "ezpi.branch"
)

const (
	entryTimeLayout = "2006-01-02T15:04:05.000Z"
	entryIDBytes    = 4
)

// Session format errors.
var (
	ErrInvalidSession   = errors.New("invalid session")
	ErrSessionExists    = errors.New("session already exists")
	ErrDuplicateEntryID = errors.New("duplicate session entry id")
)

// SessionHeader is the first line of a pi session file.
type SessionHeader struct {
	ID            string
	Version       int
	Timestamp     string
	Cwd           string
	ParentSession string

	extra extras
}

// NewSessionHeader returns a version-3 header stamped at now.
func NewSessionHeader(id, cwd string, now time.Time) SessionHeader {
	return SessionHeader{
		ID:        id,
		Version:   SessionVersion,
		Timestamp: now.UTC().Format(entryTimeLayout),
		Cwd:       cwd,
	}
}

// MarshalJSON implements json.Marshaler.
func (h SessionHeader) MarshalJSON() ([]byte, error) {
	known := map[string]any{
		"type":      EntryTypeSession,
		"version":   h.Version,
		"id":        h.ID,
		"timestamp": h.Timestamp,
		"cwd":       h.Cwd,
	}
	if h.ParentSession != "" {
		known["parentSession"] = h.ParentSession
	}
	return marshalObject(known, h.extra)
}

// UnmarshalJSON implements json.Unmarshaler.
func (h *SessionHeader) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*h = SessionHeader{extra: newExtras()}
	for key, value := range raw {
		var err error
		switch key {
		case "type":
			var typ string
			err = json.Unmarshal(value, &typ)
			if err == nil && typ != EntryTypeSession {
				err = fmt.Errorf("%w: first line type %q", ErrInvalidSession, typ)
			}
		case "version":
			err = json.Unmarshal(value, &h.Version)
		case "id":
			err = json.Unmarshal(value, &h.ID)
		case "timestamp":
			err = json.Unmarshal(value, &h.Timestamp)
		case "cwd":
			err = json.Unmarshal(value, &h.Cwd)
		case "parentSession":
			err = json.Unmarshal(value, &h.ParentSession)
		default:
			setExtra(h.extra, key, value)
		}
		if err != nil {
			return fmt.Errorf("session header field %q: %w", key, err)
		}
	}
	if h.Version == 0 {
		// pi treats a missing version as version 1 (session-format.md).
		h.Version = 1
	}
	if h.ID == "" {
		return fmt.Errorf("%w: header has no id", ErrInvalidSession)
	}
	return nil
}

// Entry is one line of a pi session file after the header.
type Entry struct {
	Type      string
	ID        string
	ParentID  *string
	Timestamp string

	// message
	Message *Message

	// model_change
	Provider string
	ModelID  string

	// thinking_level_change
	ThinkingLevel string

	// session_info
	Name string

	// label
	TargetID string
	Label    *string

	// compaction
	Summary          string
	FirstKeptEntryID string
	TokensBefore     int
	// Usage is the summary call's usage, recorded so a resumed session keeps
	// its cumulative output and cost (pi v3 compaction usage).
	Usage *Usage

	// custom_message and custom
	CustomType string
	Content    []ContentBlock
	Display    *bool
	Data       map[string]any

	contentSet bool
	extra      extras
}

// NewMessageEntry returns a message entry around msg.
func NewMessageEntry(msg Message) *Entry {
	return &Entry{Type: EntryTypeMessage, Message: &msg}
}

// ContentText returns the text blocks of a custom message entry.
func (e *Entry) ContentText() string {
	var b strings.Builder
	for _, block := range e.Content {
		if block.Type == BlockText {
			b.WriteString(block.Text)
		}
	}
	return b.String()
}

// MarshalJSON implements json.Marshaler.
func (e Entry) MarshalJSON() ([]byte, error) {
	known := map[string]any{
		"type":      e.Type,
		"id":        e.ID,
		"parentId":  e.ParentID,
		"timestamp": e.Timestamp,
	}
	switch e.Type {
	case EntryTypeMessage:
		if e.Message == nil {
			return nil, fmt.Errorf("%w: message entry %s has no message", ErrInvalidSession, e.ID)
		}
		known["message"] = e.Message
	case EntryTypeModelChange:
		known["provider"] = e.Provider
		known["modelId"] = e.ModelID
	case EntryTypeThinkingLevelChange:
		known["thinkingLevel"] = e.ThinkingLevel
	case EntryTypeSessionInfo:
		known["name"] = e.Name
	case EntryTypeLabel:
		known["targetId"] = e.TargetID
		if e.Label != nil {
			known["label"] = *e.Label
		}
	case EntryTypeCompaction:
		known["summary"] = e.Summary
		known["firstKeptEntryId"] = e.FirstKeptEntryID
		known["tokensBefore"] = e.TokensBefore
		if e.Usage != nil {
			known["usage"] = e.Usage
		}
	case EntryTypeCustomMessage:
		known["customType"] = e.CustomType
		if e.contentSet || e.Content != nil {
			if len(e.Content) == 1 && e.Content[0].Type == BlockText && len(e.Content[0].extra) == 0 {
				known["content"] = e.Content[0].Text
			} else {
				known["content"] = e.Content
			}
		}
		if e.Display != nil {
			known["display"] = *e.Display
		}
	case EntryTypeCustom:
		known["customType"] = e.CustomType
		if e.Data != nil {
			known["data"] = e.Data
		}
	}
	return marshalObject(known, e.extra)
}

// UnmarshalJSON implements json.Unmarshaler. Fields of unknown entry types are
// kept verbatim so that a read/write round-trip preserves pi's newer entries.
func (e *Entry) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*e = Entry{extra: newExtras()}
	// Base fields are common to every entry type.
	for _, key := range []string{"type", "id", "parentId", "timestamp"} {
		value, ok := raw[key]
		if !ok {
			continue
		}
		var err error
		switch key {
		case "type":
			err = json.Unmarshal(value, &e.Type)
		case "id":
			err = json.Unmarshal(value, &e.ID)
		case "parentId":
			if string(value) != "null" {
				e.ParentID = new(string)
				err = json.Unmarshal(value, e.ParentID)
			}
		case "timestamp":
			err = json.Unmarshal(value, &e.Timestamp)
		}
		if err != nil {
			return fmt.Errorf("session entry field %q: %w", key, err)
		}
		delete(raw, key)
	}
	if e.Type == "" {
		return fmt.Errorf("%w: entry without type", ErrInvalidSession)
	}
	for key, value := range raw {
		var err error
		switch e.Type {
		case EntryTypeMessage:
			switch key {
			case "message":
				e.Message = &Message{}
				err = json.Unmarshal(value, e.Message)
			default:
				setExtra(e.extra, key, value)
			}
		case EntryTypeModelChange:
			switch key {
			case "provider":
				err = json.Unmarshal(value, &e.Provider)
			case "modelId":
				err = json.Unmarshal(value, &e.ModelID)
			default:
				setExtra(e.extra, key, value)
			}
		case EntryTypeThinkingLevelChange:
			switch key {
			case "thinkingLevel":
				err = json.Unmarshal(value, &e.ThinkingLevel)
			default:
				setExtra(e.extra, key, value)
			}
		case EntryTypeSessionInfo:
			switch key {
			case "name":
				err = json.Unmarshal(value, &e.Name)
			default:
				setExtra(e.extra, key, value)
			}
		case EntryTypeLabel:
			switch key {
			case "targetId":
				err = json.Unmarshal(value, &e.TargetID)
			case "label":
				e.Label = new(string)
				err = json.Unmarshal(value, e.Label)
			default:
				setExtra(e.extra, key, value)
			}
		case EntryTypeCompaction:
			switch key {
			case "summary":
				err = json.Unmarshal(value, &e.Summary)
			case "firstKeptEntryId":
				err = json.Unmarshal(value, &e.FirstKeptEntryID)
			case "tokensBefore":
				err = json.Unmarshal(value, &e.TokensBefore)
			case "usage":
				e.Usage = &Usage{}
				err = json.Unmarshal(value, e.Usage)
			default:
				setExtra(e.extra, key, value)
			}
		case EntryTypeCustomMessage:
			switch key {
			case "customType":
				err = json.Unmarshal(value, &e.CustomType)
			case "content":
				e.contentSet = true
				err = unmarshalContent(value, &e.Content)
			case "display":
				e.Display = new(bool)
				err = json.Unmarshal(value, e.Display)
			default:
				setExtra(e.extra, key, value)
			}
		case EntryTypeCustom:
			switch key {
			case "customType":
				err = json.Unmarshal(value, &e.CustomType)
			case "data":
				err = json.Unmarshal(value, &e.Data)
			default:
				setExtra(e.extra, key, value)
			}
		default:
			setExtra(e.extra, key, value)
		}
		if err != nil {
			return fmt.Errorf("session entry %s field %q: %w", e.Type, key, err)
		}
	}
	if e.Type == EntryTypeMessage && e.Message == nil {
		return fmt.Errorf("%w: message entry %s has no message", ErrInvalidSession, e.ID)
	}
	return nil
}

// Session is one pi JSONL session file.
type Session struct {
	path     string
	header   SessionHeader
	entries  []*Entry
	byID     map[string]*Entry
	children map[string][]*Entry
	leafID   string
	upgraded bool
	writable bool

	file *os.File
	now  func() time.Time
	mu   sync.Mutex
}

// ReadSession opens a session file read-only. Version 1 and 2 sessions are
// upgraded in memory to the version-3 entry model.
func ReadSession(path string) (*Session, error) {
	return readSession(path, false)
}

// OpenSession opens a session file for appending. An upgraded v1/v2 file is
// rewritten as v3 before the first append.
func OpenSession(path string) (*Session, error) {
	return readSession(path, true)
}

// CreateSession creates a new session file. It fails if the file exists.
func CreateSession(path string, header SessionHeader) (*Session, error) {
	if header.ID == "" {
		return nil, fmt.Errorf("%w: header has no id", ErrInvalidSession)
	}
	if header.Version == 0 {
		header.Version = SessionVersion
	}
	if header.Version != SessionVersion {
		return nil, fmt.Errorf("%w: cannot create a version %d session", ErrInvalidSession, header.Version)
	}
	if header.Timestamp == "" {
		header.Timestamp = time.Now().UTC().Format(entryTimeLayout)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return nil, fmt.Errorf("%w: %s", ErrSessionExists, path)
		}
		return nil, err
	}
	session := &Session{
		path:     path,
		header:   header,
		byID:     map[string]*Entry{},
		children: map[string][]*Entry{},
		writable: true,
		file:     file,
		now:      time.Now,
	}
	if err := writeLine(file, header); err != nil {
		file.Close()
		return nil, err
	}
	return session, nil
}

func readSession(path string, writable bool) (*Session, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	reader := bufio.NewReader(file)
	session := &Session{
		path:     path,
		byID:     map[string]*Entry{},
		children: map[string][]*Entry{},
		writable: writable,
		now:      time.Now,
	}
	lineNumber := 0
	var previousID string
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 {
			trimmed := strings.TrimSpace(string(line))
			if trimmed != "" {
				lineNumber++
				if lineNumber == 1 {
					if err := json.Unmarshal([]byte(trimmed), &session.header); err != nil {
						return nil, fmt.Errorf("%s: %w", path, err)
					}
					if session.header.Version > SessionVersion {
						return nil, fmt.Errorf("%w: version %d in %s", ErrInvalidSession, session.header.Version, path)
					}
					session.upgraded = session.header.Version < SessionVersion
					continue
				}
				entry := &Entry{}
				if err := json.Unmarshal([]byte(trimmed), entry); err != nil {
					return nil, fmt.Errorf("%s:%d: %w", path, lineNumber, err)
				}
				if session.upgraded && session.header.Version < 2 {
					upgradeLinearEntry(entry, previousID, session)
				}
				if entry.ID == "" {
					return nil, fmt.Errorf("%s:%d: %w: entry without id", path, lineNumber, ErrInvalidSession)
				}
				if _, exists := session.byID[entry.ID]; exists {
					return nil, fmt.Errorf("%s:%d: %w: %s", path, lineNumber, ErrDuplicateEntryID, entry.ID)
				}
				if session.header.Version < 3 && entry.Message != nil && entry.Message.Role == "hookMessage" {
					entry.Message.Role = RoleCustom
				}
				session.add(entry)
				previousID = entry.ID
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, err
		}
	}
	if lineNumber == 0 {
		return nil, fmt.Errorf("%w: %s is empty", ErrInvalidSession, path)
	}
	// Windows refuses to rename over a file that is still open, so close the
	// read handle before a possible upgrade rewrite. The deferred Close then
	// returns ErrClosed, which is harmless.
	if err := file.Close(); err != nil {
		return nil, err
	}
	if session.header.Version < SessionVersion {
		session.header.Version = SessionVersion
	}
	if !writable {
		return session, nil
	}
	if session.upgraded {
		if err := session.rewrite(); err != nil {
			return nil, err
		}
	}
	appendFile, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, err
	}
	session.file = appendFile
	return session, nil
}

// upgradeLinearEntry gives a version-1 entry the id/parentId pair pi's
// auto-migration would assign: file order, with the previous entry as parent.
func upgradeLinearEntry(entry *Entry, previousID string, session *Session) {
	if entry.ID == "" {
		id, err := session.newEntryID()
		if err != nil {
			return
		}
		entry.ID = id
	}
	if entry.ParentID == nil && previousID != "" {
		parent := previousID
		entry.ParentID = &parent
	}
}

func (s *Session) add(entry *Entry) {
	s.entries = append(s.entries, entry)
	s.byID[entry.ID] = entry
	if entry.ParentID != nil {
		s.children[*entry.ParentID] = append(s.children[*entry.ParentID], entry)
	}
	s.leafID = entry.ID
}

// FilePath returns the session file path.
func (s *Session) FilePath() string { return s.path }

// Header returns a copy of the session header.
func (s *Session) Header() SessionHeader { return s.header }

// SetHeader replaces the in-memory header, used by `ezpi sessions import`.
func (s *Session) SetHeader(header SessionHeader) {
	if header.Version == 0 {
		header.Version = SessionVersion
	}
	s.header = header
}

// Entries returns the entries in file order.
func (s *Session) Entries() []*Entry {
	return append([]*Entry(nil), s.entries...)
}

// Entry returns the entry with id, or nil.
func (s *Session) Entry(id string) *Entry { return s.byID[id] }

// Children returns the direct children of id in file order.
func (s *Session) Children(id string) []*Entry {
	return append([]*Entry(nil), s.children[id]...)
}

// Leaf returns the current leaf entry, or nil for an empty session.
func (s *Session) Leaf() *Entry {
	if s.leafID == "" {
		return nil
	}
	return s.byID[s.leafID]
}

// LeafID returns the id of the current leaf.
func (s *Session) LeafID() string { return s.leafID }

// SetLeaf moves the current leaf, for branching in place.
func (s *Session) SetLeaf(id string) error {
	if id == "" {
		s.leafID = ""
		return nil
	}
	if _, ok := s.byID[id]; !ok {
		return fmt.Errorf("%w: no entry %s", ErrInvalidSession, id)
	}
	s.leafID = id
	return nil
}

// PathToLeaf returns the active branch from root to leaf.
func (s *Session) PathToLeaf() ([]*Entry, error) {
	return s.Path(s.leafID)
}

// Path returns the branch from root to the given entry.
func (s *Session) Path(leafID string) ([]*Entry, error) {
	if leafID == "" {
		return nil, nil
	}
	var reversed []*Entry
	seen := map[string]bool{}
	for id := leafID; id != ""; {
		entry, ok := s.byID[id]
		if !ok {
			return nil, fmt.Errorf("%w: missing entry %s", ErrInvalidSession, id)
		}
		if seen[id] {
			return nil, fmt.Errorf("%w: cycle at entry %s", ErrInvalidSession, id)
		}
		seen[id] = true
		reversed = append(reversed, entry)
		if entry.ParentID == nil {
			break
		}
		id = *entry.ParentID
	}
	path := make([]*Entry, len(reversed))
	for i, entry := range reversed {
		path[len(reversed)-1-i] = entry
	}
	return path, nil
}

// Labels returns the current labels keyed by target entry id. Later label
// entries win; a label without text clears the previous one (pi semantics).
func (s *Session) Labels() map[string]string {
	labels := map[string]string{}
	for _, entry := range s.entries {
		if entry.Type != EntryTypeLabel || entry.TargetID == "" {
			continue
		}
		if entry.Label == nil || *entry.Label == "" {
			delete(labels, entry.TargetID)
			continue
		}
		labels[entry.TargetID] = *entry.Label
	}
	return labels
}

// Roots returns the tree roots in file order: entries without a parent plus
// orphans whose parentId is missing from the file (pi tolerates both).
func (s *Session) Roots() []*Entry {
	var roots []*Entry
	for _, entry := range s.entries {
		if entry.ParentID == nil {
			roots = append(roots, entry)
			continue
		}
		if _, ok := s.byID[*entry.ParentID]; !ok {
			roots = append(roots, entry)
		}
	}
	return roots
}

// CommonAncestor returns the deepest entry id on both branches, or "" when
// either branch is empty or the two share no ancestor.
func (s *Session) CommonAncestor(aID, bID string) string {
	if aID == "" || bID == "" {
		return ""
	}
	onPath := map[string]bool{}
	for id, steps := aID, 0; id != "" && steps <= len(s.entries); steps++ {
		if onPath[id] {
			break
		}
		onPath[id] = true
		entry := s.byID[id]
		if entry == nil || entry.ParentID == nil {
			break
		}
		id = *entry.ParentID
	}
	for id, steps := bID, 0; id != "" && steps <= len(s.entries); steps++ {
		if onPath[id] {
			return id
		}
		entry := s.byID[id]
		if entry == nil || entry.ParentID == nil {
			break
		}
		id = *entry.ParentID
	}
	return ""
}

// BranchEntries returns the entries between fromID and the common ancestor
// with toID, in chronological order, excluding the ancestor. It feeds branch
// curation when navigation abandons a branch.
func (s *Session) BranchEntries(fromID, toID string) ([]*Entry, error) {
	if fromID == "" {
		return nil, nil
	}
	if _, ok := s.byID[fromID]; !ok {
		return nil, fmt.Errorf("%w: missing entry %s", ErrInvalidSession, fromID)
	}
	if toID != "" {
		if _, ok := s.byID[toID]; !ok {
			return nil, fmt.Errorf("%w: missing entry %s", ErrInvalidSession, toID)
		}
	}
	common := s.CommonAncestor(fromID, toID)
	var reversed []*Entry
	for id, steps := fromID, 0; id != "" && id != common && steps <= len(s.entries); steps++ {
		entry := s.byID[id]
		if entry == nil {
			break
		}
		reversed = append(reversed, entry)
		if entry.ParentID == nil {
			break
		}
		id = *entry.ParentID
	}
	entries := make([]*Entry, len(reversed))
	for i, entry := range reversed {
		entries[len(reversed)-1-i] = entry
	}
	return entries, nil
}

// PositionID returns the logical position of the session: the leaf id, or the
// leaf recorded by an ezpi.tree marker when the marker is the last entry. The
// marker keeps a navigated position durable across restarts without putting a
// bookkeeping entry on the model's path.
func (s *Session) PositionID() string {
	leaf := s.Leaf()
	if leaf == nil {
		return ""
	}
	if leaf.Type == EntryTypeCustom && leaf.CustomType == CustomTypeTreePosition {
		if leaf.Data == nil {
			return ""
		}
		if position, ok := leaf.Data["leaf"].(string); ok {
			return position
		}
		return ""
	}
	return leaf.ID
}

// MarkPosition moves the leaf to position and appends an ezpi.tree marker as
// its child, so reopening the file restores the same position. An empty
// position anchors a new root branch. Hidden from context and tree views.
func (s *Session) MarkPosition(position string) error {
	if err := s.SetLeaf(position); err != nil {
		return err
	}
	marker := positionMarker(position)
	if position != "" {
		parent := position
		marker.ParentID = &parent
	}
	return s.Append(marker)
}

// AnchorPosition appends the position marker under the current leaf without
// moving the file tail. Navigation uses it after a curated pointer so the
// marker hangs off the pointer: PathToLeaf still includes the pointer text and
// the model can read the memory page back (task 021 deviation).
func (s *Session) AnchorPosition(position string) error {
	if position != "" {
		if _, ok := s.byID[position]; !ok {
			return fmt.Errorf("%w: no entry %s", ErrInvalidSession, position)
		}
	}
	return s.Append(positionMarker(position))
}

// SetLabel appends a label entry for targetID and restores the previous
// position with an ezpi.tree marker, so labelling never moves the session's
// active point (pi leaves the leaf on the label entry). An empty label clears
// the existing one (pi's label semantics).
func (s *Session) SetLabel(targetID, label string) error {
	if _, ok := s.byID[targetID]; !ok {
		return fmt.Errorf("%w: no entry %s", ErrInvalidSession, targetID)
	}
	position := s.PositionID()
	entry := &Entry{Type: EntryTypeLabel, TargetID: targetID}
	if label != "" {
		value := label
		entry.Label = &value
	}
	if err := s.Append(entry); err != nil {
		return err
	}
	return s.AnchorPosition(position)
}

func positionMarker(position string) *Entry {
	return &Entry{
		Type:       EntryTypeCustom,
		CustomType: CustomTypeTreePosition,
		Data:       map[string]any{"leaf": position},
	}
}

// Append writes one entry and advances the leaf. Empty ids and timestamps are
// filled in; an empty parentId links the entry to the current leaf.
func (s *Session) Append(entry *Entry) error {
	if entry == nil {
		return fmt.Errorf("%w: nil entry", ErrInvalidSession)
	}
	if entry.Type == "" || entry.Type == EntryTypeSession {
		return fmt.Errorf("%w: cannot append entry type %q", ErrInvalidSession, entry.Type)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if entry.ID == "" {
		id, err := s.newEntryID()
		if err != nil {
			return err
		}
		entry.ID = id
	} else if _, exists := s.byID[entry.ID]; exists {
		return fmt.Errorf("%w: %s", ErrDuplicateEntryID, entry.ID)
	}
	if entry.ParentID == nil && s.leafID != "" {
		parent := s.leafID
		entry.ParentID = &parent
	}
	if entry.Timestamp == "" {
		entry.Timestamp = s.now().UTC().Format(entryTimeLayout)
	}
	if s.writable && s.file != nil {
		if err := writeLine(s.file, entry); err != nil {
			return err
		}
	}
	s.add(entry)
	return nil
}

// AppendMessage writes a message entry.
func (s *Session) AppendMessage(msg Message) (*Entry, error) {
	entry := NewMessageEntry(msg)
	if err := s.Append(entry); err != nil {
		return nil, err
	}
	return entry, nil
}

// SetModel appends a model_change entry.
func (s *Session) SetModel(providerID, modelID string) error {
	return s.Append(&Entry{Type: EntryTypeModelChange, Provider: providerID, ModelID: modelID})
}

// SetThinkingLevel appends a thinking_level_change entry.
func (s *Session) SetThinkingLevel(level string) error {
	return s.Append(&Entry{Type: EntryTypeThinkingLevelChange, ThinkingLevel: level})
}

// SetName appends a session_info entry with a display name.
func (s *Session) SetName(name string) error {
	return s.Append(&Entry{Type: EntryTypeSessionInfo, Name: name})
}

// WriteJSONL writes the header and all entries as canonical JSONL.
func (s *Session) WriteJSONL(w io.Writer) error {
	if err := writeLine(w, s.header); err != nil {
		return err
	}
	for _, entry := range s.entries {
		if err := writeLine(w, entry); err != nil {
			return err
		}
	}
	return nil
}

// Close releases the append handle.
func (s *Session) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.file == nil {
		return nil
	}
	err := s.file.Close()
	s.file = nil
	s.writable = false
	return err
}

// Fork copies the branch ending at atEntryID into a new session file. An empty
// atEntryID forks the current leaf. The new header records the parent session.
func (s *Session) Fork(path string, atEntryID string, header SessionHeader) (*Session, error) {
	if atEntryID == "" {
		atEntryID = s.leafID
	}
	pathEntries, err := s.Path(atEntryID)
	if err != nil {
		return nil, err
	}
	header.Version = SessionVersion
	header.ParentSession = s.path
	if header.Cwd == "" {
		header.Cwd = s.header.Cwd
	}
	if header.ID == "" {
		id, err := NewSessionID()
		if err != nil {
			return nil, err
		}
		header.ID = id
	}
	fork, err := CreateSession(path, header)
	if err != nil {
		return nil, err
	}
	for _, entry := range pathEntries {
		if err := fork.Append(cloneEntry(entry)); err != nil {
			fork.Close()
			return nil, err
		}
	}
	return fork, nil
}

// Clone copies the active branch into a new session file.
func (s *Session) Clone(path string, header SessionHeader) (*Session, error) {
	return s.Fork(path, s.leafID, header)
}

func cloneEntry(entry *Entry) *Entry {
	data, err := json.Marshal(entry)
	if err != nil {
		return entry
	}
	clone := &Entry{}
	if err := json.Unmarshal(data, clone); err != nil {
		return entry
	}
	return clone
}

func (s *Session) rewrite() error {
	temp, err := os.CreateTemp(filepath.Dir(s.path), ".session-*")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	cleanup := func() {
		temp.Close()
		os.Remove(tempPath)
	}
	if err := temp.Chmod(0o644); err != nil {
		cleanup()
		return err
	}
	if err := s.WriteJSONL(temp); err != nil {
		cleanup()
		return err
	}
	if err := temp.Close(); err != nil {
		os.Remove(tempPath)
		return err
	}
	if err := os.Rename(tempPath, s.path); err != nil {
		os.Remove(tempPath)
		return err
	}
	return nil
}

func (s *Session) newEntryID() (string, error) {
	for attempt := 0; attempt < 100; attempt++ {
		var buffer [entryIDBytes]byte
		if _, err := rand.Read(buffer[:]); err != nil {
			return "", err
		}
		id := hex.EncodeToString(buffer[:])
		if _, exists := s.byID[id]; !exists {
			return id, nil
		}
	}
	return "", errors.New("cannot generate a unique session entry id")
}

// NewSessionID returns a UUIDv7 session id. Time-ordered ids keep pi's session
// listings readable.
func NewSessionID() (string, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	millis := uint64(time.Now().UnixMilli())
	id[0] = byte(millis >> 40)
	id[1] = byte(millis >> 32)
	id[2] = byte(millis >> 24)
	id[3] = byte(millis >> 16)
	id[4] = byte(millis >> 8)
	id[5] = byte(millis)
	id[6] = (id[6] & 0x0f) | 0x70
	id[8] = (id[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[0:4], id[4:6], id[6:8], id[8:10], id[10:16]), nil
}

func writeLine(w io.Writer, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	_, err = w.Write(data)
	return err
}
