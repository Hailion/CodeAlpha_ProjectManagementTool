package email

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	outboxPollInterval = 2 * time.Second
	outboxLease        = 5 * time.Minute
	outboxMaxErrorSize = 1000
)

type OutboxWorker struct {
	db     *pgxpool.Pool
	sender VerificationSender
	key    []byte
}

type outboxJob struct {
	id          int64
	payload     []byte
	attempts    int
	maxAttempts int
}

func NewOutboxWorker(
	db *pgxpool.Pool,
	sender VerificationSender,
	key []byte,
) (*OutboxWorker, error) {
	if db == nil {
		return nil, errors.New("outbox database is required")
	}
	if sender == nil {
		return nil, errors.New("outbox email sender is required")
	}
	if len(key) != 32 {
		return nil, errors.New("outbox encryption key must be exactly 32 bytes")
	}

	return &OutboxWorker{
		db:     db,
		sender: sender,
		key:    append([]byte(nil), key...),
	}, nil
}

// Run processes queued emails until the context is cancelled.
func (w *OutboxWorker) Run(ctx context.Context) {
	ticker := time.NewTicker(outboxPollInterval)
	defer ticker.Stop()

	for {
		processed, err := w.processOne(ctx)
		if err != nil && ctx.Err() == nil {
			log.Printf("email outbox worker: %v", err)
		}

		if processed {
			continue
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (w *OutboxWorker) processOne(ctx context.Context) (bool, error) {
	// Jobs that exhausted their attempts while being processed
	// must not remain stuck indefinitely after a worker crash.
	_, err := w.db.Exec(ctx, `
		UPDATE email_outbox
		SET status = 'dead',
		    locked_at = NULL,
		    last_error = 'worker lease expired after maximum attempts',
		    updated_at = NOW()
		WHERE status = 'processing'
		  AND locked_at < NOW() - ($1 * INTERVAL '1 second')
		  AND attempts >= max_attempts
	`, int64(outboxLease.Seconds()))
	if err != nil {
		return false, fmt.Errorf("expire exhausted email jobs: %w", err)
	}

	var job outboxJob

	err = w.db.QueryRow(ctx, `
		WITH candidate AS (
			SELECT id
			FROM email_outbox
			WHERE attempts < max_attempts
			  AND (
				(status = 'pending' AND available_at <= NOW())
				OR
				(status = 'processing'
				 AND locked_at < NOW() - ($1 * INTERVAL '1 second'))
			  )
			ORDER BY available_at, id
			FOR UPDATE SKIP LOCKED
			LIMIT 1
		)
		UPDATE email_outbox AS e
		SET status = 'processing',
		    locked_at = NOW(),
		    attempts = e.attempts + 1,
		    updated_at = NOW()
		FROM candidate
		WHERE e.id = candidate.id
		RETURNING e.id, e.encrypted_payload, e.attempts, e.max_attempts
	`, int64(outboxLease.Seconds())).Scan(
		&job.id,
		&job.payload,
		&job.attempts,
		&job.maxAttempts,
	)

	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("claim email job: %w", err)
	}

	payload, err := DecryptVerificationPayload(w.key, job.payload)
	if err == nil {
		err = w.sender.SendVerificationEmail(
			ctx,
			payload.Recipient,
			payload.FirstName,
			payload.VerificationURL,
		)
	}

	if err != nil {
		return true, w.retryOrDeadLetter(ctx, job, err)
	}

	tag, err := w.db.Exec(ctx, `
		UPDATE email_outbox
		SET status = 'sent',
		    sent_at = NOW(),
		    locked_at = NULL,
		    last_error = NULL,
		    updated_at = NOW()
		WHERE id = $1 AND status = 'processing'
	`, job.id)
	if err != nil {
		return true, fmt.Errorf("mark email job sent: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return true, errors.New("email job was not marked as sent")
	}

	return true, nil
}

func (w *OutboxWorker) retryOrDeadLetter(
	ctx context.Context,
	job outboxJob,
	deliveryErr error,
) error {
	status := "pending"
	delay := retryDelay(job.attempts)

	if job.attempts >= job.maxAttempts {
		status = "dead"
		delay = 0
	}

	errorMessage := deliveryErr.Error()
	if len(errorMessage) > outboxMaxErrorSize {
		errorMessage = errorMessage[:outboxMaxErrorSize]
	}

	tag, err := w.db.Exec(ctx, `
		UPDATE email_outbox
		SET status = $2,
		    available_at = NOW() + ($3 * INTERVAL '1 second'),
		    locked_at = NULL,
		    last_error = $4,
		    updated_at = NOW()
		WHERE id = $1 AND status = 'processing'
	`,
		job.id,
		status,
		int64(delay.Seconds()),
		errorMessage,
	)
	if err != nil {
		return fmt.Errorf("update failed email job: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return errors.New("failed email job was not updated")
	}

	log.Printf(
		"email outbox job %d delivery failed; status=%s attempt=%d/%d",
		job.id,
		status,
		job.attempts,
		job.maxAttempts,
	)

	return nil
}

func retryDelay(attempt int) time.Duration {
	delay := 30 * time.Second

	for i := 1; i < attempt && delay < time.Hour; i++ {
		delay *= 2
	}

	if delay > time.Hour {
		return time.Hour
	}

	return delay
}
