package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	ctxstore "github.com/geekjam/ezpi/internal/context"
	"github.com/geekjam/ezpi/internal/log"
	"github.com/geekjam/ezpi/internal/pi"
)

// ErrAlreadyThere reports a navigation to the session's current position.
var ErrAlreadyThere = errors.New("already at this point")

// TreeData is the session tree as the interface needs it: every entry, the
// current position, and the label map.
type TreeData struct {
	Entries []*pi.Entry
	LeafID  string
	Labels  map[string]string
}

// NavigateResult is the outcome of one tree navigation.
type NavigateResult struct {
	// EditorText is the text of a selected user or custom message, ready to be
	// edited and sent again.
	EditorText string
	Curated    bool
	Page       string
	Pointer    string
	Summary    string
}

// Tree returns the session tree for the /tree overlay.
func (a *Agent) Tree() TreeData {
	if a.session == nil {
		return TreeData{}
	}
	return TreeData{
		Entries: a.session.Entries(),
		LeafID:  a.session.PositionID(),
		Labels:  a.session.Labels(),
	}
}

// NavigateTree moves the session's position to targetID and rebuilds the
// request context from the new branch. Selecting a user or custom message
// places the leaf at its parent and returns the text for the editor, matching
// pi: sending the edited text starts a new branch. A memory pointer is
// framework bookkeeping and is treated as a position instead, so selecting it
// keeps the page linked instead of refilling the editor with internal text.
// With curate the branch being left is written to a memory page first; a
// failed curation leaves the session untouched.
func (a *Agent) NavigateTree(ctx context.Context, targetID string, curate bool) (NavigateResult, error) {
	if a.session == nil {
		return NavigateResult{}, errors.New("agent: no session to navigate")
	}
	target := a.session.Entry(targetID)
	if target == nil {
		return NavigateResult{}, fmt.Errorf("agent: no session entry %s", targetID)
	}
	if targetID == a.session.PositionID() {
		return NavigateResult{}, ErrAlreadyThere
	}
	result := NavigateResult{}
	newLeaf := targetID
	switch {
	case target.Type == pi.EntryTypeMessage && target.Message != nil && target.Message.Role == pi.RoleUser:
		newLeaf = parentID(target)
		result.EditorText = target.Message.TextContent()
	case target.Type == pi.EntryTypeCustomMessage:
		if target.CustomType == pi.CustomTypeBranchPointer {
			newLeaf = targetID
		} else {
			newLeaf = parentID(target)
			result.EditorText = target.ContentText()
		}
	}

	var compaction *ctxstore.CompactionResult
	if curate {
		entries, err := a.session.BranchEntries(a.session.LeafID(), newLeaf)
		if err != nil {
			return NavigateResult{}, err
		}
		messages, err := pi.ProjectEntries(entries)
		if err != nil {
			return NavigateResult{}, err
		}
		if len(messages) > 0 {
			if a.compactor == nil {
				err := errors.New("agent: branch curation needs file-backed context")
				a.recordTreeJournal(nil, "", 0, err)
				return NavigateResult{}, err
			}
			start := a.now()
			compaction, err = a.compactor.Offload(ctx, messages)
			duration := a.now().Sub(start)
			if err != nil {
				// A failed branch curation still spent tokens. The tree is a
				// manual action, so it never counts toward the automatic
				// failure pause (task 025).
				usage, stopReason, _ := curationFailureUsage(err)
				a.recordCurationUsage(usage)
				a.recordTreeJournal(usagePtr(usage), stopReason, duration, err)
				return NavigateResult{}, err
			}
			a.recordTreeJournal(&compaction.Usage, "", duration, nil)
		}
	}

	// Build and validate the replacement context before mutating the session:
	// a projection or validation failure must leave the position untouched.
	path, err := a.session.Path(newLeaf)
	if err != nil {
		return NavigateResult{}, err
	}
	messages, ids, err := pi.ProjectEntriesWithIDs(path)
	if err != nil {
		return NavigateResult{}, err
	}
	pi.ClearStaleUsage(path, messages, ids)
	if compaction != nil {
		messages = append(messages, pi.NewUserMessage(compaction.Pointer))
		messages = pi.SanitizeForRequest(messages)
		if err := validateReplacement(messages); err != nil {
			return NavigateResult{}, err
		}
	}

	if err := a.session.SetLeaf(newLeaf); err != nil {
		return NavigateResult{}, err
	}
	if compaction != nil {
		display := false
		pointer := &pi.Entry{
			Type:       pi.EntryTypeCustomMessage,
			CustomType: pi.CustomTypeBranchPointer,
			Content:    []pi.ContentBlock{pi.NewTextBlock(compaction.Pointer)},
			Display:    &display,
		}
		if err := a.session.Append(pointer); err != nil {
			return NavigateResult{}, err
		}
		// The pointer is the new tip: recording it (instead of the branch
		// point) keeps PositionID and the tree's active path aligned with the
		// pointer message the model actually receives.
		if err := a.session.AnchorPosition(a.session.LeafID()); err != nil {
			return NavigateResult{}, err
		}
		result.Curated = true
		result.Page = compaction.PagePath
		result.Pointer = compaction.Pointer
		result.Summary = compaction.Pointer
	} else if err := a.session.MarkPosition(newLeaf); err != nil {
		return NavigateResult{}, err
	}

	if err := a.applyContext(pi.SanitizeForRequest(messages)); err != nil {
		return NavigateResult{}, err
	}
	if compaction != nil {
		// The curation call counts toward the session totals and the cost limit
		// once the move is durable (Standards.md §7.2).
		if a.ctxMeter != nil {
			a.ctxMeter.Record(compaction.Usage)
		}
		a.totalUsage = addUsage(a.totalUsage, compaction.Usage)
	}
	return result, nil
}

