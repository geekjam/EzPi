package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	ctxstore "github.com/cnjam/ezpi/internal/context"
	"github.com/cnjam/ezpi/internal/log"
	"github.com/cnjam/ezpi/internal/meter"
	"github.com/cnjam/ezpi/internal/pi"
	"github.com/cnjam/ezpi/internal/provider"
)

// initContext opens (and seeds) context.json when the run uses model-managed
// context.
func (a *Agent) initContext() error {
	if a.options.ContextPath == "" {
		return nil
	}
	normalize := ctxstore.NormalizeOptions{
		API:        a.options.Provider.API(),
		Provider:   a.options.Provider.ID(),
		Model:      a.options.Model.ID,
		ModelInput: a.options.ContextInput,
	}
	if _, err := os.Stat(a.options.ContextPath); errors.Is(err, os.ErrNotExist) {
		seeded := ctxstore.New()
		// Seed the provider-safe projection: context.json must never hold an
		// aborted turn or an unpaired tool call (Standards.md §7.1).
		for _, message := range pi.SanitizeForRequest(a.options.InitialHistory) {
			seeded.Messages = append(seeded.Messages, message.Clone())
		}
		seeded.Normalize(normalize)
		if err := seeded.Save(a.options.ContextPath); err != nil {
			return err
		}
	}
	manager, err := ctxstore.OpenManager(a.options.ContextPath, a.options.ContextBackupPath, meter.CountMessages, normalize)
	if err != nil {
		return err
	}
	a.ctx = manager
	a.ctxMeter = meter.New(a.options.Model.ID, a.options.MeterPricing)
	a.compactor = &ctxstore.Compactor{
		Config:          a.options.Compaction,
		CountTokens:     meter.CountMessages,
		Summarize:       a.summarize,
		ArchiveDir:      a.options.ArchiveDir,
		Now:             a.now,
		SummarizeRetry:  1,
		MinSummaryChars: 40,
	}
	a.seedMeter()
	return nil
}

// seedMeter adds the usage already recorded in the session so a resumed
// session keeps its cumulative output and cost.
func (a *Agent) seedMeter() {
	if a.ctxMeter == nil || a.options.SessionFile == nil {
		return
	}
	for _, entry := range a.options.SessionFile.Entries() {
		if entry.Type == pi.EntryTypeMessage && entry.Message != nil && entry.Message.Usage != nil {
			a.ctxMeter.Record(*entry.Message.Usage)
		}
		if entry.Type == pi.EntryTypeCompaction && entry.Usage != nil {
			a.ctxMeter.Record(*entry.Usage)
		}
	}
}

// requestMessages returns the messages for the next model request. Both paths
// run the provider-boundary repair so a tool call always has a result
// (pi.SanitizeForRequest).
func (a *Agent) requestMessages() []pi.Message {
	if a.ctx != nil {
		return pi.SanitizeForRequest(a.ctx.Current.Messages)
	}
	return pi.SanitizeForRequest(a.history)
}

// addMessage appends to the request context (or the in-memory history when
// context mode is off).
func (a *Agent) addMessage(message pi.Message) error {
	if a.ctx != nil {
		return a.ctx.Append(message)
	}
	a.history = append(a.history, message)
	return nil
}

// refreshContext applies model edits from disk and compacts when the context
// crosses the configured threshold. A failed automatic compaction is not
// fatal: compact() already emitted compaction_failed and wrote the journal,
// and the run continues with the uncompacted context (Standards.md §7.3).
func (a *Agent) refreshContext(ctx context.Context, when string) error {
	if a.ctx == nil {
		return nil
	}
	if _, err := a.applyContextEdit(when); err != nil {
		return err
	}
	_ = a.maybeCompact(ctx, "threshold")
	return nil
}

