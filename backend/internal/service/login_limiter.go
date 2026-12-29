package service

import (
	"strings"
	"sync"
	"time"
)

const (
	loginFailureWindow      = 15 * time.Minute
	maxClientLoginFailures  = 5
	maxAccountLoginFailures = 20
)

type loginFailureEntry struct {
	count       int
	windowStart time.Time
}

type LoginLimiter struct {
	mu        sync.Mutex
	now       func() time.Time
	byClient  map[string]*loginFailureEntry
	byAccount map[string]*loginFailureEntry
}

func NewLoginLimiter() *LoginLimiter {
	return &LoginLimiter{
		now:       time.Now,
		byClient:  make(map[string]*loginFailureEntry),
		byAccount: make(map[string]*loginFailureEntry),
	}
}

func (l *LoginLimiter) RetryAfter(username, client string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	accountKey, clientKey := loginLimiterKeys(username, client)
	return maxDuration(
		limiterEntryRetryAfter(l.byClient[clientKey], maxClientLoginFailures, now),
		limiterEntryRetryAfter(l.byAccount[accountKey], maxAccountLoginFailures, now),
	)
}

func (l *LoginLimiter) RecordFailure(username, client string) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	accountKey, clientKey := loginLimiterKeys(username, client)
	l.byClient[clientKey] = incrementLoginFailure(l.byClient[clientKey], now)
	l.byAccount[accountKey] = incrementLoginFailure(l.byAccount[accountKey], now)
	if len(l.byClient)+len(l.byAccount) > 10000 {
		l.removeExpired(now)
	}
}

func (l *LoginLimiter) RecordSuccess(username, client string) {
	l.mu.Lock()
	defer l.mu.Unlock()

	accountKey, clientKey := loginLimiterKeys(username, client)
	delete(l.byClient, clientKey)
	delete(l.byAccount, accountKey)
}

func loginLimiterKeys(username, client string) (string, string) {
	account := strings.ToLower(strings.TrimSpace(username))
	client = strings.TrimSpace(client)
	return account, account + "|" + client
}

func incrementLoginFailure(entry *loginFailureEntry, now time.Time) *loginFailureEntry {
	if entry == nil || now.Sub(entry.windowStart) >= loginFailureWindow {
		return &loginFailureEntry{count: 1, windowStart: now}
	}
	entry.count++
	return entry
}

func limiterEntryRetryAfter(entry *loginFailureEntry, limit int, now time.Time) time.Duration {
	if entry == nil || entry.count < limit {
		return 0
	}
	remaining := loginFailureWindow - now.Sub(entry.windowStart)
	if remaining <= 0 {
		return 0
	}
	return remaining
}

func (l *LoginLimiter) removeExpired(now time.Time) {
	for key, entry := range l.byClient {
		if now.Sub(entry.windowStart) >= loginFailureWindow {
			delete(l.byClient, key)
		}
	}
	for key, entry := range l.byAccount {
		if now.Sub(entry.windowStart) >= loginFailureWindow {
			delete(l.byAccount, key)
		}
	}
	if len(l.byClient) > 10000 {
		l.byClient = make(map[string]*loginFailureEntry)
	}
	if len(l.byAccount) > 10000 {
		l.byAccount = make(map[string]*loginFailureEntry)
	}
}

func maxDuration(a, b time.Duration) time.Duration {
	if a > b {
		return a
	}
	return b
}
