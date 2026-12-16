package verification

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

var testCounter atomic.Uint64

func newIntegrationRepository(t *testing.T) (*Repository, *pgxpool.Pool) {
	t.Helper()

	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not configured; skipping PostgreSQL integration test")
	}

	config, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		t.Fatalf("parse TEST_DATABASE_URL: %v", err)
	}

	// Refuse to run tests against any database other than the dedicated test DB.
	if config.ConnConfig.Database != "project_management_tool_test" {
		t.Fatalf(
			"refusing to run integration tests against database %q",
			config.ConnConfig.Database,
		)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatalf("create test database pool: %v", err)
	}

	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Fatalf("connect to test database: %v", err)
	}

	t.Cleanup(pool.Close)

	return NewRepository(pool), pool
}

func createTestUser(t *testing.T, pool *pgxpool.Pool) int64 {
	t.Helper()

	ctx := context.Background()

	email := fmt.Sprintf(
		"verification-test-%d@example.com",
		testCounter.Add(1),
	)

	var userID int64

	err := pool.QueryRow(ctx, `
		INSERT INTO users (
			first_name,
			last_name,
			email,
			password_hash
		)
		VALUES ($1, $2, $3, $4)
		RETURNING id
	`,
		"Test",
		"User",
		email,
		"test-password-hash",
	).Scan(&userID)

	if err != nil {
		t.Fatalf("create test user: %v", err)
	}

	t.Cleanup(func() {
		_, err := pool.Exec(
			context.Background(),
			`DELETE FROM users WHERE id = $1`,
			userID,
		)
		if err != nil {
			t.Errorf("clean up test user %d: %v", userID, err)
		}
	})

	return userID
}

func testTokenHash() string {
	return fmt.Sprintf("%064x", testCounter.Add(1))
}

