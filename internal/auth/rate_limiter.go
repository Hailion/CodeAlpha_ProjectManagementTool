package auth

import (
	"sync"
	"time"
)

const maxRateLimitEntries = 10_000

type rateLimitEntry struct {
	count       int
	windowStart time.Time
	window      time.Duration
}

type RateLimiter struct {
	mu      sync.Mutex
	entries map[string]rateLimitEntry
	now     func() time.Time
	checks  uint64
}

func NewRateLimiter() *RateLimiter {
	return &RateLimiter{
		entries: make(map[string]rateLimitEntry),
		now:     time.Now,
	}
}

// Allow permits a request when the key has not exceeded its limit
// within the specified fixed time window.
func (l *RateLimiter) Allow(
	key string,
	limit int,
	window time.Duration,
) bool {
	if key == "" || limit <= 0 || window <= 0 {
		return false
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()

	l.checks++
	if l.checks%256 == 0 {
		l.cleanup(now)
	}

	entry, exists := l.entries[key]

	if exists && now.Sub(entry.windowStart) >= entry.window {
		delete(l.entries, key)
		exists = false
	}

	if !exists {
		if len(l.entries) >= maxRateLimitEntries {
			l.cleanup(now)
		}

		if len(l.entries) >= maxRateLimitEntries {
			return false
		}

		l.entries[key] = rateLimitEntry{
			count:       1,
			windowStart: now,
			window:      window,
		}
		return true
	}

	if entry.count >= limit {
		return false
	}

	entry.count++
	l.entries[key] = entry

	return true
}

func (l *RateLimiter) cleanup(now time.Time) {
	for key, entry := range l.entries {
		if now.Sub(entry.windowStart) >= entry.window {
			delete(l.entries, key)
		}
	}
}
