package config

import (
	"encoding/base64"
	"testing"
)

func TestLoadAppConfig(t *testing.T) {
	validSecret := base64.StdEncoding.EncodeToString(make([]byte, 32))
	validEncryptionKey := base64.StdEncoding.EncodeToString(make([]byte, 32))

	tests := []struct {
		name        string
		environment string
		baseURL     string
		wantError   bool
		wantBaseURL string
	}{
		{
			name:        "development HTTP",
			environment: "development",
			baseURL:     "http://localhost:8080",
			wantBaseURL: "http://localhost:8080",
		},
		{
			name:        "production HTTPS",
			environment: "production",
			baseURL:     "https://api.example.com",
			wantBaseURL: "https://api.example.com",
		},
		{
			name:        "normalizes environment and trailing slash",
			environment: " PRODUCTION ",
			baseURL:     "https://api.example.com/",
			wantBaseURL: "https://api.example.com",
		},
		{
			name:        "rejects unsupported environment",
			environment: "staging",
			baseURL:     "https://api.example.com",
			wantError:   true,
		},
		{
			name:        "rejects empty base URL",
			environment: "development",
			baseURL:     "",
			wantError:   true,
		},
		{
			name:        "rejects relative URL",
			environment: "development",
			baseURL:     "/api",
			wantError:   true,
		},
		{
			name:        "rejects production HTTP",
			environment: "production",
			baseURL:     "http://api.example.com",
			wantError:   true,
		},
		{
			name:        "rejects unsupported scheme",
			environment: "development",
			baseURL:     "ftp://api.example.com",
			wantError:   true,
		},
		{
			name:        "rejects URL credentials",
			environment: "development",
			baseURL:     "http://user:pass@localhost:8080",
			wantError:   true,
		},
		{
			name:        "rejects query parameters",
			environment: "development",
			baseURL:     "http://localhost:8080?token=abc",
			wantError:   true,
		},
		{
			name:        "rejects URL fragment",
			environment: "development",
			baseURL:     "http://localhost:8080#section",
			wantError:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := LoadAppConfig(
				tt.environment,
				tt.baseURL,
				validSecret,
				validEncryptionKey,
			)

			if tt.wantError {
				if err == nil {
					t.Fatal("expected an error, got nil")
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if got.Environment != "development" &&
				got.Environment != "production" {
				t.Errorf("unexpected environment: %q", got.Environment)
			}

			if got.BaseURL != tt.wantBaseURL {
				t.Errorf(
					"BaseURL = %q, want %q",
					got.BaseURL,
					tt.wantBaseURL,
				)
			}
		})
	}
}

func TestLoadAppConfigRejectsInvalidRateLimitSecret(t *testing.T) {
	validEncryptionKey := base64.StdEncoding.EncodeToString(make([]byte, 32))

	tests := []struct {
		name   string
		secret string
	}{
		{name: "empty secret", secret: ""},
		{name: "invalid base64", secret: "not-valid-base64!"},
		{
			name:   "secret too short",
			secret: base64.StdEncoding.EncodeToString(make([]byte, 16)),
		},
		{
			name:   "secret too long",
			secret: base64.StdEncoding.EncodeToString(make([]byte, 64)),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := LoadAppConfig(
				"development",
				"http://localhost:8080",
				tt.secret,
				validEncryptionKey,
			)

			if err == nil {
				t.Fatal("expected invalid rate-limit secret to be rejected")
			}
		})
	}
}

func TestLoadAppConfigDecodesRateLimitSecret(t *testing.T) {
	secret := make([]byte, 32)
	encodedSecret := base64.StdEncoding.EncodeToString(secret)
	validEncryptionKey := base64.StdEncoding.EncodeToString(make([]byte, 32))

	got, err := LoadAppConfig(
		"development",
		"http://localhost:8080",
		encodedSecret,
		validEncryptionKey,
	)
	if err != nil {
		t.Fatalf("expected valid configuration, got error: %v", err)
	}

	if len(got.RateLimitSecret) != 32 {
		t.Fatalf(
			"expected decoded secret length 32, got %d",
			len(got.RateLimitSecret),
		)
	}
}

func TestLoadAppConfigRejectsInvalidOutboxEncryptionKey(t *testing.T) {
	validSecret := base64.StdEncoding.EncodeToString(make([]byte, 32))

	tests := []struct {
		name string
		key  string
	}{
		{name: "empty key", key: ""},
		{name: "invalid base64", key: "not-valid-base64!"},
		{
			name: "key too short",
			key:  base64.StdEncoding.EncodeToString(make([]byte, 16)),
		},
		{
			name: "key too long",
			key:  base64.StdEncoding.EncodeToString(make([]byte, 64)),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := LoadAppConfig(
				"development",
				"http://localhost:8080",
				validSecret,
				tt.key,
			)

			if err == nil {
				t.Fatal("expected invalid outbox encryption key to be rejected")
			}
		})
	}
}

func TestLoadAppConfigDecodesOutboxEncryptionKey(t *testing.T) {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}

	encodedKey := base64.StdEncoding.EncodeToString(key)
	validSecret := base64.StdEncoding.EncodeToString(make([]byte, 32))

	got, err := LoadAppConfig(
		"development",
		"http://localhost:8080",
		validSecret,
		encodedKey,
	)
	if err != nil {
		t.Fatalf("expected valid configuration, got error: %v", err)
	}

	if len(got.OutboxEncryptionKey) != 32 {
		t.Fatalf(
			"expected decoded encryption key length 32, got %d",
			len(got.OutboxEncryptionKey),
		)
	}

	for i := range key {
		if got.OutboxEncryptionKey[i] != key[i] {
			t.Fatalf("decoded encryption key differs at byte %d", i)
		}
	}
}
