package service

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestLoginLimiterBlocksByAccountAndClient(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	limiter := NewLoginLimiter()
	limiter.now = func() time.Time { return now }

	for i := 0; i < maxClientLoginFailures-1; i++ {
		limiter.RecordFailure("Alice", "192.0.2.1")
		if retry := limiter.RetryAfter("alice", "192.0.2.1"); retry != 0 {
			t.Fatalf("unexpected block after %d failures: %s", i+1, retry)
		}
	}
	limiter.RecordFailure("alice", "192.0.2.1")
	if retry := limiter.RetryAfter("ALICE", "192.0.2.1"); retry < loginFailureWindow-time.Second {
		t.Fatalf("blocked duration = %s, want about %s", retry, loginFailureWindow)
	}
	if retry := limiter.RetryAfter("alice", "192.0.2.2"); retry != 0 {
		t.Fatalf("different client should not inherit client block: %s", retry)
	}

	limiter.RecordSuccess("alice", "192.0.2.1")
	if retry := limiter.RetryAfter("alice", "192.0.2.1"); retry != 0 {
		t.Fatalf("successful login should clear failures: %s", retry)
	}
}

func TestLoginLimiterGlobalAccountLimitAndExpiry(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	limiter := NewLoginLimiter()
	limiter.now = func() time.Time { return now }

	for i := 0; i < maxAccountLoginFailures; i++ {
		limiter.RecordFailure("alice", "client-"+strconv.Itoa(i))
	}
	if retry := limiter.RetryAfter("alice", "203.0.113.99"); retry == 0 {
		t.Fatal("distributed failures should trigger account limit")
	}

	now = now.Add(loginFailureWindow)
	if retry := limiter.RetryAfter("alice", "203.0.113.99"); retry != 0 {
		t.Fatalf("expired block should clear: %s", retry)
	}
}

func TestValidatePassword(t *testing.T) {
	if err := ValidatePassword("1234567890"); err != nil {
		t.Fatalf("valid password rejected: %v", err)
	}
	for _, password := range []string{"", "   ", "123456789", strings.Repeat("a", 73)} {
		if err := ValidatePassword(password); err == nil {
			t.Errorf("weak or oversized password accepted: %q", password)
		}
	}
}
