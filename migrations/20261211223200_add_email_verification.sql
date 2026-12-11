
-- +goose Up

-- Track whether each user's email address has been verified.
ALTER TABLE users
ADD COLUMN email_verified_at TIMESTAMPTZ;

-- Store hashed email verification tokens.
CREATE TABLE email_verification_tokens (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,

    user_id BIGINT NOT NULL
        REFERENCES users(id) ON DELETE CASCADE,

    token_hash VARCHAR(64) NOT NULL UNIQUE,

    expires_at TIMESTAMPTZ NOT NULL,

    used_at TIMESTAMPTZ,

    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    CONSTRAINT email_verification_token_hash_length
        CHECK (LENGTH(token_hash) = 64),

    CONSTRAINT email_verification_expiry_check
        CHECK (expires_at > created_at)
);

-- Efficiently find tokens belonging to a user.
CREATE INDEX idx_email_verification_tokens_user_id
ON email_verification_tokens(user_id);

-- Efficiently find expired tokens for cleanup.
CREATE INDEX idx_email_verification_tokens_expires_at
ON email_verification_tokens(expires_at);

-- A user may have only one unused token at a time.
CREATE UNIQUE INDEX idx_email_verification_tokens_one_unused_per_user
ON email_verification_tokens(user_id)
WHERE used_at IS NULL;


-- +goose Down

DROP TABLE IF EXISTS email_verification_tokens;

ALTER TABLE users
DROP COLUMN IF EXISTS email_verified_at;
