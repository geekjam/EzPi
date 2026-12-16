package agent

import (
	"context"
	"errors"
	"math/rand"
	"time"

	"github.com/geekjam/ezpi/internal/provider"
)

// RetryPolicy controls retries for rate-limit, transient, and network errors
// (Standards.md §5.2).
type RetryPolicy struct {
	Enabled    bool
	MaxRetries int
	BaseDelay  time.Duration
	MaxDelay   time.Duration
	// Rand supplies the ±10% jitter. It must be single-goroutine; tests seed
	// their own. A nil Rand uses the package rand source.
	Rand *rand.Rand
}

// defaultRetryBase is the documented starting backoff when the settings do not
// specify one.
const defaultRetryBase = 200 * time.Millisecond

// delay returns the backoff before the given retry attempt (0-based). A
// server-provided Retry-After takes precedence.
func (p RetryPolicy) delay(attempt int, retryAfter time.Duration) time.Duration {
	wait := retryAfter
	if wait <= 0 {
		base := p.BaseDelay
		if base <= 0 {
			base = defaultRetryBase
		}
		wait = base << attempt
	}
	if p.MaxDelay > 0 && wait > p.MaxDelay {
		wait = p.MaxDelay
	}
	return p.jitter(wait)
}

func (p RetryPolicy) jitter(wait time.Duration) time.Duration {
	if wait <= 0 {
		return 0
	}
	var fraction float64
	if p.Rand != nil {
		fraction = p.Rand.Float64()
	} else {
		fraction = rand.Float64()
	}
	// ±10%
	factor := 0.9 + 0.2*fraction
	return time.Duration(float64(wait) * factor)
}

// classifyRetry extracts retry metadata from a provider error.
func classifyRetry(err error) (reason string, status int, retryAfter time.Duration, retryable bool) {
	var providerErr *provider.Error
	if !errors.As(err, &providerErr) {
		return "", 0, 0, false
	}
	return string(providerErr.Kind), providerErr.Status, providerErr.RetryAfter, providerErr.Retryable()
}

// sleepContext waits for d unless the context is canceled first.
func sleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