// SetLabel writes or clears the label of one tree entry without moving the
// session position.
func (a *Agent) SetLabel(targetID, label string) error {
	if a.session == nil {
		return errors.New("agent: no session")
	}
	return a.session.SetLabel(targetID, strings.TrimSpace(label))
}

// rebuildContext replaces context.json with the projection of the new branch
// (used by callers that already moved the session).
func (a *Agent) rebuildContext() error {
	if a.session == nil {
		return nil
	}
	messages, err := pi.BuildRequestContext(a.session)
	if err != nil {
		return err
	}
	return a.applyContext(pi.SanitizeForRequest(messages))
}

// applyContext installs an already-projected replacement context, or the
// in-memory history without file-backed context.
func (a *Agent) applyContext(messages []pi.Message) error {
	if a.ctx == nil {
		a.history = messages
		return nil
	}
	return a.ctx.Replace(&ctxstore.Context{Version: ctxstore.Version, Messages: messages})
}

// validateReplacement rejects a curated branch whose projection cannot be sent
// as a request, before the session is moved.
func validateReplacement(messages []pi.Message) error {
	if err := (&ctxstore.Context{Version: ctxstore.Version, Messages: messages}).Validate(); err != nil {
		return fmt.Errorf("agent: navigation produces an invalid context: %w", err)
	}
	return nil
}

func parentID(entry *pi.Entry) string {
	if entry.ParentID == nil {
		return ""
	}
	return *entry.ParentID
}

func (a *Agent) recordTreeJournal(usage *pi.Usage, stopReason pi.StopReason, duration time.Duration, runErr error) {
	if a.journal == nil {
		return
	}
	entry := log.JournalEntry{
		Turn:       a.turn,
		Kind:       "tree",
		DurationMS: duration.Milliseconds(),
	}
	if a.options.Provider != nil {
		entry.Provider = a.options.Provider.ID()
	}
	entry.Model = a.options.Model.ID
	if usage != nil {
		entry.Usage = usage
		entry.CostUSD = usageCost(*usage, a.options.Cost)
	}
	// A successful branch curation is complete by definition; only a failure
	// records how the call ended (task 025).
	if stopReason != "" {
		entry.StopReason = string(stopReason)
	}
	if runErr != nil {
		entry.Error = runErr.Error()
	}
	_ = a.journal.Append(entry)
}
