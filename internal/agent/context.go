package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	ctxstore "github.com/geekjam/ezpi/internal/context"
	"github.com/geekjam/ezpi/internal/log"
	"github.com/geekjam/ezpi/internal/meter"
	"github.com/geekjam/ezpi/internal/pi"
	"github.com/geekjam/ezpi/internal/provider"
)

// Constants of clampMaxTokensToWindow, mirroring pi's simple-options.js: the
// input may be counted higher than estimated (OpenRouter counted prose up to
// 12% above the provider's count), so max_tokens keeps a safety margin below
// the window. The 15% margin is kept only while it leaves a useful answer
// budget; a small or nearly full window falls back to the fixed margin and
// caps the output so an overcount still fits (task 036).
const (
	contextSafetyTokens      = 4096
	contextSafetyRatio       = 0.15
	minOutputWithRatioMargin = 32768
	minMaxTokens             = 1
)

// clampMaxTokensToWindow fits maxTokens into the context window, leaving room
// for the input being counted higher than estimated. A non-positive window
// means unknown: the request keeps its budget (task 036).
func clampMaxTokensToWindow(inputTokens, contextWindow, maxTokens int) int {
	if contextWindow <= 0 {
		return max(minMaxTokens, maxTokens)
	}
	margin := int(math.Ceil(float64(inputTokens) * contextSafetyRatio))
	if margin < contextSafetyTokens {
		margin = contextSafetyTokens
	}
	room := contextWindow - inputTokens - margin
	if room < minOutputWithRatioMargin {
		room = min(minOutputWithRatioMargin, contextWindow-inputTokens-contextSafetyTokens)
	}
	return min(maxTokens, max(minMaxTokens, room))
}

