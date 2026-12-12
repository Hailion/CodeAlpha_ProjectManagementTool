package verification

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrInvalidToken    = errors.New("invalid or expired verification token")
	ErrUserNotEligible = errors.New("user not found or email already verified")
)

type Repository struct {
	db *pgxpool.Pool
}

func NewRepository(db *pgxpool.Pool) *Repository {
	return &Repository{db: db}
}

// Issue invalidates previous unused tokens and stores a new token hash.
// The user row is locked to serialize concurrent issuance requests.
func (r *Repository) Issue(
	ctx context.Context,
	userID int64,
	tokenHash string,
	expiresAt time.Time,
) error {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin token issuance transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	// Lock the user first to serialize issuance and consumption.
	var lockedUserID int64

	err = tx.QueryRow(ctx, `
		SELECT id
		FROM users
		WHERE id = $1
		  AND email_verified_at IS NULL
		FOR UPDATE
	`, userID).Scan(&lockedUserID)

	if errors.Is(err, pgx.ErrNoRows) {
		return ErrUserNotEligible
	}

	if err != nil {
		return fmt.Errorf("lock user for token issuance: %w", err)
	}

	// Invalidate all previous unused tokens.
	_, err = tx.Exec(ctx, `
		UPDATE email_verification_tokens
		SET used_at = NOW()
		WHERE user_id = $1
		  AND used_at IS NULL
	`, userID)

	if err != nil {
		return fmt.Errorf("invalidate previous verification tokens: %w", err)
	}

	// Store the new token hash.
	_, err = tx.Exec(ctx, `
		INSERT INTO email_verification_tokens (
			user_id,
			token_hash,
			expires_at
		)
		VALUES ($1, $2, $3)
	`, userID, tokenHash, expiresAt)

	if err != nil {
		return fmt.Errorf("store verification token: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit token issuance transaction: %w", err)
	}

	return nil
}

// Consume verifies a token and marks its associated user as verified.
// The user is locked before the token to maintain a consistent lock order.
func (r *Repository) Consume(
	ctx context.Context,
	tokenHash string,
) (int64, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin token consumption transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	// Find the token's user ID without locking the token row.
	var userID int64

	err = tx.QueryRow(ctx, `
		SELECT user_id
		FROM email_verification_tokens
		WHERE token_hash = $1
	`, tokenHash).Scan(&userID)

	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrInvalidToken
	}

	if err != nil {
		return 0, fmt.Errorf("find verification token: %w", err)
	}

	// Lock the user before modifying the token.
	var lockedUserID int64

	err = tx.QueryRow(ctx, `
		SELECT id
		FROM users
		WHERE id = $1
		  AND email_verified_at IS NULL
		FOR UPDATE
	`, userID).Scan(&lockedUserID)

	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrInvalidToken
	}

	if err != nil {
		return 0, fmt.Errorf("lock user for verification: %w", err)
	}

	// Atomically consume the token if it is still valid.
	err = tx.QueryRow(ctx, `
		UPDATE email_verification_tokens
		SET used_at = NOW()
		WHERE token_hash = $1
		  AND user_id = $2
		  AND used_at IS NULL
		  AND expires_at > NOW()
		RETURNING user_id
	`, tokenHash, userID).Scan(&userID)

	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrInvalidToken
	}

	if err != nil {
		return 0, fmt.Errorf("consume verification token: %w", err)
	}

	// Verify the account in the same transaction.
	result, err := tx.Exec(ctx, `
		UPDATE users
		SET email_verified_at = NOW(),
		    updated_at = NOW()
		WHERE id = $1
		  AND email_verified_at IS NULL
	`, userID)

	if err != nil {
		return 0, fmt.Errorf("verify user account: %w", err)
	}

	if result.RowsAffected() != 1 {
		return 0, ErrInvalidToken
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit token consumption transaction: %w", err)
	}

	return userID, nil
}
