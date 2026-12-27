-- +goose Up

CREATE TABLE project_members (
    project_id BIGINT NOT NULL
        REFERENCES projects(id) ON DELETE CASCADE,

    user_id BIGINT NOT NULL
        REFERENCES users(id) ON DELETE CASCADE,

    joined_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    PRIMARY KEY (project_id, user_id)
);

CREATE INDEX idx_project_members_user_id
    ON project_members(user_id);

CREATE TABLE project_invitations (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,

    project_id BIGINT NOT NULL
        REFERENCES projects(id) ON DELETE CASCADE,

    invited_user_id BIGINT NOT NULL
        REFERENCES users(id) ON DELETE CASCADE,

    invited_by BIGINT NOT NULL
        REFERENCES users(id),

    status VARCHAR(20) NOT NULL DEFAULT 'pending',

    expires_at TIMESTAMPTZ NOT NULL,
    responded_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    CONSTRAINT project_invitations_status_check
        CHECK (status IN ('pending', 'accepted', 'declined', 'revoked')),

    CONSTRAINT project_invitations_expiry_check
        CHECK (expires_at > created_at),

    CONSTRAINT project_invitations_pending_response_check
        CHECK (
            (status = 'pending' AND responded_at IS NULL)
            OR
            (status <> 'pending' AND responded_at IS NOT NULL)
        )
);

CREATE UNIQUE INDEX project_invitations_one_pending
    ON project_invitations(project_id, invited_user_id)
    WHERE status = 'pending';

CREATE INDEX idx_project_invitations_invited_user
    ON project_invitations(invited_user_id, status);

CREATE INDEX idx_project_invitations_project
    ON project_invitations(project_id, status);

-- +goose Down

DROP TABLE IF EXISTS project_invitations;

DROP TABLE IF EXISTS project_members;
