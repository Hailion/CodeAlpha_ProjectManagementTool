-- +goose Up
CREATE TABLE users (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    first_name VARCHAR(100) NOT NULL,
    last_name VARCHAR(100) NOT NULL,
    email VARCHAR(255) NOT NULL,
    password_hash VARCHAR(255) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    CONSTRAINT users_email_not_empty
        CHECK (LENGTH(TRIM(email)) > 0),

    CONSTRAINT users_first_name_not_empty
        CHECK (LENGTH(TRIM(first_name)) > 0),

    CONSTRAINT users_last_name_not_empty
        CHECK (LENGTH(TRIM(last_name)) > 0)
);

-- Prevent duplicate emails regardless of letter casing.
CREATE UNIQUE INDEX users_email_lower_unique
    ON users (LOWER(email));

-- +goose Down
DROP TABLE users;