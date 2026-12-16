package verification

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/hailion/codealpha-project-management-tool/internal/email"
	"github.com/jackc/pgx/v5"
)

type mockTokenRepository struct {
	issuedUserID     int64
	issuedHash       string
	expiresAt        time.Time
	encryptedPayload []byte
	consumedHash     string
	consumeID        int64
	issueErr         error
	consumeErr       error
}

func (m *mockTokenRepository) Issue(
	_ context.Context,
	userID int64,
	tokenHash string,
	expiresAt time.Time,
	encryptedPayload []byte,
) error {
	m.issuedUserID = userID
	m.issuedHash = tokenHash
	m.expiresAt = expiresAt
	m.encryptedPayload = append([]byte(nil), encryptedPayload...)
	return m.issueErr
}

func (m *mockTokenRepository) IssueTx(
	_ context.Context,
	_ pgx.Tx,
	userID int64,
	tokenHash string,
	expiresAt time.Time,
	encryptedPayload []byte,
) error {
	m.issuedUserID = userID
	m.issuedHash = tokenHash
	m.expiresAt = expiresAt
	m.encryptedPayload = append([]byte(nil), encryptedPayload...)
	return m.issueErr
}

func (m *mockTokenRepository) Consume(
	_ context.Context,
	tokenHash string,
) (int64, error) {
	m.consumedHash = tokenHash
	return m.consumeID, m.consumeErr
}

func TestServiceIssue(t *testing.T) {
	repo := &mockTokenRepository{}
	service := NewService(repo, testEncryptionKey())

	fixedTime := time.Date(2026, 12, 11, 20, 0, 0, 0, time.UTC)
	service.now = func() time.Time {
		return fixedTime
	}

	rawToken, err := service.Issue(
		context.Background(),
		42,
		"test@example.com",
		"Test",
		"http://localhost:8080",
	)
	if err != nil {
		t.Fatalf("Issue() error = %v", err)
	}

	if rawToken == "" {
		t.Fatal("expected a verification token")
	}

	if repo.issuedUserID != 42 {
		t.Fatalf("expected user ID 42, got %d", repo.issuedUserID)
	}

	if repo.issuedHash == rawToken {
		t.Fatal("repository must receive the hash, not the raw token")
	}

	if repo.expiresAt.Sub(fixedTime) != TokenLifetime {
		t.Fatal("token expiration should be 30 minutes after issuance")
	}

	expectedHash, err := HashToken(rawToken)
	if err != nil {
		t.Fatal(err)
	}

	if repo.issuedHash != expectedHash {
		t.Fatal("stored hash does not match generated token")
	}

	decryptedPayload, err := email.DecryptVerificationPayload(
		testEncryptionKey(),
		repo.encryptedPayload,
	)
	if err != nil {
		t.Fatalf("decrypt queued payload: %v", err)
	}

	if decryptedPayload.Recipient != "test@example.com" {
		t.Fatalf("unexpected recipient: %s", decryptedPayload.Recipient)
	}

	if decryptedPayload.FirstName != "Test" {
		t.Fatalf("unexpected first name: %s", decryptedPayload.FirstName)
	}

	expectedURLPrefix := "http://localhost:8080/api/v1/auth/verify-email?token="

	if !strings.HasPrefix(
		decryptedPayload.VerificationURL,
		expectedURLPrefix,
	) {
		t.Fatalf("unexpected verification URL: %s", decryptedPayload.VerificationURL)
	}

	actualToken := strings.TrimPrefix(
		decryptedPayload.VerificationURL,
		expectedURLPrefix,
	)

	if actualToken != rawToken {
		t.Fatal("verification URL does not contain the generated token")
	}
}

func TestServiceIssueRejectsInvalidUserID(t *testing.T) {
	repo := &mockTokenRepository{}
	service := NewService(repo, testEncryptionKey())

	_, err := service.Issue(
		context.Background(),
		0,
		"test@example.com",
		"Test",
		"http://localhost:8080",
	)
	if err == nil {
		t.Fatal("expected invalid user ID to be rejected")
	}

	if repo.issuedUserID != 0 {
		t.Fatal("repository should not be called for an invalid user ID")
	}
}

func TestServiceIssueRejectsInvalidBaseURL(t *testing.T) {
	repo := &mockTokenRepository{}
	service := NewService(repo, testEncryptionKey())

	_, err := service.Issue(
		context.Background(),
		42,
		"test@example.com",
		"Test",
		"not-a-valid-base-url",
	)
	if err == nil {
		t.Fatal("expected invalid base URL to be rejected")
	}

	if repo.issuedUserID != 0 {
		t.Fatal("repository should not be called for an invalid base URL")
	}
}

func TestServiceIssueReturnsRepositoryError(t *testing.T) {
	expectedErr := errors.New("database unavailable")

	repo := &mockTokenRepository{
		issueErr: expectedErr,
	}

	service := NewService(repo, testEncryptionKey())

	_, err := service.Issue(
		context.Background(),
		42,
		"test@example.com",
		"Test",
		"http://localhost:8080",
	)
	if !errors.Is(err, expectedErr) {
		t.Fatalf("expected repository error, got %v", err)
	}
}

func TestServiceVerify(t *testing.T) {
	repo := &mockTokenRepository{
		consumeID: 42,
	}

	service := NewService(repo, testEncryptionKey())

	rawToken, _, err := GenerateToken()
	if err != nil {
		t.Fatal(err)
	}

	userID, err := service.Verify(context.Background(), rawToken)
	if err != nil {
		t.Fatalf("Verify() error = %v", err)
	}

	if userID != 42 {
		t.Fatalf("expected user ID 42, got %d", userID)
	}

	expectedHash, err := HashToken(rawToken)
	if err != nil {
		t.Fatal(err)
	}

	if repo.consumedHash != expectedHash {
		t.Fatal("repository did not receive the expected token hash")
	}
}

func TestServiceVerifyRejectsMalformedToken(t *testing.T) {
	repo := &mockTokenRepository{}
	service := NewService(repo, testEncryptionKey())

	_, err := service.Verify(context.Background(), "invalid-token")
	if !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("expected ErrInvalidToken, got %v", err)
	}

	if repo.consumedHash != "" {
		t.Fatal("repository should not be called for a malformed token")
	}
}

func TestServiceVerifyReturnsRepositoryError(t *testing.T) {
	expectedErr := ErrInvalidToken

	repo := &mockTokenRepository{
		consumeErr: expectedErr,
	}

	service := NewService(repo, testEncryptionKey())

	rawToken, _, err := GenerateToken()
	if err != nil {
		t.Fatal(err)
	}

	_, err = service.Verify(context.Background(), rawToken)
	if !errors.Is(err, expectedErr) {
		t.Fatalf("expected ErrInvalidToken, got %v", err)
	}
}

func testEncryptionKey() []byte {
	return []byte("0123456789abcdef0123456789abcdef")
}