// applyContextEdit re-reads context.json, surfaces the result like
// refreshContext does, and reports whether the live context changed. It is also
// used right before a compaction installs its summary, so an edit made while
// the summary was generated is not overwritten.
func (a *Agent) applyContextEdit(when string) (bool, error) {
	result, err := a.ctx.Check(when)
	if err != nil {
		return false, err
	}
	a.emitContextEdit(result, when)
	a.recordContextEditJournal(result, when)
	if result.Failed {
		if err := a.appendContextNote(result.Note); err != nil {
			return result.Changed, err
		}
	} else if note := editNote(result); note != "" {
		// A successful rewrite is confirmed in the context itself: the model
		// must know its edit was adopted to keep managing the file (FreeHand
		// appends the same kind of note in load_transcript_if_edited).
		if err := a.appendContextNote(note); err != nil {
			return result.Changed, err
		}
	}
	return result.Changed, nil
}

// editNote renders the framework acknowledgement of an adopted rewrite.
func editNote(result ctxstore.EditResult) string {
	if !result.Changed || result.Failed {
		return ""
	}
	return fmt.Sprintf("%sloaded your edited context.json (%d -> %d messages, %s -> %s tokens).",
		ctxstore.NotePrefix, result.BeforeMessages, result.AfterMessages,
		meter.FormatTokens(result.BeforeTokens), meter.FormatTokens(result.AfterTokens))
}

func (a *Agent) emitContextEdit(result ctxstore.EditResult, when string) {
	if !result.Changed {
		return
	}
	a.emit(Event{Type: EventContextEdit, ContextEdit: &ContextEditEvent{
		BeforeTokens: result.BeforeTokens,
		AfterTokens:  result.AfterTokens,
		When:         when,
		Failed:       result.Failed,
		Error:        errorString(result.Err),
	}})
}

func (a *Agent) appendContextNote(note string) error {
	if note == "" {
		return nil
	}
	message := pi.NewUserMessage(note)
	message.Timestamp = a.now().UnixMilli()
	if err := a.ctx.Append(message); err != nil {
		return err
	}
	if a.session == nil {
		return nil
	}
	display := false
	return a.session.Append(&pi.Entry{
		Type:       pi.EntryTypeCustomMessage,
		CustomType: "ezpi.context_error",
		Content:    []pi.ContentBlock{pi.NewTextBlock(note)},
		Display:    &display,
	})
}

// recordContextEditJournal writes one journal line per adopted or rejected
// rewrite so a session can be audited afterwards (Standards.md §11).
func (a *Agent) recordContextEditJournal(result ctxstore.EditResult, when string) {
	if !result.Changed || a.journal == nil {
		return
	}
	entry := log.JournalEntry{
		Turn:           a.turn,
		Kind:           "context_edit",
		When:           when,
		MessagesBefore: result.BeforeMessages,
		MessagesAfter:  result.AfterMessages,
		TokensBefore:   result.BeforeTokens,
		TokensAfter:    result.AfterTokens,
	}
	if a.options.Provider != nil {
		entry.Provider = a.options.Provider.ID()
	}
	entry.Model = a.options.Model.ID
	if result.Err != nil {
		entry.Error = result.Err.Error()
	}
	_ = a.journal.Append(entry)
}

// checkContextAfterTool applies a model rewrite made by a command, then
// appends the tool result in protocol order (result before the failure note).
func (a *Agent) checkContextAfterTool(ctx context.Context, call pi.ContentBlock, result pi.Message) error {
	if a.ctx == nil {
		if err := a.addMessage(result); err != nil {
			return err
		}
		return a.appendMessage(result)
	}
	edit, err := a.ctx.Check("after_tool")
	if err != nil {
		return err
	}
	a.emitContextEdit(edit, "after_tool")
	a.recordContextEditJournal(edit, "after_tool")
	if a.contextHasToolCall(call.ID) {
		if err := a.ctx.Append(result); err != nil {
			return err
		}
	}
	if err := a.appendMessage(result); err != nil {
		return err
	}
	if edit.Failed {
		if err := a.appendContextNote(edit.Note); err != nil {
			return err
		}
	} else if note := editNote(edit); note != "" {
		// Confirm the adopted rewrite after the tool result so the note lands
		// in protocol order and the model sees that its edit took effect.
		if err := a.appendContextNote(note); err != nil {
			return err
		}
	}
	// Compaction waits for the turn boundary: summarizing now would cut the
	// batch in half and drop results the model has not seen yet. The next
	// request compacts the whole batch (Standards.md §7.3).
	return nil
}

