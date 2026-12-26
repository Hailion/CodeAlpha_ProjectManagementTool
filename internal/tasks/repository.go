package tasks

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Repository struct {
	db *pgxpool.Pool
}

func NewRepository(db *pgxpool.Pool) *Repository {
	return &Repository{db: db}
}

// IsAssigneeAssignable reports whether the specified user exists
// and has verified their email address.
func (r *Repository) IsAssigneeAssignable(
	ctx context.Context,
	userID int64,
) (bool, error) {
	var assignable bool

	err := r.db.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM users
			WHERE id = $1
			  AND email_verified_at IS NOT NULL
		)
	`, userID).Scan(&assignable)
	if err != nil {
		return false, fmt.Errorf("check assignee eligibility: %w", err)
	}

	return assignable, nil
}

// Create inserts a task only when the specified project belongs to ownerID.
// A non-null assignee must be an existing, email-verified user.
func (r *Repository) Create(
	ctx context.Context,
	task *Task,
	ownerID int64,
) error {
	query := `
		INSERT INTO tasks (
			project_id,
			assignee_id,
			title,
			description,
			status,
			priority,
			due_date
		)
		SELECT
			p.id,
			$3,
			$4,
			$5,
			$6,
			$7,
			$8
		FROM projects p
		WHERE p.id = $1
		  AND p.owner_id = $2
		  AND (
			$3::BIGINT IS NULL
			OR EXISTS (
				SELECT 1
				FROM users u
				WHERE u.id = $3
				  AND u.email_verified_at IS NOT NULL
			)
		  )
		RETURNING
			id,
			project_id,
			assignee_id,
			title,
			description,
			status,
			priority,
			due_date,
			created_at,
			updated_at
	`

	created, err := scanTask(r.db.QueryRow(
		ctx,
		query,
		task.ProjectID,
		ownerID,
		nullableInt8(task.AssigneeID),
		task.Title,
		nullableText(task.Description),
		string(task.Status),
		string(task.Priority),
		taskDateParam(task.DueDate),
	))
	if err != nil {
		return fmt.Errorf("create task: %w", err)
	}

	*task = *created

	return nil
}

// ListByProjectAndOwner returns a paginated list of tasks belonging to a
// project owned by ownerID. An empty slice is returned when no tasks exist.
func (r *Repository) ListByProjectAndOwner(
	ctx context.Context,
	projectID int64,
	ownerID int64,
	limit int,
	offset int,
) ([]Task, error) {
	if limit < 1 {
		return nil, fmt.Errorf("list tasks: limit must be greater than zero")
	}

	if offset < 0 {
		return nil, fmt.Errorf("list tasks: offset cannot be negative")
	}

	var authorized bool
	err := r.db.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM projects
			WHERE id = $1
			  AND owner_id = $2
		)
	`, projectID, ownerID).Scan(&authorized)
	if err != nil {
		return nil, fmt.Errorf("check project ownership: %w", err)
	}

	if !authorized {
		return nil, fmt.Errorf("list tasks: %w", pgx.ErrNoRows)
	}

	query := `
		SELECT
			t.id,
			t.project_id,
			t.assignee_id,
			t.title,
			t.description,
			t.status,
			t.priority,
			t.due_date,
			t.created_at,
			t.updated_at
		FROM tasks t
		WHERE t.project_id = $1
		ORDER BY t.created_at DESC, t.id DESC
		LIMIT $2 OFFSET $3
	`

	rows, err := r.db.Query(ctx, query, projectID, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("list tasks: %w", err)
	}
	defer rows.Close()

	tasks := make([]Task, 0)

	for rows.Next() {
		task, err := scanTask(rows)
		if err != nil {
			return nil, fmt.Errorf("list tasks: %w", err)
		}

		tasks = append(tasks, *task)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list tasks: %w", err)
	}

	return tasks, nil
}

