package tasks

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

var taskTestSchemaCounter atomic.Uint64

func newTaskIntegrationPool(t *testing.T) *pgxpool.Pool {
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
		"tasks_test_%d_%d",
		time.Now().UnixNano(),
		taskTestSchemaCounter.Add(1),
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

		CREATE TABLE tasks (
			id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
			project_id BIGINT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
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
	`)
	if err != nil {
		t.Fatalf("create isolated task test tables: %v", err)
	}

	return testPool
}

func createTaskTestUser(t *testing.T, pool *pgxpool.Pool) int64 {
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
		"Task",
		"Test",
		fmt.Sprintf(
			"task-test-%d@example.com",
			taskTestSchemaCounter.Add(1),
		),
		"test-password-hash",
	).Scan(&userID)

	if err != nil {
		t.Fatalf("create task test user: %v", err)
	}

	return userID
}

func createTaskTestProject(
	t *testing.T,
	pool *pgxpool.Pool,
	ownerID int64,
) int64 {
	t.Helper()

	var projectID int64

	err := pool.QueryRow(
		context.Background(),
		`
			INSERT INTO projects (owner_id, name)
			VALUES ($1, $2)
			RETURNING id
		`,
		ownerID,
		"Task Test Project",
	).Scan(&projectID)

	if err != nil {
		t.Fatalf("create task test project: %v", err)
	}

	return projectID
}

func TestRepositoryCreateAndGet(t *testing.T) {
	pool := newTaskIntegrationPool(t)
	repo := NewRepository(pool)

	ctx := context.Background()
	ownerID := createTaskTestUser(t, pool)
	projectID := createTaskTestProject(t, pool, ownerID)

	description := "Test task description"
	dueDate, err := ParseDate("2026-12-31")
	if err != nil {
		t.Fatalf("parse due date: %v", err)
	}

	task := &Task{
		ProjectID:   projectID,
		Title:       "Test Task",
		Description: &description,
		Status:      TaskStatusInProgress,
		Priority:    TaskPriorityHigh,
		DueDate:     &dueDate,
	}

	if err := repo.Create(ctx, task, ownerID); err != nil {
		t.Fatalf("create task: %v", err)
	}

	if task.ID <= 0 {
		t.Fatalf("expected positive task ID, got %d", task.ID)
	}

	if task.ProjectID != projectID {
		t.Fatalf("project ID = %d, want %d", task.ProjectID, projectID)
	}

	if task.Description == nil || *task.Description != description {
		t.Fatalf("description = %v, want %q", task.Description, description)
	}

	if task.DueDate == nil || task.DueDate.Format(dateLayout) != "2026-12-31" {
		t.Fatalf("due date = %v, want 2026-12-31", task.DueDate)
	}

	if task.CreatedAt.IsZero() || task.UpdatedAt.IsZero() {
		t.Fatal("expected database timestamps to be populated")
	}

	got, err := repo.GetByIDAndProjectAndOwner(
		ctx,
		task.ID,
		projectID,
		ownerID,
	)
	if err != nil {
		t.Fatalf("get task: %v", err)
	}

	if got.Title != task.Title {
		t.Errorf("title = %q, want %q", got.Title, task.Title)
	}

	if got.Status != TaskStatusInProgress {
		t.Errorf("status = %q, want %q", got.Status, TaskStatusInProgress)
	}

	if got.Priority != TaskPriorityHigh {
		t.Errorf("priority = %q, want %q", got.Priority, TaskPriorityHigh)
	}
}

func TestRepositoryCreateWithNilOptionalFields(t *testing.T) {
	pool := newTaskIntegrationPool(t)
	repo := NewRepository(pool)

	ctx := context.Background()
	ownerID := createTaskTestUser(t, pool)
	projectID := createTaskTestProject(t, pool, ownerID)

	task := &Task{
		ProjectID: projectID,
		Title:     "Task Without Optional Fields",
		Status:    TaskStatusTodo,
		Priority:  TaskPriorityMedium,
	}

	if err := repo.Create(ctx, task, ownerID); err != nil {
		t.Fatalf("create task: %v", err)
	}

	got, err := repo.GetByIDAndProjectAndOwner(
		ctx,
		task.ID,
		projectID,
		ownerID,
	)
	if err != nil {
		t.Fatalf("get task: %v", err)
	}

	if got.Description != nil {
		t.Errorf("expected nil description, got %q", *got.Description)
	}

	if got.DueDate != nil {
		t.Errorf("expected nil due date, got %v", got.DueDate)
	}
}

func TestRepositoryCreateRejectsAnotherOwnersProject(t *testing.T) {
	pool := newTaskIntegrationPool(t)
	repo := NewRepository(pool)

	ctx := context.Background()
	ownerID := createTaskTestUser(t, pool)
	otherOwnerID := createTaskTestUser(t, pool)
	projectID := createTaskTestProject(t, pool, ownerID)

	task := &Task{
		ProjectID: projectID,
		Title:     "Unauthorized Task",
		Status:    TaskStatusTodo,
		Priority:  TaskPriorityMedium,
	}

	err := repo.Create(ctx, task, otherOwnerID)
	if !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("create with another owner error = %v, want pgx.ErrNoRows", err)
	}
}

func TestRepositoryListPaginationAndOwnership(t *testing.T) {
	pool := newTaskIntegrationPool(t)
	repo := NewRepository(pool)

	ctx := context.Background()
	ownerID := createTaskTestUser(t, pool)
	otherOwnerID := createTaskTestUser(t, pool)

	projectID := createTaskTestProject(t, pool, ownerID)
	otherProjectID := createTaskTestProject(t, pool, otherOwnerID)

	for _, title := range []string{"First", "Second", "Third"} {
		task := &Task{
			ProjectID: projectID,
			Title:     title,
			Status:    TaskStatusTodo,
			Priority:  TaskPriorityMedium,
		}

		if err := repo.Create(ctx, task, ownerID); err != nil {
			t.Fatalf("create task %q: %v", title, err)
		}
	}

	otherTask := &Task{
		ProjectID: otherProjectID,
		Title:     "Another Owner Task",
		Status:    TaskStatusTodo,
		Priority:  TaskPriorityMedium,
	}

	if err := repo.Create(ctx, otherTask, otherOwnerID); err != nil {
		t.Fatalf("create other owner's task: %v", err)
	}

	page, err := repo.ListByProjectAndOwner(ctx, projectID, ownerID, 2, 0)
	if err != nil {
		t.Fatalf("list first page: %v", err)
	}

	if len(page) != 2 {
		t.Fatalf("first page length = %d, want 2", len(page))
	}

	if page[0].ID <= page[1].ID {
		t.Errorf("expected descending ID order, got %d then %d", page[0].ID, page[1].ID)
	}

	nextPage, err := repo.ListByProjectAndOwner(ctx, projectID, ownerID, 2, 2)
	if err != nil {
		t.Fatalf("list second page: %v", err)
	}

	if len(nextPage) != 1 {
		t.Fatalf("second page length = %d, want 1", len(nextPage))
	}

	unauthorized, err := repo.ListByProjectAndOwner(
		ctx,
		projectID,
		otherOwnerID,
		20,
		0,
	)
	if err != nil {
		t.Fatalf("list with another owner: %v", err)
	}

	if len(unauthorized) != 0 {
		t.Errorf("expected no tasks for another owner, got %d", len(unauthorized))
	}
}

func TestRepositoryListEmptyAndRejectsInvalidPagination(t *testing.T) {
	pool := newTaskIntegrationPool(t)
	repo := NewRepository(pool)

	ctx := context.Background()
	ownerID := createTaskTestUser(t, pool)
	projectID := createTaskTestProject(t, pool, ownerID)

	got, err := repo.ListByProjectAndOwner(ctx, projectID, ownerID, 20, 0)
	if err != nil {
		t.Fatalf("list empty project: %v", err)
	}

	if got == nil || len(got) != 0 {
		t.Fatalf("expected non-nil empty slice, got %#v", got)
	}

	if _, err := repo.ListByProjectAndOwner(ctx, projectID, ownerID, 0, 0); err == nil {
		t.Fatal("expected error for zero limit")
	}

	if _, err := repo.ListByProjectAndOwner(ctx, projectID, ownerID, 20, -1); err == nil {
		t.Fatal("expected error for negative offset")
	}
}

func TestRepositoryGetRejectsAnotherOwner(t *testing.T) {
	pool := newTaskIntegrationPool(t)
	repo := NewRepository(pool)

	ctx := context.Background()
	ownerID := createTaskTestUser(t, pool)
	otherOwnerID := createTaskTestUser(t, pool)
	projectID := createTaskTestProject(t, pool, ownerID)

	task := &Task{
		ProjectID: projectID,
		Title:     "Private Task",
		Status:    TaskStatusTodo,
		Priority:  TaskPriorityMedium,
	}

	if err := repo.Create(ctx, task, ownerID); err != nil {
		t.Fatalf("create task: %v", err)
	}

	_, err := repo.GetByIDAndProjectAndOwner(
		ctx,
		task.ID,
		projectID,
		otherOwnerID,
	)

	if !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("get with another owner error = %v, want pgx.ErrNoRows", err)
	}
}

func TestRepositoryUpdate(t *testing.T) {
	pool := newTaskIntegrationPool(t)
	repo := NewRepository(pool)

	ctx := context.Background()
	ownerID := createTaskTestUser(t, pool)
	projectID := createTaskTestProject(t, pool, ownerID)

	task := &Task{
		ProjectID: projectID,
		Title:     "Original Title",
		Status:    TaskStatusTodo,
		Priority:  TaskPriorityLow,
	}

	if err := repo.Create(ctx, task, ownerID); err != nil {
		t.Fatalf("create task: %v", err)
	}

	originalUpdatedAt := task.UpdatedAt

	description := "Updated description"
	task.Title = "Updated Title"
	task.Description = &description
	task.Status = TaskStatusDone
	task.Priority = TaskPriorityHigh

	if err := repo.Update(ctx, task, ownerID); err != nil {
		t.Fatalf("update task: %v", err)
	}

	if task.Title != "Updated Title" {
		t.Errorf("title = %q, want Updated Title", task.Title)
	}

	if task.Status != TaskStatusDone {
		t.Errorf("status = %q, want %q", task.Status, TaskStatusDone)
	}

	if task.Priority != TaskPriorityHigh {
		t.Errorf("priority = %q, want %q", task.Priority, TaskPriorityHigh)
	}

	if task.Description == nil || *task.Description != description {
		t.Errorf("description = %v, want %q", task.Description, description)
	}

	if task.UpdatedAt.Before(originalUpdatedAt) {
		t.Error("updated_at moved backwards")
	}
}

func TestRepositoryUpdateRejectsAnotherOwner(t *testing.T) {
	pool := newTaskIntegrationPool(t)
	repo := NewRepository(pool)

	ctx := context.Background()
	ownerID := createTaskTestUser(t, pool)
	otherOwnerID := createTaskTestUser(t, pool)
	projectID := createTaskTestProject(t, pool, ownerID)

	task := &Task{
		ProjectID: projectID,
		Title:     "Private Task",
		Status:    TaskStatusTodo,
		Priority:  TaskPriorityMedium,
	}

	if err := repo.Create(ctx, task, ownerID); err != nil {
		t.Fatalf("create task: %v", err)
	}

	task.Title = "Unauthorized Update"

	err := repo.Update(ctx, task, otherOwnerID)
	if !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("update with another owner error = %v, want pgx.ErrNoRows", err)
	}
}

func TestRepositoryDeleteAndOwnership(t *testing.T) {
	pool := newTaskIntegrationPool(t)
	repo := NewRepository(pool)

	ctx := context.Background()
	ownerID := createTaskTestUser(t, pool)
	otherOwnerID := createTaskTestUser(t, pool)
	projectID := createTaskTestProject(t, pool, ownerID)

	task := &Task{
		ProjectID: projectID,
		Title:     "Task To Delete",
		Status:    TaskStatusTodo,
		Priority:  TaskPriorityMedium,
	}

	if err := repo.Create(ctx, task, ownerID); err != nil {
		t.Fatalf("create task: %v", err)
	}

	deleted, err := repo.Delete(ctx, task.ID, projectID, otherOwnerID)
	if err != nil {
		t.Fatalf("delete with another owner: %v", err)
	}

	if deleted {
		t.Fatal("another owner must not be able to delete the task")
	}

	deleted, err = repo.Delete(ctx, task.ID, projectID, ownerID)
	if err != nil {
		t.Fatalf("delete task: %v", err)
	}

	if !deleted {
		t.Fatal("expected task to be deleted")
	}

	deleted, err = repo.Delete(ctx, task.ID, projectID, ownerID)
	if err != nil {
		t.Fatalf("delete missing task: %v", err)
	}

	if deleted {
		t.Fatal("expected false when deleting a missing task")
	}
}
