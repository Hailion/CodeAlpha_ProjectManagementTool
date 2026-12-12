package verification

import (
	"context"
	"fmt"
	"time"
)

const TokenLifetime = 30 * time.Minute

type TokenRepository interface {
	Issue(
		ctx context.Context,
		userID int64,
		tokenHash string,
		expiresAt time.Time,
	) error

	Consume(
		ctx context.Context,
		tokenHash string,
	) (int64, error)
}

type Service struct {
	repo TokenRepository
	now  func() time.Time
}

func NewService(repo TokenRepository) *Service {
	return &Service{
		repo: repo,
		now:  time.Now,
	}
}

// Issue generates a verification token and stores only its hash.
func (s *Service) Issue(
	ctx context.Context,
	userID int64,
) (string, error) {
	if userID <= 0 {
		return "", fmt.Errorf("invalid user ID")
	}

	rawToken, tokenHash, err := GenerateToken()
	if err != nil {
		return "", err
	}

	expiresAt := s.now().UTC().Add(TokenLifetime)

	if err := s.repo.Issue(ctx, userID, tokenHash, expiresAt); err != nil {
		return "", fmt.Errorf("issue verification token: %w", err)
	}

	return rawToken, nil
}

// Verify validates and consumes a verification token.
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
