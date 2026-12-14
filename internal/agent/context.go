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
	store, err := ctxstore.OpenStore(a.options.ContextPath, a.options.ContextBackupPath, normalize)
	if err != nil {
		return err
	}
	a.ctx = store
	a.ctxMeter = meter.New(a.options.Model.ID, a.options.MeterPricing)
	a.compactor = &ctxstore.Compactor{
		Config:      a.options.Compaction,
		CountTokens: meter.CountMessages,
		Curate:      a.curate,
		ArchiveDir:  a.options.ArchiveDir,
		MemoryDir:   a.options.MemoryDir,
		Now:         a.now,
	}
	// The system prompt and the tool declarations travel next to the messages
	// and no message carries them, so they are counted once here for contexts
	// that have no provider usage anchor yet (Standards.md §7.3).
	a.requestOverhead = requestOverheadTokens(a.options.System, a.options.Tools.Specs())
	a.seedMeter()
	return nil
}

// requestOverheadTokens estimates the part of a request that is not in the
// message list: the system prompt and the tool declarations. It is only added
// when the messages have no usage anchor, because a provider usage report
// already covers them.
func requestOverheadTokens(system string, specs []provider.ToolSpec) int {
	tokens := meter.Estimate(system)
	for _, spec := range specs {
		tokens += meter.Estimate(spec.Name) + meter.Estimate(spec.Description)
		if data, err := json.Marshal(spec.Parameters); err == nil {
			tokens += meter.Estimate(string(data))
		}
	}
	return tokens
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

// refreshContext curates the context when it crosses the configured threshold.
// A failed automatic curation is not fatal: compact() already emitted
// memory_curate_failed and wrote the journal, and the run continues with the
// uncurated context (Standards.md §7.3).
func (a *Agent) refreshContext(ctx context.Context) error {
	if a.ctx == nil {
		return nil
	}
	_ = a.maybeCompact(ctx, "threshold")
	return nil
}

// checkContextAfterTool appends the tool result in protocol order. Curation
// waits for the turn boundary: batching it now would cut the batch in half and
// drop results the model has not seen yet (Standards.md §7.3).
func (a *Agent) checkContextAfterTool(result pi.Message) error {
	if a.ctx == nil {
		if err := a.addMessage(result); err != nil {
			return err
		}
		return a.appendMessage(result)
	}
	if err := a.ctx.Append(result); err != nil {
		return err
	}
	return a.appendMessage(result)
}

// firstKeptEntryID maps the first kept context message back to the session
// entry on the active path. The kept tail is a suffix of the path projection,
// so it is aligned from the end: matching by role+text alone can hit an
// earlier or later duplicate on another turn or branch (task 022).
func (a *Agent) firstKeptEntryID(kept []pi.Message) string {
	if a.session == nil {
		return ""
	}
	leaf := a.session.LeafID()
	if len(kept) == 0 {
		// Nothing was kept: leave firstKeptEntryId empty so the projection
		// stops at the compaction entry (pointer only).
		return ""
	}
	path, err := a.session.PathToLeaf()
	if err != nil {
		return leaf
	}
	projected, ids, err := pi.ProjectEntriesWithIDs(path)
	if err != nil {
		return leaf
	}
	i, j := len(projected)-1, len(kept)-1
	firstID := ""
	for i >= 0 && j >= 0 && sameProjectedMessage(projected[i], kept[j]) {
		firstID = ids[i]
		i--
		j--
	}
	if j >= 0 || firstID == "" {
		// The context no longer matches the branch (for example after an
		// external edit); anchoring at the leaf is safe, it just keeps less.
		return leaf
	}
	return firstID
}

// sameProjectedMessage reports whether a context message still projects from
// the same session entry. Only the fields ProjectEntries preserves are
// compared; usage and provider metadata are normalized independently.
func sameProjectedMessage(left, right pi.Message) bool {
	if left.Role != right.Role || left.TextContent() != right.TextContent() {
		return false
	}
	if left.Role == pi.RoleToolResult && left.ToolCallID != right.ToolCallID {
		return false
	}
	leftCalls, rightCalls := left.ToolCalls(), right.ToolCalls()
	if len(leftCalls) != len(rightCalls) {
		return false
	}
	for i := range leftCalls {
		if leftCalls[i].ID != rightCalls[i].ID {
			return false
		}
	}
	return true
}

func (a *Agent) maybeCompact(ctx context.Context, reason string) error {
	if a.ctx == nil || a.compactor == nil {
		return nil
	}
	// A provider usage report is the anchor: it already includes the system
	// prompt, the tool declarations, and every message before it. Only the
	// messages after the anchor are estimated. Without one, the whole message
	// list is estimated and the request overhead is added (Standards.md §7.3).
	tokens, anchored := meter.ContextTokens(a.ctx.Current.Messages)
	if !anchored {
		tokens += a.requestOverhead
	}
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

// compact curates older messages into a memory page and replaces them with a
// pointer. On any failure the live context is left untouched.
func (a *Agent) compact(ctx context.Context, reason string) error {
	if a.ctx == nil || a.compactor == nil {
		return ctxstore.ErrNoCompactionNeeded
	}
	messages := append([]pi.Message(nil), a.ctx.Current.Messages...)
	estimated := meter.CountMessages(messages)
	a.emit(Event{Type: EventMemoryCurateStart, Compaction: &CompactionEvent{
		Reason: reason, EstimatedTokens: estimated,
	}, Activity: ActivityCompacting})
	start := a.now()
	result, err := a.compactor.Compact(ctx, messages)
	duration := a.now().Sub(start)
	if err != nil {
		a.emit(Event{Type: EventMemoryCurateFail, Compaction: &CompactionEvent{
			Reason: reason, EstimatedTokens: estimated, Error: err.Error(),
		}, Activity: ActivityWorking})
		a.recordCompactionJournal(nil, duration, err)
		return err
	}
	if err := a.ctx.Replace(&ctxstore.Context{Version: ctxstore.Version, Messages: result.Messages}); err != nil {
		a.emit(Event{Type: EventMemoryCurateFail, Compaction: &CompactionEvent{
			Reason: reason, TokensBefore: result.TokensBefore, TokensAfter: result.TokensAfter, Error: err.Error(),
		}, Activity: ActivityWorking})
		a.recordCompactionJournal(&result.Usage, duration, err)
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
			Type: pi.EntryTypeCompaction,
			// pi has no memory-page field, so the pointer text and the page
			// path travel in Summary: pi resume renders it as readable text.
			Summary:          fmt.Sprintf("%s (%s)", result.Pointer, result.PagePath),
			FirstKeptEntryID: a.firstKeptEntryID(kept),
			TokensBefore:     result.TokensBefore,
			Usage:            &result.Usage,
		}
		if err := a.session.Append(entry); err != nil {
			return err
		}
	}
	a.compacted = true
	a.recordCompactionJournal(&result.Usage, duration, nil)
	a.emit(Event{Type: EventMemoryCurated, Compaction: &CompactionEvent{
		Reason:       reason,
		TokensBefore: result.TokensBefore,
		TokensAfter:  result.TokensAfter,
		Summary:      result.Pointer,
		Page:         result.PagePath,
		Archive:      result.ArchivePath,
		Usage:        &result.Usage,
	}, Activity: ActivityWorking})
	return nil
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

func (a *Agent) recordCompactionJournal(usage *pi.Usage, duration time.Duration, runErr error) {
	if a.journal == nil {
		return
	}
	entry := log.JournalEntry{
		Turn:       a.turn,
		Kind:       "compaction",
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
	if runErr != nil {
		entry.Error = runErr.Error()
	}
	_ = a.journal.Append(entry)
}

// curate calls the current model without tools to write one memory page for
// the messages that are about to leave the context window.
func (a *Agent) curate(ctx context.Context, messages []pi.Message) (ctxstore.Curation, pi.Usage, error) {
	request := provider.Request{
		Model:     a.options.Model,
		System:    curationSystemPrompt,
		Messages:  []pi.Message{pi.NewUserMessage(buildCurationPrompt(messages))},
		Thinking:  provider.ThinkingOff,
		MaxTokens: a.options.Model.MaxTokens,
	}
	assistant, err := a.streamOnce(ctx, request, false)
	if err != nil {
		return ctxstore.Curation{}, pi.Usage{}, err
	}
	text := strings.TrimSpace(assistant.TextContent())
	if text == "" {
		// Reasoning models sometimes put the whole reply into thinking blocks
		// (observed against anthropic-messages proxies). Report what actually
		// came back so the failure is diagnosable instead of silent.
		detail := fmt.Sprintf("stop=%s text_blocks=%d thinking_blocks=%d",
			assistant.StopReason, countBlocks(assistant, pi.BlockText), countBlocks(assistant, pi.BlockThinking))
		if thinking := thinkingContent(assistant); thinking != "" {
			detail += fmt.Sprintf(" thinking_chars=%d", len(thinking))
		}
		if assistant.Usage != nil {
			detail += fmt.Sprintf(" out_tokens=%d", assistant.Usage.Output)
		}
		return ctxstore.Curation{}, pi.Usage{}, fmt.Errorf("memory curation was empty (%s)", detail)
	}
	curation, err := parseCuration(text)
	if err != nil {
		return ctxstore.Curation{}, pi.Usage{}, err
	}
	usage := pi.Usage{}
	if assistant.Usage != nil {
		usage = *assistant.Usage
	}
	return curation, usage, nil
}

// curationSystemPrompt asks for a memory page instead of a summary. The page
// is not bound by the context window, so the model is told to preserve detail
// verbatim rather than compress it (README.md §6.4).
const curationSystemPrompt = `You turn part of a coding session into one memory page so the work can continue ` +
	`with a smaller context. The page is stored on disk and can be read back later, so preserve detail ` +
	`verbatim instead of summarizing it: exact commands and their output, error messages, diffs, file ` +
	`paths, values, and the reasoning behind decisions. Do not call tools and do not continue the conversation. ` +
	`Reply in exactly this format, with no extra prose:\n\n` +
	`<!-- topic: <short kebab-case subject> -->\n` +
	`<!-- gist: <one line, at most 200 characters> -->\n` +
	`<page body in Markdown>`

// thinkingContent concatenates the thinking blocks of a message.
func thinkingContent(message pi.Message) string {
	var b strings.Builder
	for _, block := range message.Content {
		if block.Type == pi.BlockThinking {
			b.WriteString(block.Thinking)
		}
	}
	return strings.TrimSpace(b.String())
}

// countBlocks counts content blocks of one type.
func countBlocks(message pi.Message, blockType string) int {
	n := 0
	for _, block := range message.Content {
		if block.Type == blockType {
			n++
		}
	}
	return n
}

// buildCurationPrompt serializes the offloaded messages as a transcript.
func buildCurationPrompt(messages []pi.Message) string {
	var b strings.Builder
	b.WriteString("Write one memory page for this part of the session:\n\n")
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
			// Memory pages are not bound by the context window: keep the
			// whole result instead of a summary excerpt. A result with no text
			// (a silent command, an image-only tool) contributes nothing, so it
			// adds no line; pi's serializeConversation skips it the same way.
			if text := message.TextContent(); text != "" {
				fmt.Fprintf(&b, "[Tool result]: %s\n", text)
			}
		}
	}
	return b.String()
}

// parseCuration extracts the topic, gist, and body from a curation reply. A
// reply without the markers still works: the first body line becomes the gist
// and the topic falls back to "memory".
func parseCuration(text string) (ctxstore.Curation, error) {
	curation := ctxstore.Curation{}
	body := text
	for {
		body = strings.TrimLeft(body, " \t\r\n")
		if !strings.HasPrefix(body, "<!--") {
			break
		}
		end := strings.Index(body, "-->")
		if end < 0 {
			break
		}
		header := body[len("<!--"):end]
		body = body[end+len("-->"):]
		for _, line := range strings.Split(header, "\n") {
			line = strings.TrimSpace(line)
			switch {
			case strings.HasPrefix(line, "topic:"):
				curation.Topic = strings.TrimSpace(strings.TrimPrefix(line, "topic:"))
			case strings.HasPrefix(line, "gist:"):
				curation.Gist = strings.TrimSpace(strings.TrimPrefix(line, "gist:"))
			}
		}
	}
	curation.Body = strings.TrimSpace(body)
	if curation.Body == "" {
		return ctxstore.Curation{}, errors.New("memory curation had no body")
	}
	if curation.Gist == "" {
		for _, line := range strings.Split(curation.Body, "\n") {
			if line = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "#")); line != "" {
				curation.Gist = line
				break
			}
		}
	}
	if curation.Topic == "" {
		curation.Topic = "memory"
	}
	return curation, nil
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
