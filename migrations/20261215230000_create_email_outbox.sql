-- +goose Up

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
        CHECK (attempts >= 0 AND max_attempts > 0 AND attempts <= max_attempts),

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
);

CREATE INDEX idx_email_outbox_pending
ON email_outbox (available_at, id)
WHERE status = 'pending';

CREATE INDEX idx_email_outbox_processing
ON email_outbox (locked_at)
WHERE status = 'processing';

-- +goose Down

DROP TABLE IF EXISTS email_outbox;
