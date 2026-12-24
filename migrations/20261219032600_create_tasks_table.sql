-- +goose Up

CREATE TABLE tasks (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,

    project_id BIGINT NOT NULL
        REFERENCES projects(id) ON DELETE CASCADE,

    title VARCHAR(200) NOT NULL,
    description TEXT,

    status VARCHAR(20) NOT NULL DEFAULT 'todo',
    priority VARCHAR(20) NOT NULL DEFAULT 'medium',

    due_date DATE,

    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    CONSTRAINT tasks_title_not_empty
        CHECK (LENGTH(TRIM(title)) > 0),

    CONSTRAINT tasks_valid_status
        CHECK (status IN ('todo', 'in_progress', 'done')),

    CONSTRAINT tasks_valid_priority
        CHECK (priority IN ('low', 'medium', 'high'))
);

CREATE INDEX idx_tasks_project_created
    ON tasks(project_id, created_at DESC, id DESC);

-- +goose Down

DROP TABLE IF EXISTS tasks;
