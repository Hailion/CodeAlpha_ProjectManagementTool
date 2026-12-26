-- +goose Up

-- Allow tasks to be assigned to verified users.
ALTER TABLE tasks
ADD COLUMN assignee_id BIGINT
    REFERENCES users(id) ON DELETE SET NULL;

-- Efficiently find tasks assigned to a user.
CREATE INDEX idx_tasks_assignee_id
ON tasks(assignee_id);


-- +goose Down

DROP INDEX IF EXISTS idx_tasks_assignee_id;

ALTER TABLE tasks
DROP COLUMN IF EXISTS assignee_id;
