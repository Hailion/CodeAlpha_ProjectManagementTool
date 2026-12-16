package verification

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/hailion/codealpha-project-management-tool/internal/email"
	"github.com/jackc/pgx/v5"
)

const TokenLifetime = 30 * time.Minute

type TokenRepository interface {
	Issue(
		ctx context.Context,
		userID int64,
		tokenHash string,
		expiresAt time.Time,
		encryptedPayload []byte,
	) error

	IssueTx(
		ctx context.Context,
		tx pgx.Tx,
		userID int64,
		tokenHash string,
		expiresAt time.Time,
		encryptedPayload []byte,
	) error

	Consume(ctx context.Context, tokenHash string) (int64, error)
}

type Service struct {
	repo          TokenRepository
	encryptionKey []byte
	now           func() time.Time
}

func NewService(repo TokenRepository, encryptionKey []byte) *Service {
	return &Service{
		repo:          repo,
		encryptionKey: append([]byte(nil), encryptionKey...),
		now:           time.Now,
	}
}

func (s *Service) prepareIssue(
	userID int64,
	recipient string,
	firstName string,
	appBaseURL string,
) (string, string, time.Time, []byte, error) {
	if userID <= 0 {
		return "", "", time.Time{}, nil, fmt.Errorf("invalid user ID")
	}

	if strings.TrimSpace(recipient) == "" {
		return "", "", time.Time{}, nil, fmt.Errorf("recipient is required")
	}

	baseURL := strings.TrimRight(strings.TrimSpace(appBaseURL), "/")

	parsedURL, err := url.Parse(baseURL)
	if err != nil ||
		parsedURL.Host == "" ||
		(parsedURL.Scheme != "http" && parsedURL.Scheme != "https") ||
		parsedURL.User != nil ||
		parsedURL.RawQuery != "" ||
		parsedURL.Fragment != "" ||
		parsedURL.Path != "" {
		return "", "", time.Time{}, nil, fmt.Errorf("invalid application base URL")
	}

	rawToken, tokenHash, err := GenerateToken()
	if err != nil {
		return "", "", time.Time{}, nil, fmt.Errorf("generate verification token: %w", err)
	}

	verificationURL := fmt.Sprintf(
		"%s/api/v1/auth/verify-email?token=%s",
		baseURL,
		url.QueryEscape(rawToken),
	)

	payload := email.VerificationEmailPayload{
		Recipient:       recipient,
		FirstName:       firstName,
		VerificationURL: verificationURL,
	}

	encryptedPayload, err := email.EncryptVerificationPayload(
		s.encryptionKey,
		payload,
	)
	if err != nil {
		return "", "", time.Time{}, nil, fmt.Errorf("encrypt verification email payload: %w", err)
	}

	expiresAt := s.now().UTC().Add(TokenLifetime)

	return rawToken, tokenHash, expiresAt, encryptedPayload, nil
}

// Issue is used for resend requests and manages its own transaction.
func (s *Service) Issue(
	ctx context.Context,
	userID int64,
	recipient string,
	firstName string,
	appBaseURL string,
) (string, error) {
	rawToken, tokenHash, expiresAt, payload, err := s.prepareIssue(
		userID, recipient, firstName, appBaseURL,
	)
	if err != nil {
		return "", err
	}

	if err := s.repo.Issue(ctx, userID, tokenHash, expiresAt, payload); err != nil {
		return "", fmt.Errorf("issue verification token and enqueue email: %w", err)
	}

	return rawToken, nil
}

// IssueTx adds the verification token and email job to an existing transaction.
func (s *Service) IssueTx(
	ctx context.Context,
	tx pgx.Tx,
	userID int64,
	recipient string,
	firstName string,
	appBaseURL string,
) error {
	_, tokenHash, expiresAt, payload, err := s.prepareIssue(
		userID, recipient, firstName, appBaseURL,
	)
	if err != nil {
		return err
	}

	if err := s.repo.IssueTx(ctx, tx, userID, tokenHash, expiresAt, payload); err != nil {
		return fmt.Errorf("issue verification token and enqueue email: %w", err)
	}

	return nil
}

func (s *Service) Verify(
	ctx context.Context,
	rawToken string,
) (int64, error) {
	tokenHash, err := HashToken(rawToken)
	if err != nil {
		return 0, ErrInvalidToken
	}

	userID, err := s.repo.Consume(ctx, tokenHash)
	if err != nil {
		return 0, err
	}

	return userID, nil
}
