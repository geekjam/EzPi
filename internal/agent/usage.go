package agent

import (
	"crypto/sha256"
	"encoding/json"

	"github.com/cnjam/ezpi/internal/meter"
	"github.com/cnjam/ezpi/internal/pi"
	"github.com/cnjam/ezpi/internal/provider"
)

// contextUsage is a checkpoint of one accepted model request: the real input
// token count reported by the provider plus a fingerprint of everything the
// count covers (the prefix of the request messages and the request shape).
// While the fingerprint still matches, the context size is the real count plus
// an estimate of the messages appended after it — the same calibration
// FreeHand applies in runtime/compaction.py (context_tokens/usage_checkpoint).
type contextUsage struct {
	tokens  int
	count   int
	prefix  [sha256.Size]byte
	request [sha256.Size]byte
	// cachedGeneration/cachedCount memoize the last prefix check. Between
	// rewrites the context only grows at the tail, so the window [0,count)
	// stays byte-identical and the full hash runs once per generation.
	cachedGeneration uint64
	cachedCount      int
	cachedValid      bool
}

// rememberContextUsage records the real token count of a request the provider
// accepted. Only successful calls count: a failed request never reached the
// model, so its usage is no baseline.
func (a *Agent) rememberContextUsage(messages []pi.Message, request provider.Request, usage pi.Usage) {
	total := usage.Input + usage.CacheRead + usage.CacheWrite
	if total <= 0 || len(messages) == 0 {
		return
	}
	a.ctxUsage = contextUsage{
		tokens:  total,
		count:   len(messages),
		prefix:  fingerprintMessages(messages),
		request: a.requestFingerprint(request),
	}
}

// contextTokens returns the best current estimate of the next request's input
// tokens. When a real measurement still covers the live prefix it is used as
// the baseline and only the appended tail is estimated; otherwise the whole
// message list is estimated (the pre-checkpoint behavior).
func (a *Agent) contextTokens() int {
	messages := a.requestMessages()
	total := meter.CountMessages(messages)
	if a.ctxUsage.tokens <= 0 || a.ctxUsage.count > len(messages) {
		return total
	}
	if a.ctxUsage.request != a.requestFingerprint(a.nextRequest(messages)) {
		return total
	}
	generation, cacheable := a.contextGeneration()
	if !a.ctxUsage.prefixMatches(messages, generation, cacheable) {
		return total
	}
	return a.ctxUsage.tokens + meter.CountMessages(messages[a.ctxUsage.count:])
}

// contextGeneration identifies the live message list. It changes when the whole
// list is replaced, never when a message is appended. cacheable is false for
// runs without context.json: nothing tracks those messages, so the prefix must
// be hashed every time.
func (a *Agent) contextGeneration() (generation uint64, cacheable bool) {
	if a.ctx == nil {
		return 0, false
	}
	return a.ctx.Generation(), true
}

// prefixMatches reports whether the messages still start with the measured
// prefix. The answer is memoized on the context generation: appending at the
// tail keeps the window identical, so the full hash runs once per rewrite
// instead of once per request. History-only runs (no context.json) always
// hash, since nothing tracks their generation.
func (u *contextUsage) prefixMatches(messages []pi.Message, generation uint64, cacheable bool) bool {
	if u.count > len(messages) {
		return false
	}
	if cacheable && u.cachedValid && u.cachedGeneration == generation && u.cachedCount == u.count {
		return true
	}
	if fingerprintMessages(messages[:u.count]) != u.prefix {
		return false
	}
	if cacheable {
		u.cachedGeneration = generation
		u.cachedCount = u.count
		u.cachedValid = true
	}
	return true
}

func (a *Agent) nextRequest(messages []pi.Message) provider.Request {
	return provider.Request{
		Model:     a.options.Model,
		System:    a.options.System,
		Messages:  messages,
		Tools:     a.options.Tools.Specs(),
		Thinking:  a.options.Thinking,
		MaxTokens: a.options.Model.MaxTokens,
	}
}

// requestFingerprint covers everything besides the message list that changes
// the tokenizer's count: the model, the system prompt, and the tool schemas.
func (a *Agent) requestFingerprint(request provider.Request) [sha256.Size]byte {
	shape := struct {
		Model    string
		System   string
		Thinking string
		MaxToken int
		Tools    any
	}{
		Model:    request.Model.ID,
		System:   request.System,
		Thinking: string(request.Thinking),
		MaxToken: request.MaxTokens,
		Tools:    request.Tools,
	}
	data, err := json.Marshal(shape)
	if err != nil {
		return [sha256.Size]byte{}
	}
	return sha256.Sum256(data)
}

func fingerprintMessages(messages []pi.Message) [sha256.Size]byte {
	data, err := json.Marshal(messages)
	if err != nil {
		return [sha256.Size]byte{}
	}
	return sha256.Sum256(data)
}
