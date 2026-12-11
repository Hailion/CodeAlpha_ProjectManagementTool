package verification

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
)

const tokenBytes = 32

// GenerateToken creates a cryptographically secure verification token.
// The raw token is returned for email delivery.
// Only its hash should be stored in the database.
func GenerateToken() (string, string, error) {
	randomBytes := make([]byte, tokenBytes)

	if _, err := rand.Read(randomBytes); err != nil {
		return "", "", fmt.Errorf("generate verification token: %w", err)
	}

	rawToken := base64.RawURLEncoding.EncodeToString(randomBytes)
	tokenHash := hashBytes(randomBytes)

	return rawToken, tokenHash, nil
}

// HashToken validates and hashes a URL-safe verification token.
func HashToken(rawToken string) (string, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(rawToken)
	if err != nil {
		return "", fmt.Errorf("invalid verification token")
	}

	if len(decoded) != tokenBytes {
		return "", fmt.Errorf("invalid verification token")
	}

	return hashBytes(decoded), nil
}

func hashBytes(value []byte) string {
	sum := sha256.Sum256(value)
	return hex.EncodeToString(sum[:])
}
