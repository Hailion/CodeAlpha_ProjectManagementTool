package email

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

const (
	payloadVersion byte = 1
	payloadAAD          = "email-outbox:v1"
)

// VerificationEmailPayload contains the sensitive data required
// to deliver a verification email.
type VerificationEmailPayload struct {
	Recipient       string `json:"recipient"`
	FirstName       string `json:"first_name"`
	VerificationURL string `json:"verification_url"`
}

// EncryptVerificationPayload serializes and encrypts a verification
// email payload using AES-256-GCM.
//
// Format: version byte || nonce || authenticated ciphertext.
func EncryptVerificationPayload(
	key []byte,
	payload VerificationEmailPayload,
) ([]byte, error) {
	if len(key) != 32 {
		return nil, errors.New("outbox encryption key must be exactly 32 bytes")
	}

	if err := validateVerificationPayload(payload); err != nil {
		return nil, err
	}

	plaintext, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal verification payload: %w", err)
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("create AES cipher: %w", err)
	}

	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("create GCM cipher: %w", err)
	}

	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("generate encryption nonce: %w", err)
	}

	ciphertext := gcm.Seal(
		nil,
		nonce,
		plaintext,
		[]byte(payloadAAD),
	)

	result := make([]byte, 1+len(nonce)+len(ciphertext))
	result[0] = payloadVersion

	copy(result[1:], nonce)
	copy(result[1+len(nonce):], ciphertext)

	return result, nil
}

// DecryptVerificationPayload authenticates and decrypts a stored
// verification email payload.
func DecryptVerificationPayload(
	key []byte,
	encrypted []byte,
) (VerificationEmailPayload, error) {
	if len(key) != 32 {
		return VerificationEmailPayload{}, errors.New(
			"outbox encryption key must be exactly 32 bytes",
		)
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return VerificationEmailPayload{}, fmt.Errorf(
			"create AES cipher: %w",
			err,
		)
	}

	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return VerificationEmailPayload{}, fmt.Errorf(
			"create GCM cipher: %w",
			err,
		)
	}

	minimumLength := 1 + gcm.NonceSize() + gcm.Overhead()
	if len(encrypted) < minimumLength {
		return VerificationEmailPayload{}, errors.New(
			"encrypted verification payload is too short",
		)
	}

	if encrypted[0] != payloadVersion {
		return VerificationEmailPayload{}, errors.New(
			"unsupported encrypted verification payload version",
		)
	}

	nonceStart := 1
	nonceEnd := nonceStart + gcm.NonceSize()

	nonce := encrypted[nonceStart:nonceEnd]
	ciphertext := encrypted[nonceEnd:]

	plaintext, err := gcm.Open(
		nil,
		nonce,
		ciphertext,
		[]byte(payloadAAD),
	)
	if err != nil {
		return VerificationEmailPayload{}, errors.New(
			"unable to authenticate or decrypt verification payload",
		)
	}

	decoder := json.NewDecoder(bytes.NewReader(plaintext))
	decoder.DisallowUnknownFields()

	var payload VerificationEmailPayload
	if err := decoder.Decode(&payload); err != nil {
		return VerificationEmailPayload{}, errors.New(
			"invalid decrypted verification payload",
		)
	}

	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return VerificationEmailPayload{}, errors.New(
			"decrypted verification payload contains extra data",
		)
	}

	if err := validateVerificationPayload(payload); err != nil {
		return VerificationEmailPayload{}, errors.New(
			"decrypted verification payload is invalid",
		)
	}

	return payload, nil
}

func validateVerificationPayload(
	payload VerificationEmailPayload,
) error {
	if strings.TrimSpace(payload.Recipient) == "" {
		return errors.New("verification email recipient is required")
	}

	if strings.TrimSpace(payload.VerificationURL) == "" {
		return errors.New("verification URL is required")
	}

	return nil
}
