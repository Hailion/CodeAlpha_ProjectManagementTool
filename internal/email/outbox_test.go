package email

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var outboxTestSchemaCounter atomic.Uint64

type mockVerificationSender struct {
	calls           int
	recipient       string
	firstName       string
	verificationURL string
	err             error
}

func (m *mockVerificationSender) SendVerificationEmail(
	ctx context.Context,
	recipient string,
	firstName string,
	verificationURL string,
) error {
	m.calls++
	m.recipient = recipient
	m.firstName = firstName
	m.verificationURL = verificationURL
	return m.err
}

func newOutboxIntegrationPool(t *testing.T) *pgxpool.Pool {
	t.Helper()

	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not configured; skipping PostgreSQL integration test")
	}

	config, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		t.Fatalf("parse TEST_DATABASE_URL: %v", err)
	}

	if config.ConnConfig.Database != "project_management_tool_test" {
		t.Fatalf(
			"refusing to run integration tests against database %q",
			config.ConnConfig.Database,
		)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	adminPool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatalf("create test database pool: %v", err)
	}

	if err := adminPool.Ping(ctx); err != nil {
		adminPool.Close()
		t.Fatalf("connect to test database: %v", err)
	}

	schema := fmt.Sprintf(
		"email_outbox_test_%d_%d",
		time.Now().UnixNano(),
		outboxTestSchemaCounter.Add(1),
	)

	quotedSchema := pgx.Identifier{schema}.Sanitize()

	if _, err := adminPool.Exec(ctx, "CREATE SCHEMA "+quotedSchema); err != nil {
		adminPool.Close()
		t.Fatalf("create isolated test schema: %v", err)
	}

	var testPool *pgxpool.Pool

	t.Cleanup(func() {
		if testPool != nil {
			testPool.Close()
		}

		cleanupCtx, cleanupCancel := context.WithTimeout(
			context.Background(),
			10*time.Second,
		)
		defer cleanupCancel()

		_, cleanupErr := adminPool.Exec(
			cleanupCtx,
			"DROP SCHEMA "+quotedSchema+" CASCADE",
		)
		if cleanupErr != nil {
			t.Errorf("drop isolated test schema: %v", cleanupErr)
		}

		adminPool.Close()
	})

	testConfig, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		t.Fatalf("parse test database config: %v", err)
	}

	testConfig.ConnConfig.RuntimeParams["search_path"] = schema

	testPool, err = pgxpool.NewWithConfig(ctx, testConfig)
	if err != nil {
		t.Fatalf("create isolated test pool: %v", err)
	}

	if err := testPool.Ping(ctx); err != nil {
		t.Fatalf("connect to isolated test schema: %v", err)
	}

	_, err = testPool.Exec(ctx, `
		CREATE TABLE email_outbox (
			id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
			encrypted_payload BYTEA NOT NULL,
			status VARCHAR(20) NOT NULL DEFAULT 'pending',
			attempts INTEGER NOT NULL DEFAULT 0,
			max_attempts INTEGER NOT NULL DEFAULT 5,
			available_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			locked_at TIMESTAMPTZ,
			sent_at TIMESTAMPTZ,
			last_error TEXT,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

			CONSTRAINT email_outbox_status_check
				CHECK (status IN ('pending', 'processing', 'sent', 'dead')),

			CONSTRAINT email_outbox_attempts_check
				CHECK (
					attempts >= 0
					AND max_attempts > 0
					AND attempts <= max_attempts
				),

			CONSTRAINT email_outbox_sent_at_check
				CHECK (
					(status = 'sent' AND sent_at IS NOT NULL)
					OR
					(status <> 'sent' AND sent_at IS NULL)
				),

			CONSTRAINT email_outbox_locked_at_check
				CHECK (
					(status = 'processing' AND locked_at IS NOT NULL)
					OR
					(status <> 'processing' AND locked_at IS NULL)
				)
		)
	`)
	if err != nil {
		t.Fatalf("create isolated outbox table: %v", err)
	}

	return testPool
}

func insertOutboxTestJob(
	t *testing.T,
	pool *pgxpool.Pool,
	maxAttempts int,
) int64 {
	t.Helper()

	payload, err := EncryptVerificationPayload(
		testEncryptionKey(),
		testVerificationPayload(),
	)
	if err != nil {
		t.Fatalf("encrypt test payload: %v", err)
	}

	var id int64

	err = pool.QueryRow(
		context.Background(),
		`
			INSERT INTO email_outbox (encrypted_payload, max_attempts)
			VALUES ($1, $2)
			RETURNING id
		`,
		payload,
		maxAttempts,
	).Scan(&id)

	if err != nil {
		t.Fatalf("insert outbox test job: %v", err)
	}

	return id
}

func TestOutboxWorkerDeliversEmail(t *testing.T) {
	pool := newOutboxIntegrationPool(t)
	sender := &mockVerificationSender{}

	worker, err := NewOutboxWorker(pool, sender, testEncryptionKey())
	if err != nil {
		t.Fatalf("create outbox worker: %v", err)
	}

	id := insertOutboxTestJob(t, pool, 5)

	processed, err := worker.processOne(context.Background())
	if err != nil {
		t.Fatalf("process outbox job: %v", err)
	}
	if !processed {
		t.Fatal("expected worker to process a job")
	}

	if sender.calls != 1 {
		t.Fatalf("expected 1 email delivery, got %d", sender.calls)
	}

	payload := testVerificationPayload()

	if sender.recipient != payload.Recipient {
		t.Errorf("recipient = %q, want %q", sender.recipient, payload.Recipient)
	}
	if sender.firstName != payload.FirstName {
		t.Errorf("first name = %q, want %q", sender.firstName, payload.FirstName)
	}
	if sender.verificationURL != payload.VerificationURL {
		t.Errorf("verification URL does not match expected payload")
	}

	var status string
	var attempts int
	var sentAt *time.Time
	var lockedAt *time.Time

	err = pool.QueryRow(
		context.Background(),
		`
			SELECT status, attempts, sent_at, locked_at
			FROM email_outbox
			WHERE id = $1
		`,
		id,
	).Scan(&status, &attempts, &sentAt, &lockedAt)

	if err != nil {
		t.Fatalf("read delivered job: %v", err)
	}

	if status != "sent" {
		t.Errorf("status = %q, want sent", status)
	}
	if attempts != 1 {
		t.Errorf("attempts = %d, want 1", attempts)
	}
	if sentAt == nil {
		t.Error("expected sent_at to be set")
	}
	if lockedAt != nil {
		t.Error("expected locked_at to be cleared")
	}
}

