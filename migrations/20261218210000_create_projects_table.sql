-- +goose Up

CREATE TABLE projects (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,

    owner_id BIGINT NOT NULL
        REFERENCES users(id) ON DELETE RESTRICT,

    name VARCHAR(150) NOT NULL,
    description TEXT,

    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    CONSTRAINT projects_name_not_empty
        CHECK (LENGTH(TRIM(name)) > 0)
);

CREATE INDEX idx_projects_owner_id
    ON projects(owner_id);

-- +goose Down

DROP TABLE IF EXISTS projects;