func TestRepositoryIssueAndConsume(t *testing.T) {
	repo, pool := newIntegrationRepository(t)
	userID := createTestUser(t, pool)

	ctx := context.Background()
	tokenHash := testTokenHash()
	payload := []byte(fmt.Sprintf("encrypted-test-payload-%d-%d", userID, time.Now().UnixNano()))

	err := repo.Issue(ctx, userID, tokenHash, time.Now().Add(30*time.Minute), payload)
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}

	var outboxCount int

	err = pool.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM email_outbox
		WHERE encrypted_payload = $1
		  AND status = 'pending'
	`, payload).Scan(&outboxCount)

	if err != nil {
		t.Fatalf("count queued email jobs: %v", err)
	}

	if outboxCount != 1 {
		t.Fatalf("expected one pending email job, got %d", outboxCount)
	}

	verifiedUserID, err := repo.Consume(ctx, tokenHash)
	if err != nil {
		t.Fatalf("consume token: %v", err)
	}

	if verifiedUserID != userID {
		t.Fatalf("expected user ID %d, got %d", userID, verifiedUserID)
	}

	var verifiedAt *time.Time

	err = pool.QueryRow(ctx, `
		SELECT email_verified_at
		FROM users
		WHERE id = $1
	`, userID).Scan(&verifiedAt)

	if err != nil {
		t.Fatalf("read email verification timestamp: %v", err)
	}

	if verifiedAt == nil {
		t.Fatal("expected email_verified_at to be set")
	}
}

func TestRepositoryRejectsExpiredToken(t *testing.T) {
	repo, pool := newIntegrationRepository(t)
	userID := createTestUser(t, pool)

	ctx := context.Background()
	tokenHash := testTokenHash()

	err := repo.Issue(ctx, userID, tokenHash, time.Now().Add(2*time.Second), []byte("encrypted-test-payload"))
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}

	time.Sleep(2200 * time.Millisecond)

	_, err = repo.Consume(ctx, tokenHash)

	if !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("expected ErrInvalidToken, got %v", err)
	}
}

func TestRepositoryRejectsReusedToken(t *testing.T) {
	repo, pool := newIntegrationRepository(t)
	userID := createTestUser(t, pool)

	ctx := context.Background()
	tokenHash := testTokenHash()

	err := repo.Issue(ctx, userID, tokenHash, time.Now().Add(30*time.Minute), []byte("encrypted-test-payload"))
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}

	_, err = repo.Consume(ctx, tokenHash)
	if err != nil {
		t.Fatalf("first consumption failed: %v", err)
	}

	_, err = repo.Consume(ctx, tokenHash)

	if !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("expected reused token to be rejected, got %v", err)
	}
}

func TestRepositoryIssueInvalidatesPreviousToken(t *testing.T) {
	repo, pool := newIntegrationRepository(t)
	userID := createTestUser(t, pool)

	ctx := context.Background()
	firstHash := testTokenHash()
	secondHash := testTokenHash()

	err := repo.Issue(ctx, userID, firstHash, time.Now().Add(30*time.Minute), []byte("encrypted-test-payload"))
	if err != nil {
		t.Fatalf("issue first token: %v", err)
	}

	err = repo.Issue(ctx, userID, secondHash, time.Now().Add(30*time.Minute), []byte("encrypted-test-payload"))
	if err != nil {
		t.Fatalf("issue second token: %v", err)
	}

	_, err = repo.Consume(ctx, firstHash)

	if !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("expected previous token to be invalid, got %v", err)
	}

	_, err = repo.Consume(ctx, secondHash)
	if err != nil {
		t.Fatalf("expected newest token to work, got %v", err)
	}
}

func TestRepositoryIssueRejectsIneligibleUser(t *testing.T) {
	repo, pool := newIntegrationRepository(t)
	userID := createTestUser(t, pool)

	ctx := context.Background()

	// A nonexistent user must not receive a token.
	err := repo.Issue(ctx, -1, testTokenHash(), time.Now().Add(30*time.Minute), []byte("encrypted-test-payload"))
	if !errors.Is(err, ErrUserNotEligible) {
		t.Fatalf("expected ErrUserNotEligible for nonexistent user, got %v", err)
	}

	// An already verified user must not receive a token.
	_, err = pool.Exec(ctx, `
		UPDATE users
		SET email_verified_at = NOW()
		WHERE id = $1
	`, userID)
	if err != nil {
		t.Fatalf("mark user as verified: %v", err)
	}

	err = repo.Issue(ctx, userID, testTokenHash(), time.Now().Add(30*time.Minute), []byte("encrypted-test-payload"))
	if !errors.Is(err, ErrUserNotEligible) {
		t.Fatalf("expected ErrUserNotEligible for verified user, got %v", err)
	}
}

func TestRepositoryConcurrentIssueLeavesOneUnusedToken(t *testing.T) {
	repo, pool := newIntegrationRepository(t)
	userID := createTestUser(t, pool)

	const workers = 8

	var wg sync.WaitGroup
	errorsChannel := make(chan error, workers)

	for i := 0; i < workers; i++ {
		wg.Add(1)

		go func() {
			defer wg.Done()

			err := repo.Issue(
				context.Background(),
				userID,
				testTokenHash(),
				time.Now().Add(30*time.Minute),
				[]byte("encrypted-test-payload"),
			)

			errorsChannel <- err
		}()
	}

	wg.Wait()
	close(errorsChannel)

	for err := range errorsChannel {
		if err != nil {
			t.Errorf("concurrent token issuance failed: %v", err)
		}
	}

	var unusedCount int

	err := pool.QueryRow(context.Background(), `
		SELECT COUNT(*)
		FROM email_verification_tokens
		WHERE user_id = $1
		  AND used_at IS NULL
	`, userID).Scan(&unusedCount)

	if err != nil {
		t.Fatalf("count unused tokens: %v", err)
	}

	if unusedCount != 1 {
		t.Fatalf("expected exactly one unused token, got %d", unusedCount)
	}
}
