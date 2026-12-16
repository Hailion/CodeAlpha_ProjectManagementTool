package auth

import (
	"testing"
	"time"
)

func TestRateLimiterAllowsRequestsWithinLimit(t *testing.T) {
	limiter := NewRateLimiter()

	for i := 0; i < 3; i++ {
		if !limiter.Allow("client-1", 3, time.Minute) {
			t.Fatalf("request %d should have been allowed", i+1)
		}
	}
}

func TestRateLimiterRejectsRequestsOverLimit(t *testing.T) {
	limiter := NewRateLimiter()

	for i := 0; i < 3; i++ {
		limiter.Allow("client-1", 3, time.Minute)
	}

	if limiter.Allow("client-1", 3, time.Minute) {
		t.Fatal("request exceeding the limit should be rejected")
	}
}

func TestRateLimiterResetsAfterWindow(t *testing.T) {
	limiter := NewRateLimiter()

	now := time.Now()
	limiter.now = func() time.Time {
		return now
	}

	if !limiter.Allow("client-1", 1, time.Minute) {
		t.Fatal("first request should be allowed")
	}

	if limiter.Allow("client-1", 1, time.Minute) {
		t.Fatal("second request should be rejected")
	}

	now = now.Add(time.Minute)

	if !limiter.Allow("client-1", 1, time.Minute) {
		t.Fatal("request should be allowed after the window expires")
	}
}

func TestRateLimiterTracksKeysIndependently(t *testing.T) {
	limiter := NewRateLimiter()

	if !limiter.Allow("client-1", 1, time.Minute) {
		t.Fatal("first client should be allowed")
	}

	if !limiter.Allow("client-2", 1, time.Minute) {
		t.Fatal("second client should have an independent limit")
	}
}

func TestRateLimiterRejectsInvalidParameters(t *testing.T) {
	limiter := NewRateLimiter()

	tests := []struct {
		name   string
		key    string
		limit  int
		window time.Duration
	}{
		{"empty key", "", 5, time.Minute},
		{"zero limit", "client-1", 0, time.Minute},
		{"negative limit", "client-1", -1, time.Minute},
		{"zero window", "client-1", 5, 0},
		{"negative window", "client-1", 5, -time.Minute},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if limiter.Allow(tt.key, tt.limit, tt.window) {
				t.Fatal("invalid parameters should be rejected")
			}
		})
	}
}
