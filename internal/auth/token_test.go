package auth

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func testTokenManager(t *testing.T) *TokenManager {
	t.Helper()

	manager, err := NewTokenManager(
		[]byte("01234567890123456789012345678901"),
		"codealpha-project-management-tool",
		15*time.Minute,
	)
	if err != nil {
		t.Fatalf("create token manager: %v", err)
	}

	return manager
}

func TestNewTokenManagerRejectsInvalidConfiguration(t *testing.T) {
	tests := []struct {
		name   string
		secret []byte
		issuer string
		ttl    time.Duration
	}{
		{
			name:   "short secret",
			secret: []byte("short"),
			issuer: "project-management-tool",
			ttl:    15 * time.Minute,
		},
		{
			name:   "empty issuer",
			secret: []byte(strings.Repeat("a", 32)),
			issuer: "",
			ttl:    15 * time.Minute,
		},
		{
			name:   "zero lifetime",
			secret: []byte(strings.Repeat("a", 32)),
			issuer: "project-management-tool",
			ttl:    0,
		},
		{
			name:   "excessive lifetime",
			secret: []byte(strings.Repeat("a", 32)),
			issuer: "project-management-tool",
			ttl:    25 * time.Hour,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewTokenManager(
				tc.secret,
				tc.issuer,
				tc.ttl,
			)

			if err == nil {
				t.Fatal("expected configuration error")
			}
		})
	}
}

func TestTokenManagerIssueAndValidate(t *testing.T) {
	manager := testTokenManager(t)

	token, expiresAt, err := manager.Issue(
		42,
		"User@Example.com",
	)
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}

	if token == "" {
		t.Fatal("expected a signed token")
	}

	if !expiresAt.After(time.Now()) {
		t.Fatal("expected expiration to be in the future")
	}

	claims, err := manager.Validate(token)
	if err != nil {
		t.Fatalf("validate token: %v", err)
	}

	if claims.Subject != "42" {
		t.Errorf("expected subject 42, got %q", claims.Subject)
	}

	if claims.Email != "user@example.com" {
		t.Errorf("expected normalized email, got %q", claims.Email)
	}

	if claims.Issuer != "codealpha-project-management-tool" {
		t.Errorf("unexpected issuer: %q", claims.Issuer)
	}
}

func TestTokenManagerRejectsInvalidUser(t *testing.T) {
	manager := testTokenManager(t)

	tests := []struct {
		name  string
		id    int64
		email string
	}{
		{name: "zero ID", id: 0, email: "user@example.com"},
		{name: "negative ID", id: -1, email: "user@example.com"},
		{name: "empty email", id: 1, email: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := manager.Issue(tc.id, tc.email)

			if err == nil {
				t.Fatal("expected token issuance to fail")
			}
		})
	}
}

func TestTokenManagerRejectsTamperedToken(t *testing.T) {
	manager := testTokenManager(t)

	token, _, err := manager.Issue(42, "user@example.com")
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}

	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("expected JWT to contain 3 parts, got %d", len(parts))
	}

	// Modify the payload while keeping the original signature.
	parts[1] = parts[1][:len(parts[1])-1] +
		map[bool]string{true: "A", false: "B"}[parts[1][len(parts[1])-1] != 'A']

	tampered := strings.Join(parts, ".")

	_, err = manager.Validate(tampered)

	if !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("expected ErrInvalidToken, got %v", err)
	}
}

func TestTokenManagerRejectsTokenSignedWithDifferentSecret(t *testing.T) {
	first := testTokenManager(t)

	second, err := NewTokenManager(
		[]byte("abcdefghijklmnopqrstuvwxyz123456"),
		"codealpha-project-management-tool",
		15*time.Minute,
	)
	if err != nil {
		t.Fatalf("create second manager: %v", err)
	}

	token, _, err := first.Issue(42, "user@example.com")
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}

	_, err = second.Validate(token)

	if !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("expected ErrInvalidToken, got %v", err)
	}
}

func TestTokenManagerRejectsDifferentIssuer(t *testing.T) {
	first := testTokenManager(t)

	second, err := NewTokenManager(
		[]byte("01234567890123456789012345678901"),
		"different-issuer",
		15*time.Minute,
	)
	if err != nil {
		t.Fatalf("create second manager: %v", err)
	}

	token, _, err := first.Issue(42, "user@example.com")
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}

	_, err = second.Validate(token)

	if !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("expected ErrInvalidToken, got %v", err)
	}
}
