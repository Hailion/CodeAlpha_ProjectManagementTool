package projects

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

var projectTestSchemaCounter atomic.Uint64

func newProjectIntegrationPool(t *testing.T) *pgxpool.Pool {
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
		"projects_test_%d_%d",
		time.Now().UnixNano(),
		projectTestSchemaCounter.Add(1),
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
		CREATE TABLE users (
			id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
			first_name VARCHAR(100) NOT NULL,
			last_name VARCHAR(100) NOT NULL,
			email VARCHAR(255) NOT NULL UNIQUE,
			password_hash VARCHAR(255) NOT NULL,
			email_verified_at TIMESTAMPTZ,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);

		CREATE TABLE projects (
			id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
			owner_id BIGINT NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
			name VARCHAR(150) NOT NULL,
			description TEXT,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			CONSTRAINT projects_name_not_empty
				CHECK (LENGTH(TRIM(name)) > 0)
		);

		CREATE INDEX idx_projects_owner_id ON projects(owner_id);

		CREATE TABLE project_members (
			project_id BIGINT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
			user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			joined_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			PRIMARY KEY (project_id, user_id)
		);

		CREATE INDEX idx_project_members_user_id ON project_members(user_id);

		CREATE TABLE project_invitations (
			id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
			project_id BIGINT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
			invited_user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			invited_by BIGINT NOT NULL REFERENCES users(id),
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
	`)
	if err != nil {
		t.Fatalf("create isolated project test tables: %v", err)
	}

	return testPool
}

func createProjectTestUser(t *testing.T, pool *pgxpool.Pool) int64 {
	t.Helper()

	var userID int64

	err := pool.QueryRow(
		context.Background(),
		`
			INSERT INTO users (
				first_name,
				last_name,
				email,
				password_hash
			)
			VALUES ($1, $2, $3, $4)
			RETURNING id
		`,
		"Project",
		"Test",
		fmt.Sprintf(
			"project-test-%d@example.com",
			projectTestSchemaCounter.Add(1),
		),
		"test-password-hash",
	).Scan(&userID)

	if err != nil {
		t.Fatalf("create project test user: %v", err)
	}

	return userID
}

func TestRepositoryCreateAndGetByID(t *testing.T) {
	pool := newProjectIntegrationPool(t)
	repo := NewRepository(pool)

	ctx := context.Background()
	ownerID := createProjectTestUser(t, pool)

	description := "A project integration test"

	project := &Project{
		OwnerID:     ownerID,
		Name:        "Test Project",
		Description: &description,
	}

	if err := repo.Create(ctx, project); err != nil {
		t.Fatalf("create project: %v", err)
	}

	if project.ID <= 0 {
		t.Fatalf("expected positive project ID, got %d", project.ID)
	}

	if project.OwnerID != ownerID {
		t.Fatalf("owner ID = %d, want %d", project.OwnerID, ownerID)
	}

	if project.Description == nil || *project.Description != description {
		t.Fatalf("description = %v, want %q", project.Description, description)
	}

	if project.CreatedAt.IsZero() || project.UpdatedAt.IsZero() {
		t.Fatal("expected database timestamps to be populated")
	}

	got, err := repo.GetByIDForUser(ctx, project.ID, ownerID)
	if err != nil {
		t.Fatalf("get project: %v", err)
	}

	if got.Name != project.Name {
		t.Errorf("name = %q, want %q", got.Name, project.Name)
	}

	if got.Description == nil || *got.Description != description {
		t.Errorf("description = %v, want %q", got.Description, description)
	}
}

func TestRepositoryCreateWithNilDescription(t *testing.T) {
	pool := newProjectIntegrationPool(t)
	repo := NewRepository(pool)

	ctx := context.Background()
	ownerID := createProjectTestUser(t, pool)

	project := &Project{
		OwnerID: ownerID,
		Name:    "Project Without Description",
	}

	if err := repo.Create(ctx, project); err != nil {
		t.Fatalf("create project: %v", err)
	}

	got, err := repo.GetByIDForUser(ctx, project.ID, ownerID)
	if err != nil {
		t.Fatalf("get project: %v", err)
	}

	if got.Description != nil {
		t.Errorf("expected nil description, got %q", *got.Description)
	}
}

func TestRepositoryListForOwner(t *testing.T) {
	pool := newProjectIntegrationPool(t)
	repo := NewRepository(pool)

	ctx := context.Background()
	ownerID := createProjectTestUser(t, pool)
	otherOwnerID := createProjectTestUser(t, pool)

	projects := []*Project{
		{OwnerID: ownerID, Name: "First Project"},
		{OwnerID: ownerID, Name: "Second Project"},
		{OwnerID: otherOwnerID, Name: "Other Owner Project"},
	}

	for _, project := range projects {
		if err := repo.Create(ctx, project); err != nil {
			t.Fatalf("create project %q: %v", project.Name, err)
		}
	}

	got, err := repo.ListForUser(ctx, ownerID)
	if err != nil {
		t.Fatalf("list projects: %v", err)
	}

	if len(got) != 2 {
		t.Fatalf("expected 2 projects, got %d", len(got))
	}

	for _, project := range got {
		if project.OwnerID != ownerID {
			t.Errorf(
				"list returned project %d owned by user %d, want owner %d",
				project.ID,
				project.OwnerID,
				ownerID,
			)
		}
	}
}

func TestRepositoryPreventsCrossOwnerAccess(t *testing.T) {
	pool := newProjectIntegrationPool(t)
	repo := NewRepository(pool)

	ctx := context.Background()
	ownerID := createProjectTestUser(t, pool)
	otherOwnerID := createProjectTestUser(t, pool)

	description := "Original description"

	project := &Project{
		OwnerID:     ownerID,
		Name:        "Owner Project",
		Description: &description,
	}

	if err := repo.Create(ctx, project); err != nil {
		t.Fatalf("create project: %v", err)
	}

	// Another owner must not retrieve this project.
	_, err := repo.GetByIDForUser(ctx, project.ID, otherOwnerID)
	if !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("expected pgx.ErrNoRows for cross-owner read, got %v", err)
	}

	// Another owner must not update this project.
	unauthorizedUpdate := &Project{
		ID:          project.ID,
		OwnerID:     otherOwnerID,
		Name:        "Unauthorized Update",
		Description: nil,
	}

	err = repo.Update(ctx, unauthorizedUpdate)
	if !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("expected pgx.ErrNoRows for cross-owner update, got %v", err)
	}

	// Verify the original project was not modified.
	unchanged, err := repo.GetByIDForUser(ctx, project.ID, ownerID)
	if err != nil {
		t.Fatalf("get original project: %v", err)
	}

	if unchanged.Name != "Owner Project" {
		t.Errorf("project name changed unexpectedly to %q", unchanged.Name)
	}

	if unchanged.Description == nil || *unchanged.Description != description {
		t.Errorf("project description changed unexpectedly: %v", unchanged.Description)
	}

	// Another owner must not delete this project.
	deleted, err := repo.Delete(ctx, project.ID, otherOwnerID)
	if err != nil {
		t.Fatalf("attempt cross-owner delete: %v", err)
	}

	if deleted {
		t.Fatal("cross-owner delete unexpectedly deleted the project")
	}

	// Confirm the project still exists for its actual owner.
	stillExists, err := repo.GetByIDForUser(ctx, project.ID, ownerID)
	if err != nil {
		t.Fatalf("project should still exist for its owner: %v", err)
	}

	if stillExists.ID != project.ID {
		t.Fatalf("unexpected project ID: got %d, want %d", stillExists.ID, project.ID)
	}
}

func TestRepositoryUpdateAndDeleteByOwner(t *testing.T) {
	pool := newProjectIntegrationPool(t)
	repo := NewRepository(pool)

	ctx := context.Background()
	ownerID := createProjectTestUser(t, pool)

	project := &Project{
		OwnerID: ownerID,
		Name:    "Original Project",
	}

	if err := repo.Create(ctx, project); err != nil {
		t.Fatalf("create project: %v", err)
	}

	originalUpdatedAt := project.UpdatedAt

	updatedDescription := "Updated project description"

	project.Name = "Updated Project"
	project.Description = &updatedDescription

	if err := repo.Update(ctx, project); err != nil {
		t.Fatalf("update project: %v", err)
	}

	if project.UpdatedAt.Before(originalUpdatedAt) {
		t.Error("updated_at moved backwards")
	}

	got, err := repo.GetByIDForUser(ctx, project.ID, ownerID)
	if err != nil {
		t.Fatalf("get updated project: %v", err)
	}

	if got.Name != "Updated Project" {
		t.Errorf("name = %q, want %q", got.Name, "Updated Project")
	}

	if got.Description == nil || *got.Description != updatedDescription {
		t.Errorf("description = %v, want %q", got.Description, updatedDescription)
	}

	deleted, err := repo.Delete(ctx, project.ID, ownerID)
	if err != nil {
		t.Fatalf("delete project: %v", err)
	}

	if !deleted {
		t.Fatal("expected owner to delete their project")
	}

	_, err = repo.GetByIDForUser(ctx, project.ID, ownerID)
	if !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("expected pgx.ErrNoRows after deletion, got %v", err)
	}

	deleted, err = repo.Delete(ctx, project.ID, ownerID)
	if err != nil {
		t.Fatalf("delete nonexistent project: %v", err)
	}

	if deleted {
		t.Fatal("expected false when deleting a nonexistent project")
	}
}