// firstKeptEntryID maps the first kept context message back to its session
// entry, falling back to the current leaf when the model edited that message.
func (a *Agent) firstKeptEntryID(kept []pi.Message) string {
	if a.session == nil {
		return ""
	}
	if len(kept) > 0 {
		target := kept[0]
		entries := a.session.Entries()
		for i := len(entries) - 1; i >= 0; i-- {
			entry := entries[i]
			if entry.Type != pi.EntryTypeMessage || entry.Message == nil {
				continue
			}
			if entry.Message.Role == target.Role && entry.Message.TextContent() == target.TextContent() {
				return entry.ID
			}
		}
	}
	return a.session.LeafID()
}

func (a *Agent) contextHasToolCall(id string) bool {
	if a.ctx == nil {
		return true
	}
	for _, message := range a.ctx.Current.Messages {
		for _, block := range message.Content {
			if block.Type == pi.BlockToolCall && block.ID == id {
				return true
			}
		}
	}
	return false
}

func (a *Agent) maybeCompact(ctx context.Context, reason string) error {
	if a.ctx == nil || a.compactor == nil {
		return nil
	}
	tokens := a.contextTokens()
	if !a.options.Compaction.Needed(tokens) {
		return nil
	}
	// With automatic compaction disabled, keep only one fallback compaction
	// per run (README.md §6.4).
	if !a.options.Compaction.Enabled && a.compacted {
		return nil
	}
	return a.compact(ctx, reason)
}

// compact summarizes and replaces the live context. On any failure the live
// context is left untouched.
func (a *Agent) compact(ctx context.Context, reason string) error {
	if a.ctx == nil || a.compactor == nil {
		return ctxstore.ErrNoCompactionNeeded
	}
	messages := append([]pi.Message(nil), a.ctx.Current.Messages...)
	// Report the same calibrated number the threshold used, not a raw estimate.
	estimated := a.contextTokens()
	a.emit(Event{Type: EventCompactionStart, Compaction: &CompactionEvent{
		Reason: reason, EstimatedTokens: estimated,
	}, Activity: ActivityCompacting})
	// A rewrite adopted from disk while the summary is being generated must win
	// over the summary of the older version (FreeHand reloads the transcript
	// before installing its own replacement for the same reason).
	generation := a.ctx.Generation()
	start := a.now()
	result, err := a.compactor.Compact(ctx, messages)
	duration := a.now().Sub(start)
	if err != nil {
		a.emit(Event{Type: EventCompactionFailed, Compaction: &CompactionEvent{
			Reason: reason, EstimatedTokens: estimated, Error: err.Error(),
		}, Activity: ActivityWorking})
		a.recordCompactionJournal(reason, estimated, 0, nil, compactionAttempts(err), duration, err)
		return err
	}
	if _, err := a.applyContextEdit("before_compaction_replace"); err != nil {
		a.emit(Event{Type: EventCompactionFailed, Compaction: &CompactionEvent{
			Reason: reason, EstimatedTokens: estimated, Error: err.Error(),
		}, Activity: ActivityWorking})
		a.recordCompactionJournal(reason, estimated, 0, &result.Usage, result.Attempts, duration, err)
		return nil
	}
	if a.ctx.Generation() != generation {
		// Keep the edit and drop the summary: nothing is installed, archived as
		// success, or counted as a compaction.
		err := errors.New("context was edited while summarizing; kept the edit")
		a.emit(Event{Type: EventCompactionFailed, Compaction: &CompactionEvent{
			Reason: reason, EstimatedTokens: estimated, Error: err.Error(),
		}, Activity: ActivityWorking})
		a.recordCompactionJournal(reason, estimated, 0, &result.Usage, result.Attempts, duration, err)
		if a.ctxMeter != nil {
			a.ctxMeter.Record(result.Usage)
		}
		a.totalUsage = addUsage(a.totalUsage, result.Usage)
		return nil
	}
	if err := a.ctx.Replace(&ctxstore.Context{Version: ctxstore.Version, Messages: result.Messages}); err != nil {
		a.emit(Event{Type: EventCompactionFailed, Compaction: &CompactionEvent{
			Reason: reason, TokensBefore: result.TokensBefore, TokensAfter: result.TokensAfter, Error: err.Error(),
		}, Activity: ActivityWorking})
		a.recordCompactionJournal(reason, result.TokensBefore, result.TokensAfter, &result.Usage, result.Attempts, duration, err)
		return err
	}
	// The summary call counts toward the session totals and the cost limit
	// (Standards.md §7.2, §7.3).
	if a.ctxMeter != nil {
		a.ctxMeter.Record(result.Usage)
	}
	a.totalUsage = addUsage(a.totalUsage, result.Usage)
	if a.session != nil {
		kept := []pi.Message{}
		if len(result.Messages) > 1 {
			kept = result.Messages[1:]
		}
		entry := &pi.Entry{
			Type:             pi.EntryTypeCompaction,
			Summary:          result.Summary,
			FirstKeptEntryID: a.firstKeptEntryID(kept),
			TokensBefore:     result.TokensBefore,
			Usage:            &result.Usage,
		}
		if err := a.session.Append(entry); err != nil {
			return err
		}
	}
	a.compacted = true
	a.recordCompactionJournal(reason, result.TokensBefore, result.TokensAfter, &result.Usage, result.Attempts, duration, nil)
	a.emit(Event{Type: EventCompaction, Compaction: &CompactionEvent{
		Reason:       reason,
		TokensBefore: result.TokensBefore,
		TokensAfter:  result.TokensAfter,
		Summary:      result.Summary,
		Archive:      result.ArchivePath,
		Usage:        &result.Usage,
	}, Activity: ActivityWorking})
	return nil
}