func TestOutboxWorkerRetriesFailedDelivery(t *testing.T) {
	pool := newOutboxIntegrationPool(t)
	sender := &mockVerificationSender{
		err: errors.New("provider unavailable"),
	}

	worker, err := NewOutboxWorker(pool, sender, testEncryptionKey())
	if err != nil {
		t.Fatalf("create outbox worker: %v", err)
	}

	id := insertOutboxTestJob(t, pool, 3)

	processed, err := worker.processOne(context.Background())
	if err != nil {
		t.Fatalf("process outbox job: %v", err)
	}
	if !processed {
		t.Fatal("expected worker to process a job")
	}

	var status string
	var attempts int
	var availableAt time.Time
	var lockedAt *time.Time
	var lastError *string

	err = pool.QueryRow(
		context.Background(),
		`
			SELECT status, attempts, available_at, locked_at, last_error
			FROM email_outbox
			WHERE id = $1
		`,
		id,
	).Scan(&status, &attempts, &availableAt, &lockedAt, &lastError)

	if err != nil {
		t.Fatalf("read retried job: %v", err)
	}

	if status != "pending" {
		t.Errorf("status = %q, want pending", status)
	}
	if attempts != 1 {
		t.Errorf("attempts = %d, want 1", attempts)
	}
	if !availableAt.After(time.Now()) {
		t.Error("expected retry to be scheduled in the future")
	}
	if lockedAt != nil {
		t.Error("expected locked_at to be cleared")
	}
	if lastError == nil || *lastError != sender.err.Error() {
		t.Errorf("last_error = %v, want %q", lastError, sender.err)
	}
}

func TestOutboxWorkerDeadLettersAfterFinalAttempt(t *testing.T) {
	pool := newOutboxIntegrationPool(t)
	sender := &mockVerificationSender{
		err: errors.New("provider unavailable"),
	}

	worker, err := NewOutboxWorker(pool, sender, testEncryptionKey())
	if err != nil {
		t.Fatalf("create outbox worker: %v", err)
	}

	id := insertOutboxTestJob(t, pool, 1)

	processed, err := worker.processOne(context.Background())
	if err != nil {
		t.Fatalf("process outbox job: %v", err)
	}
	if !processed {
		t.Fatal("expected worker to process a job")
	}

	var status string
	var attempts int
	var sentAt *time.Time
	var lockedAt *time.Time

	err = pool.QueryRow(
		context.Background(),
		`
			SELECT status, attempts, sent_at, locked_at
			FROM email_outbox
			WHERE id = $1
		`,
		id,
	).Scan(&status, &attempts, &sentAt, &lockedAt)

	if err != nil {
		t.Fatalf("read dead-lettered job: %v", err)
	}

	if status != "dead" {
		t.Errorf("status = %q, want dead", status)
	}
	if attempts != 1 {
		t.Errorf("attempts = %d, want 1", attempts)
	}
	if sentAt != nil {
		t.Error("expected sent_at to remain NULL")
	}
	if lockedAt != nil {
		t.Error("expected locked_at to be cleared")
	}
}

func TestOutboxWorkerRecoversAbandonedJob(t *testing.T) {
	pool := newOutboxIntegrationPool(t)
	sender := &mockVerificationSender{}

	worker, err := NewOutboxWorker(pool, sender, testEncryptionKey())
	if err != nil {
		t.Fatalf("create outbox worker: %v", err)
	}

	id := insertOutboxTestJob(t, pool, 3)

	_, err = pool.Exec(
		context.Background(),
		`
			UPDATE email_outbox
			SET status = 'processing',
				attempts = 1,
				locked_at = NOW() - INTERVAL '6 minutes'
			WHERE id = $1
		`,
		id,
	)
	if err != nil {
		t.Fatalf("mark job as abandoned: %v", err)
	}

	processed, err := worker.processOne(context.Background())
	if err != nil {
		t.Fatalf("recover abandoned job: %v", err)
	}
	if !processed {
		t.Fatal("expected worker to recover the abandoned job")
	}

	if sender.calls != 1 {
		t.Fatalf("expected 1 email delivery, got %d", sender.calls)
	}

	var status string
	var attempts int
	var lockedAt *time.Time

	err = pool.QueryRow(
		context.Background(),
		`
			SELECT status, attempts, locked_at
			FROM email_outbox
			WHERE id = $1
		`,
		id,
	).Scan(&status, &attempts, &lockedAt)

	if err != nil {
		t.Fatalf("read recovered job: %v", err)
	}

	if status != "sent" {
		t.Errorf("status = %q, want sent", status)
	}
	if attempts != 2 {
		t.Errorf("attempts = %d, want 2", attempts)
	}
	if lockedAt != nil {
		t.Error("expected locked_at to be cleared")
	}
}
