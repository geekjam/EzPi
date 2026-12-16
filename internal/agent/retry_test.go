package agent

import (
	"errors"
	"math/rand"
	"net/http"
	"testing"
	"time"

	"github.com/geekjam/ezpi/internal/provider"
)

func TestRetryDelay(t *testing.T) {
	policy := RetryPolicy{
		BaseDelay: 100 * time.Millisecond,
		MaxDelay:  time.Second,
		Rand:      rand.New(rand.NewSource(1)),
	}
	first := policy.delay(0, 0)
	if first < 90*time.Millisecond || first > 110*time.Millisecond {
		t.Errorf("first delay = %v", first)
	}
	second := policy.delay(1, 0)
	if second < 180*time.Millisecond || second > 220*time.Millisecond {
		t.Errorf("second delay = %v", second)
	}
	capped := policy.delay(0, 5*time.Second)
	if capped < 900*time.Millisecond || capped > 1100*time.Millisecond {
		t.Errorf("capped delay = %v", capped)
	}
	zero := policy.delay(0, 0)
	if zero <= 0 {
		t.Errorf("delay must be positive")
	}
}

func TestClassifyRetry(t *testing.T) {
	tests := []struct {
		err       error
		retryable bool
		kind      string
	}{
		{&provider.Error{Kind: provider.ErrorRateLimit}, true, "rate_limit"},
		{&provider.Error{Kind: provider.ErrorTransient}, true, "transient"},
		{&provider.Error{Kind: provider.ErrorNetwork}, true, "network"},
		{&provider.Error{Kind: provider.ErrorAuth}, false, "auth"},
		{&provider.Error{Kind: provider.ErrorInvalidRequest}, false, "invalid_request"},
		{&provider.Error{Kind: provider.ErrorQuota}, false, "quota"},
		{&provider.Error{Kind: provider.ErrorContextOverflow}, false, "context_overflow"},
		{errors.New("plain"), false, ""},
	}
	for _, test := range tests {
		kind, _, _, retryable := classifyRetry(test.err)
		if retryable != test.retryable || kind != test.kind {
			t.Errorf("classifyRetry(%v) = %q, %v", test.err, kind, retryable)
		}
	}
}

func TestRetryAfterFrom(t *testing.T) {
	if got := provider.RetryAfterFrom("2", time.Now()); got != 2*time.Second {
		t.Errorf("seconds = %v", got)
	}
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	date := now.Add(30 * time.Second).Format(http.TimeFormat)
	if got := provider.RetryAfterFrom(date, now); got < 29*time.Second || got > 31*time.Second {
		t.Errorf("http date = %v", got)
	}
	if got := provider.RetryAfterFrom("-1", now); got != 0 {
		t.Errorf("negative = %v", got)
	}
	if got := provider.RetryAfterFrom("not-a-date", now); got != 0 {
		t.Errorf("garbage = %v", got)
	}
}

func TestClassifyHTTP(t *testing.T) {
	now := time.Now()
	if err := provider.ClassifyHTTP(401, `{"error":{"message":"bad key"}}`, 0); err.Kind != provider.ErrorAuth {
		t.Errorf("401 = %v", err.Kind)
	}
	if err := provider.ClassifyHTTP(429, "", 2*time.Second); err.Kind != provider.ErrorRateLimit || err.RetryAfter != 2*time.Second {
		t.Errorf("429 = %+v", err)
	}
	if err := provider.ClassifyHTTP(500, "overloaded", 0); err.Kind != provider.ErrorTransient {
		t.Errorf("500 = %v", err.Kind)
	}
	if err := provider.ClassifyHTTP(400, `{"error":{"message":"prompt is too long"}}`, 0); err.Kind != provider.ErrorContextOverflow {
		t.Errorf("overflow = %v", err.Kind)
	}
	if err := provider.ClassifyHTTP(400, `{"error":{"message":"unknown model"}}`, 0); err.Kind != provider.ErrorInvalidRequest {
		t.Errorf("invalid = %v", err.Kind)
	}
	if err := provider.ClassifyHTTP(402, "insufficient_quota", 0); err.Kind != provider.ErrorQuota {
		t.Errorf("quota = %v", err.Kind)
	}
	_ = now
}