// compactionAttempts reports how many summary requests ran before a failed
// compaction gave up; anything else counts as one attempt.
func compactionAttempts(err error) int {
	var summaryErr *ctxstore.SummaryError
	if errors.As(err, &summaryErr) && summaryErr.Attempts > 0 {
		return summaryErr.Attempts
	}
	return 1
}

// tryOverflowRecovery compacts once after a provider context-overflow error
// and asks the caller to retry the same turn.
func (a *Agent) tryOverflowRecovery(ctx context.Context, err error) bool {
	if a.ctx == nil || a.compactor == nil || a.overflowRetried {
		return false
	}
	if !isContextOverflow(err) {
		return false
	}
	if compactErr := a.compact(ctx, "overflow"); compactErr != nil {
		return false
	}
	a.overflowRetried = true
	return true
}

func isContextOverflow(err error) bool {
	var providerErr *provider.Error
	if errors.As(err, &providerErr) {
		return providerErr.Kind == provider.ErrorContextOverflow
	}
	return false
}

func (a *Agent) recordCompactionJournal(reason string, tokensBefore, tokensAfter int, usage *pi.Usage, attempts int, duration time.Duration, runErr error) {
	if a.journal == nil {
		return
	}
	entry := log.JournalEntry{
		Turn:         a.turn,
		Kind:         "compaction",
		Reason:       reason,
		TokensBefore: tokensBefore,
		TokensAfter:  tokensAfter,
		Attempts:     attempts,
		DurationMS:   duration.Milliseconds(),
	}
	if a.options.Provider != nil {
		entry.Provider = a.options.Provider.ID()
	}
	entry.Model = a.options.Model.ID
	if usage != nil {
		entry.Usage = usage
		entry.CostUSD = usageCost(*usage, a.options.Cost)
	}
	if runErr != nil {
		entry.Error = runErr.Error()
	}
	_ = a.journal.Append(entry)
}

