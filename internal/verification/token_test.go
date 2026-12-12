package verification

import (
	"testing"
)

func TestGenerateToken(t *testing.T) {
	rawToken, tokenHash, err := GenerateToken()

	if err != nil {
		t.Fatalf("GenerateToken() error = %v", err)
	}

	if rawToken == "" {
		t.Fatal("expected a non-empty raw token")
	}

	if len(tokenHash) != 64 {
		t.Fatalf("expected a 64-character SHA-256 hash, got %d", len(tokenHash))
	}

	if rawToken == tokenHash {
		t.Fatal("raw token must not equal stored hash")
	}

	recalculatedHash, err := HashToken(rawToken)
	if err != nil {
		t.Fatalf("HashToken() error = %v", err)
	}

	if recalculatedHash != tokenHash {
		t.Fatal("generated token hash does not match recalculated hash")
	}
}

func TestGenerateTokenProducesUniqueTokens(t *testing.T) {
	firstToken, _, err := GenerateToken()
	if err != nil {
		t.Fatal(err)
	}

	secondToken, _, err := GenerateToken()
	if err != nil {
		t.Fatal(err)
	}

	if firstToken == secondToken {
		t.Fatal("expected independently generated tokens to differ")
	}
}

func TestHashTokenRejectsInvalidTokens(t *testing.T) {
	tests := []struct {
		name  string
		token string
	}{
		{name: "empty token", token: ""},
		{name: "invalid encoding", token: "not a valid token!"},
		{name: "too short", token: "YWJj"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := HashToken(test.token)

			if err == nil {
				t.Fatal("expected invalid token to be rejected")
			}
		})
	}
}
