package email

import (
	"bytes"
	"testing"
)

func testEncryptionKey() []byte {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	return key
}

func testVerificationPayload() VerificationEmailPayload {
	return VerificationEmailPayload{
		Recipient:       "user@example.com",
		FirstName:       "Test User",
		VerificationURL: "https://example.com/verify-email?token=secret-token",
	}
}

func TestEncryptAndDecryptVerificationPayload(t *testing.T) {
	key := testEncryptionKey()
	original := testVerificationPayload()

	encrypted, err := EncryptVerificationPayload(key, original)
	if err != nil {
		t.Fatalf("encrypt payload: %v", err)
	}

	decrypted, err := DecryptVerificationPayload(key, encrypted)
	if err != nil {
		t.Fatalf("decrypt payload: %v", err)
	}

	if decrypted != original {
		t.Fatalf("decrypted payload = %+v, want %+v", decrypted, original)
	}

	if bytes.Contains(encrypted, []byte(original.Recipient)) {
		t.Fatal("encrypted payload contains plaintext recipient")
	}

	if bytes.Contains(encrypted, []byte(original.VerificationURL)) {
		t.Fatal("encrypted payload contains plaintext verification URL")
	}
}

func TestEncryptVerificationPayloadUsesFreshNonce(t *testing.T) {
	key := testEncryptionKey()
	payload := testVerificationPayload()

	first, err := EncryptVerificationPayload(key, payload)
	if err != nil {
		t.Fatalf("first encryption: %v", err)
	}

	second, err := EncryptVerificationPayload(key, payload)
	if err != nil {
		t.Fatalf("second encryption: %v", err)
	}

	if bytes.Equal(first, second) {
		t.Fatal("encrypting the same payload twice produced identical ciphertext")
	}
}

func TestDecryptVerificationPayloadRejectsTampering(t *testing.T) {
	key := testEncryptionKey()

	encrypted, err := EncryptVerificationPayload(
		key,
		testVerificationPayload(),
	)
	if err != nil {
		t.Fatalf("encrypt payload: %v", err)
	}

	tampered := append([]byte(nil), encrypted...)
	tampered[len(tampered)-1] ^= 0x01

	_, err = DecryptVerificationPayload(key, tampered)
	if err == nil {
		t.Fatal("expected tampered ciphertext to be rejected")
	}
}

func TestDecryptVerificationPayloadRejectsWrongKey(t *testing.T) {
	encrypted, err := EncryptVerificationPayload(
		testEncryptionKey(),
		testVerificationPayload(),
	)
	if err != nil {
		t.Fatalf("encrypt payload: %v", err)
	}

	wrongKey := bytes.Repeat([]byte{0xA5}, 32)

	_, err = DecryptVerificationPayload(wrongKey, encrypted)
	if err == nil {
		t.Fatal("expected decryption with wrong key to fail")
	}
}

func TestDecryptVerificationPayloadRejectsInvalidVersion(t *testing.T) {
	encrypted, err := EncryptVerificationPayload(
		testEncryptionKey(),
		testVerificationPayload(),
	)
	if err != nil {
		t.Fatalf("encrypt payload: %v", err)
	}

	encrypted[0] = 99

	_, err = DecryptVerificationPayload(testEncryptionKey(), encrypted)
	if err == nil {
		t.Fatal("expected unsupported version to be rejected")
	}
}

func TestDecryptVerificationPayloadRejectsTruncatedData(t *testing.T) {
	_, err := DecryptVerificationPayload(
		testEncryptionKey(),
		[]byte{payloadVersion},
	)
	if err == nil {
		t.Fatal("expected truncated ciphertext to be rejected")
	}
}

func TestEncryptVerificationPayloadRejectsInvalidKey(t *testing.T) {
	tests := []struct {
		name string
		key  []byte
	}{
		{name: "empty key", key: nil},
		{name: "short key", key: make([]byte, 16)},
		{name: "long key", key: make([]byte, 64)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := EncryptVerificationPayload(
				tt.key,
				testVerificationPayload(),
			)
			if err == nil {
				t.Fatal("expected invalid key to be rejected")
			}
		})
	}
}

func TestEncryptVerificationPayloadRejectsMissingRequiredFields(t *testing.T) {
	tests := []struct {
		name    string
		payload VerificationEmailPayload
	}{
		{
			name: "missing recipient",
			payload: VerificationEmailPayload{
				VerificationURL: "https://example.com/verify",
			},
		},
		{
			name: "missing verification URL",
			payload: VerificationEmailPayload{
				Recipient: "user@example.com",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := EncryptVerificationPayload(
				testEncryptionKey(),
				tt.payload,
			)
			if err == nil {
				t.Fatal("expected invalid payload to be rejected")
			}
		})
	}
}