// appendMeterLine appends the dashboard line to context.json and mirrors it
// into the session as a hidden custom_message (Standards.md §7.2).
func (a *Agent) appendMeterLine(turn int, usage *pi.Usage, elapsed time.Duration) error {
	if !a.options.MeterEnabled || a.ctxMeter == nil || a.ctx == nil {
		return nil
	}
	var turnUsage pi.Usage
	if usage != nil {
		turnUsage = *usage
	}
	a.ctxMeter.Record(turnUsage)
	contextTokens := turnUsage.Input + turnUsage.CacheRead + turnUsage.CacheWrite
	line := a.ctxMeter.Line(turn, contextTokens, a.options.ContextWindow, turnUsage.CacheRead, len(a.ctx.Current.Messages), elapsed)
	message := pi.NewUserMessage(line)
	message.Timestamp = a.now().UnixMilli()
	if err := a.ctx.Append(message); err != nil {
		return err
	}
	if a.session == nil {
		return nil
	}
	display := false
	return a.session.Append(&pi.Entry{
		Type:       pi.EntryTypeCustomMessage,
		CustomType: "ezpi.meter",
		Content:    []pi.ContentBlock{pi.NewTextBlock(line)},
		Display:    &display,
	})
}

// summarize calls the current model without tools to compact history.
func (a *Agent) summarize(ctx context.Context, messages []pi.Message) (string, pi.Usage, error) {
	prompt := buildSummaryPrompt(messages)
	maxTokens := a.options.Model.MaxTokens
	if window := a.options.ContextWindow; window > 0 {
		// The summary request must fit the window on its own: input + output +
		// a small safety margin (FreeHand's compact_context does the same).
		used := meter.CountMessages([]pi.Message{pi.NewUserMessage(prompt)}) + meter.Estimate(compactionSystemPrompt)
		maxTokens = min(maxTokens, window-used-1024)
	}
	if maxTokens < 256 {
		return "", pi.Usage{}, errors.New("not enough context space to generate a summary")
	}
	request := provider.Request{
		Model:     a.options.Model,
		System:    compactionSystemPrompt,
		Messages:  []pi.Message{pi.NewUserMessage(prompt)},
		Thinking:  provider.ThinkingOff,
		MaxTokens: maxTokens,
	}
	assistant, err := a.streamOnce(ctx, request, false)
	if err != nil {
		return "", pi.Usage{}, err
	}
	// Emptiness is validated by the compactor, which retries once before
	// giving up; returning an error here would skip that retry.
	usage := pi.Usage{}
	if assistant.Usage != nil {
		usage = *assistant.Usage
	}
	return strings.TrimSpace(assistant.TextContent()), usage, nil
}

const compactionSystemPrompt = `You summarize a coding session so work can continue with a smaller context. ` +
	`Write concise Markdown with the headings Goal, Constraints & Preferences, Progress (Done/In Progress/Blocked), ` +
	`Key Decisions, Next Steps, and Critical Context. Do not call tools and do not continue the conversation.`

// buildSummaryPrompt serializes messages as a transcript and asks for the
// structured summary (compaction.md).
func buildSummaryPrompt(messages []pi.Message) string {
	var b strings.Builder
	b.WriteString("Summarize this conversation:\n\n")
	for _, message := range messages {
		switch message.Role {
		case pi.RoleUser:
			fmt.Fprintf(&b, "[User]: %s\n", message.TextContent())
		case pi.RoleAssistant:
			if text := message.TextContent(); text != "" {
				fmt.Fprintf(&b, "[Assistant]: %s\n", text)
			}
			if calls := message.ToolCalls(); len(calls) > 0 {
				var parts []string
				for _, call := range calls {
					parts = append(parts, fmt.Sprintf("%s(%s)", call.Name, formatCallArguments(call.Arguments)))
				}
				fmt.Fprintf(&b, "[Assistant tool calls]: %s\n", strings.Join(parts, "; "))
			}
		case pi.RoleToolResult:
			fmt.Fprintf(&b, "[Tool result]: %s\n", truncateText(message.TextContent(), 2000))
		}
	}
	return b.String()
}

func formatCallArguments(arguments map[string]any) string {
	var parts []string
	for key, value := range arguments {
		if text, ok := value.(string); ok {
			parts = append(parts, fmt.Sprintf("%s=%q", key, text))
			continue
		}
		data, err := json.Marshal(value)
		if err != nil {
			continue
		}
		parts = append(parts, fmt.Sprintf("%s=%s", key, data))
	}
	return strings.Join(parts, ", ")
}

func truncateText(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit]) + fmt.Sprintf(" … (%d chars truncated)", len(runes)-limit)
}

func errorString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