// initContext opens (and seeds) context.json when the run uses model-managed
// context.
func (a *Agent) initContext() error {
	// The system prompt and the tool declarations travel next to the messages
	// and no message carries them, so they are counted once here for contexts
	// that have no provider usage anchor yet (Standards.md §7.3). The estimate
	// is also needed when context mode is off (task 036).
	a.requestOverhead = requestOverheadTokens(a.options.System, a.options.Tools.Specs())
	if a.options.ContextPath == "" {
		return nil
	}
	normalize := ctxstore.NormalizeOptions{
		API:      a.options.Provider.API(),
		Provider: a.options.Provider.ID(),
		Model:    a.options.Model.ID,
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
// run the provider-boundary repair so a tool call always has a result, and the
// cross-model rule drops thinking blocks produced by another model (task 032):
// a signature or encrypted reasoning payload is only valid for the model that
// issued it, so after a /model switch the old assistant turns keep their text
// and tool calls but lose their thinking blocks. The stored history is not
// touched; the blocks are still there if the original model comes back.
func (a *Agent) requestMessages() []pi.Message {
	target := pi.ModelRef{
		Provider: a.options.Provider.ID(),
		API:      a.options.Provider.API(),
		Model:    a.options.Model.ID,
	}
	var messages []pi.Message
	if a.ctx != nil {
		messages = pi.SanitizeForModel(a.ctx.Current.Messages, target)
	} else {
		messages = pi.SanitizeForModel(a.history, target)
	}
	// Images stay in context.json for every model; the request boundary is
	// where a non-vision model gets placeholders and where the total inline
	// payload is bounded (task 041). The stored history is untouched, so a
	// switch back to a vision model restores the images.
	return pi.SanitizeImages(messages, pi.ImageSanitizeOptions{
		AcceptsImages: a.options.Model.SupportsImages(),
		BlockImages:   a.options.Images.BlockImages,
	})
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

// liveContextTokens returns the size of the next request in tokens: the
// provider usage anchor plus the messages after it, or the full estimate plus
// the request overhead when no anchor exists (Standards.md §7.3). The
// threshold check and the curation pause share it so both measure the same
// quantity.
func (a *Agent) liveContextTokens() int {
	if a.ctx == nil {
		return 0
	}
	tokens, anchored := meter.ContextTokens(a.ctx.Current.Messages)
	if !anchored {
		tokens += a.requestOverhead
	}
	return tokens
}

// requestInputTokens estimates the input size of the next main request: the
// anchored live context when context.json backs the run, otherwise the message
// estimate plus the system+tools overhead (task 036).
func (a *Agent) requestInputTokens() int {
	if a.ctx != nil {
		return a.liveContextTokens()
	}
	return meter.CountMessages(a.requestMessages()) + a.requestOverhead
}

// maybeCompact curates the context when it crosses the threshold. After
// repeated failures automatic curation pauses until the context grows by
// RetryGrowthTokens: every request boundary re-crosses the threshold, so
// without the pause a failing curation would be retried on every turn
// (task 025). While paused nothing is logged and no event is emitted, so the
// interface does not repeat the same failure line every round.
func (a *Agent) maybeCompact(ctx context.Context, reason string) error {
	if a.ctx == nil || a.compactor == nil {
		return nil
	}
	tokens := a.liveContextTokens()
	if a.curatePausedUntil > 0 {
		if tokens < a.curatePausedUntil {
			return nil
		}
		// The context grew enough to make another attempt worthwhile: the
		// failure streak ends here.
		a.curateFailures = 0
		a.curatePausedUntil = 0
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

// usageIsZero reports whether a usage record carries no counters at all. A
// provider error before any report leaves such a record, and it must not be
// added to the session totals or written to the journal.
func usageIsZero(usage pi.Usage) bool {
	return usage.Input == 0 && usage.Output == 0 && usage.CacheRead == 0 && usage.CacheWrite == 0 &&
		usage.TotalTokens == 0 && usage.Reasoning == 0
}

// recordCurationUsage bills one curation call. A failed curation still costs
// money, so its usage reaches the status line and max_cost_usd exactly like a
// successful one (Standards.md §7.2, task 025).
func (a *Agent) recordCurationUsage(usage pi.Usage) {
	if usageIsZero(usage) {
		return
	}
	if a.ctxMeter != nil {
		a.ctxMeter.Record(usage)
	}
	a.totalUsage = addUsage(a.totalUsage, usage)
}

// noteCurationFailure counts one failed curation and pauses automatic
// curation once maxConsecutiveCurationFailures is reached. It reports whether
// the failure left curation paused. The pause ends on /compact, on a
// successful curation, or when the context grows past the recorded threshold
// (task 025). ErrNothingToCurate and ErrNoCompactionNeeded are not failures:
// nothing was attempted and nothing was spent.
func (a *Agent) noteCurationFailure(err error) bool {
	if errors.Is(err, ctxstore.ErrNothingToCurate) || errors.Is(err, ctxstore.ErrNoCompactionNeeded) {
		return false
	}
	a.curateFailures++
	if a.curateFailures < maxConsecutiveCurationFailures {
		return false
	}
	if a.curatePausedUntil == 0 {
		// The threshold is recorded once: recomputing it on a manual retry
		// would keep pushing it forward and the pause would never end.
		a.curatePausedUntil = a.liveContextTokens() + a.options.Compaction.RetryGrowthTokens()
	}
	return true
}

// curationFailureUsage extracts the usage a failed curation already spent. A
// failure before the model call (archiving) carries none.
func curationFailureUsage(err error) (pi.Usage, pi.StopReason, bool) {
	var curationErr *ctxstore.CurationError
	if errors.As(err, &curationErr) {
		return curationErr.Usage, curationErr.StopReason, true
	}
	return pi.Usage{}, "", false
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
		// The call already spent tokens: bill them before reporting the
		// failure, so the totals and the journal tell the whole story.
		usage, stopReason, _ := curationFailureUsage(err)
		a.recordCurationUsage(usage)
		paused := a.noteCurationFailure(err)
		event := &CompactionEvent{
			Reason: reason, EstimatedTokens: estimated, Error: err.Error(), Paused: paused,
		}
		if !usageIsZero(usage) {
			event.Usage = &usage
		}
		a.emit(Event{Type: EventMemoryCurateFail, Compaction: event, Activity: ActivityWorking})
		a.recordCompactionJournal(usagePtr(usage), stopReason, duration, err)
		return err
	}
	if err := a.ctx.Replace(&ctxstore.Context{Version: ctxstore.Version, Messages: result.Messages}); err != nil {
		a.recordCurationUsage(result.Usage)
		paused := a.noteCurationFailure(err)
		event := &CompactionEvent{
			Reason: reason, TokensBefore: result.TokensBefore, TokensAfter: result.TokensAfter,
			Error: err.Error(), Paused: paused,
		}
		if !usageIsZero(result.Usage) {
			event.Usage = &result.Usage
		}
		a.emit(Event{Type: EventMemoryCurateFail, Compaction: event, Activity: ActivityWorking})
		a.recordCompactionJournal(&result.Usage, "", duration, err)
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
			// pi has no memory-page field, so Summary holds the pointer text
			// (which names the page) and pi resume renders it as readable
			// text. The page directory is resolved from {{MEMORY_DIR}} in the
			// system prompt, so no absolute path is stored (task 035).
			Summary:          result.Pointer,
			FirstKeptEntryID: a.firstKeptEntryID(kept),
			TokensBefore:     result.TokensBefore,
			Usage:            &result.Usage,
		}
		if err := a.session.Append(entry); err != nil {
			return err
		}
	}
	a.compacted = true
	// A successful curation ends the failure streak and releases the pause.
	a.curateFailures = 0
	a.curatePausedUntil = 0
	a.recordCompactionJournal(&result.Usage, "", duration, nil)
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

// usagePtr returns the usage record for the journal, or nil when nothing was
// spent so the line stays without a usage object.
func usagePtr(usage pi.Usage) *pi.Usage {
	if usageIsZero(usage) {
		return nil
	}
	return &usage
}

func (a *Agent) recordCompactionJournal(usage *pi.Usage, stopReason pi.StopReason, duration time.Duration, runErr error) {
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
	// A successful curation is complete by definition, so only failures carry
	// a stop reason (task 025).
	if stopReason != "" {
		entry.StopReason = string(stopReason)
	}
	if runErr != nil {
		entry.Error = runErr.Error()
	}
	_ = a.journal.Append(entry)
}

// errCurationTruncated reports a curation reply that does not end with the end
// marker: the model hit its output limit and the page is missing its tail, so
// it must not be written (task 025).
var errCurationTruncated = errors.New("memory curation was truncated")

// curationEndMarker is the last line the curation prompt requires. Its absence
// is the only reliable truncation signal: a proxy can report stop while the
// text still ends mid-sentence at the output token limit (task 025).
const curationEndMarker = "<!-- end -->"

// curate calls the current model without tools to write one memory page for
// the messages that are about to leave the context window. Every failure
// carries the usage the call already spent, so the caller can bill it.
func (a *Agent) curate(ctx context.Context, messages []pi.Message) (ctxstore.Curation, pi.Usage, error) {
	// The index is attached so the model can link the older pages instead of
	// dropping their pointers; a missing or unreadable index just means there
	// is nothing to link yet and is not an error (task 035).
	index := ""
	if a.options.MemoryDir != "" {
		if data, err := os.ReadFile(filepath.Join(a.options.MemoryDir, ctxstore.IndexName)); err == nil {
			index = string(data)
		}
	}
	prompt := buildCurationPrompt(messages, index)
	// The curation call has no tools; its input is the system prompt plus the
	// single user message (task 036).
	input := meter.Estimate(curationSystemPrompt) +
		meter.CountMessages([]pi.Message{pi.NewUserMessage(prompt)})
	request := provider.Request{
		Model:     a.options.Model,
		System:    curationSystemPrompt,
		Messages:  []pi.Message{pi.NewUserMessage(prompt)},
		Thinking:  provider.ThinkingOff,
		MaxTokens: clampMaxTokensToWindow(input, a.options.ContextWindow, a.options.Model.MaxTokens),
	}
	assistant, err := a.streamOnce(ctx, request, false)
	usage := pi.Usage{}
	if assistant.Usage != nil {
		usage = *assistant.Usage
	}
	stop := assistant.StopReason
	fail := func(err error) (ctxstore.Curation, pi.Usage, error) {
		return ctxstore.Curation{}, usage, &ctxstore.CurationError{Usage: usage, StopReason: stop, Err: err}
	}
	if err != nil {
		return fail(err)
	}
	detail := curationDetail(assistant)
	// A response cut off at the output token limit is truncated even when the
	// end marker happens to be present: the body may have lost its tail.
	if stop == pi.StopReasonLength {
		return fail(fmt.Errorf("%w: the reply hit the output token limit (%s)", errCurationTruncated, detail))
	}
	text := strings.TrimSpace(assistant.TextContent())
	if text == "" {
		// Reasoning models sometimes put the whole reply into thinking blocks
		// (observed against anthropic-messages proxies). Report what actually
		// came back so the failure is diagnosable instead of silent.
		return fail(fmt.Errorf("memory curation was empty (%s)", detail))
	}
	curation, err := parseCuration(text)
	if err != nil {
		return fail(fmt.Errorf("%w (%s)", err, detail))
	}
	return curation, usage, nil
}

// curationDetail describes a curation reply for failure messages.
func curationDetail(assistant pi.Message) string {
	detail := fmt.Sprintf("stop=%s text_blocks=%d thinking_blocks=%d",
		assistant.StopReason, countBlocks(assistant, pi.BlockText), countBlocks(assistant, pi.BlockThinking))
	if thinking := thinkingContent(assistant); thinking != "" {
		detail += fmt.Sprintf(" thinking_chars=%d", len(thinking))
	}
	if assistant.Usage != nil {
		detail += fmt.Sprintf(" out_tokens=%d", assistant.Usage.Output)
	}
	return detail
}

// curationSystemPrompt asks for a memory page instead of a summary. The page
// is not bound by the context window, so the model is told to preserve detail
// verbatim rather than compress it (README.md §6.4). The end marker is
// mandatory: it is the proof that the reply was not cut off by the output
// token limit (task 025).
const curationSystemPrompt = `You turn part of a coding session into one memory page so the work can continue ` +
	`with a smaller context. The page is stored on disk and can be read back later, so preserve detail ` +
	`verbatim instead of summarizing it: exact commands and their output, error messages, diffs, file ` +
	`paths, values, and the reasoning behind decisions. Do not call tools and do not continue the conversation. ` +
	`Reply in exactly this format, with no extra prose:\n\n` +
	`<!-- topic: <short kebab-case subject> -->\n` +
	`<!-- gist: <one line, at most 200 characters> -->\n` +
	`<page body in Markdown>\n` +
	`<!-- end -->\n\n` +
	`If the transcript above mentions an older page (a "[memory] ... offloaded to <page>.md" pointer) or the ` +
	`existing memory pages listed with this request include earlier pages, end the page body with a ` +
	`"## Earlier pages" section before the end marker. List each such page on its own line as ` +
	`"- [<page>.md](<page>.md) — <one-line description>", using the page name exactly as the pointer ` +
	`or the index spells it. Do not rewrite or drop the older pages, and keep every detail the transcript ` +
	`gives about them.\n\n` +
	`The last line must be exactly ` + "`<!-- end -->`" + `, after the page body. It is the only proof that the ` +
	`page was not cut off by the output limit; a reply without it is discarded.`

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

// buildCurationPrompt serializes the offloaded messages as a transcript. When
// the session already has memory pages, index carries memory/INDEX.md so the
// model can link them from the new page (task 035).
func buildCurationPrompt(messages []pi.Message, index string) string {
	var b strings.Builder
	if index = strings.TrimSpace(index); index != "" {
		b.WriteString("Existing memory pages (memory/INDEX.md):\n")
		b.WriteString(index)
		b.WriteString("\n\n")
	}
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
	// The body must end with the end marker; no marker at all, or text after
	// it, means the reply was cut off or kept going and is not a complete page
	// (task 025).
	if !strings.HasSuffix(curation.Body, curationEndMarker) {
		return ctxstore.Curation{}, fmt.Errorf("%w: the reply does not end with %s", errCurationTruncated, curationEndMarker)
	}
	curation.Body = strings.TrimSpace(strings.TrimSuffix(curation.Body, curationEndMarker))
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