// GetByIDAndProjectAndOwner retrieves a task only when its parent project
// belongs to ownerID.
func (r *Repository) GetByIDAndProjectAndOwner(
	ctx context.Context,
	taskID int64,
	projectID int64,
	ownerID int64,
) (*Task, error) {
	query := `
		SELECT
			t.id,
			t.project_id,
			t.assignee_id,
			t.title,
			t.description,
			t.status,
			t.priority,
			t.due_date,
			t.created_at,
			t.updated_at
		FROM tasks t
		INNER JOIN projects p
			ON p.id = t.project_id
		WHERE t.id = $1
		  AND t.project_id = $2
		  AND p.owner_id = $3
	`

	task, err := scanTask(
		r.db.QueryRow(ctx, query, taskID, projectID, ownerID),
	)
	if err != nil {
		return nil, fmt.Errorf("get task: %w", err)
	}

	return task, nil
}

// Update modifies a task only when its parent project belongs to ownerID.
// A non-null assignee must be an existing, email-verified user.
func (r *Repository) Update(
	ctx context.Context,
	task *Task,
	ownerID int64,
) error {
	query := `
		UPDATE tasks t
		SET assignee_id = $4,
			title = $5,
			description = $6,
			status = $7,
			priority = $8,
			due_date = $9,
			updated_at = NOW()
		FROM projects p
		WHERE t.id = $1
		  AND t.project_id = $2
		  AND p.id = t.project_id
		  AND p.owner_id = $3
		  AND (
			$4::BIGINT IS NULL
			OR EXISTS (
				SELECT 1
				FROM users u
				WHERE u.id = $4
				  AND u.email_verified_at IS NOT NULL
			)
		  )
		RETURNING
			t.id,
			t.project_id,
			t.assignee_id,
			t.title,
			t.description,
			t.status,
			t.priority,
			t.due_date,
			t.created_at,
			t.updated_at
	`

	updated, err := scanTask(r.db.QueryRow(
		ctx,
		query,
		task.ID,
		task.ProjectID,
		ownerID,
		nullableInt8(task.AssigneeID),
		task.Title,
		nullableText(task.Description),
		string(task.Status),
		string(task.Priority),
		taskDateParam(task.DueDate),
	))
	if err != nil {
		return fmt.Errorf("update task: %w", err)
	}

	*task = *updated

	return nil
}

// Delete removes a task only when its parent project belongs to ownerID.
// It returns false when no matching task is found.
func (r *Repository) Delete(
	ctx context.Context,
	taskID int64,
	projectID int64,
	ownerID int64,
) (bool, error) {
	query := `
		DELETE FROM tasks t
		USING projects p
		WHERE t.id = $1
		  AND t.project_id = $2
		  AND p.id = t.project_id
		  AND p.owner_id = $3
	`

	result, err := r.db.Exec(
		ctx,
		query,
		taskID,
		projectID,
		ownerID,
	)
	if err != nil {
		return false, fmt.Errorf("delete task: %w", err)
	}

	return result.RowsAffected() == 1, nil
}

func scanTask(row pgx.Row) (*Task, error) {
	task := &Task{}

	var assigneeID pgtype.Int8
	var description pgtype.Text
	var dueDate pgtype.Date

	err := row.Scan(
		&task.ID,
		&task.ProjectID,
		&assigneeID,
		&task.Title,
		&description,
		&task.Status,
		&task.Priority,
		&dueDate,
		&task.CreatedAt,
		&task.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}

	if assigneeID.Valid {
		task.AssigneeID = &assigneeID.Int64
	}

	if description.Valid {
		task.Description = &description.String
	}

	if dueDate.Valid {
		date := NewDate(dueDate.Time)
		task.DueDate = &date
	}

	return task, nil
}

func nullableInt8(value *int64) pgtype.Int8 {
	if value == nil {
		return pgtype.Int8{}
	}

	return pgtype.Int8{
		Int64: *value,
		Valid: true,
	}
}

func nullableText(value *string) pgtype.Text {
	if value == nil {
		return pgtype.Text{}
	}

	return pgtype.Text{
		String: *value,
		Valid:  true,
	}
}

func taskDateParam(value *Date) pgtype.Date {
	if value == nil {
		return pgtype.Date{}
	}

	date := NewDate(value.Time)

	return pgtype.Date{
		Time:  date.Time,
		Valid: true,
	}
}
