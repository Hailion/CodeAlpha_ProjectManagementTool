package tasks

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

var (
	ErrInvalidInput = errors.New("invalid task input")
	ErrNotFound     = errors.New("task or project not found")
)

const (
	DefaultPageSize = 20
	MaxPageSize     = 100
	MaxTitleLength  = 200
)

type taskRepository interface {
	Create(ctx context.Context, task *Task, ownerID int64) error

	ListByProjectAndOwner(
		ctx context.Context,
		projectID int64,
		ownerID int64,
		limit int,
		offset int,
	) ([]Task, error)

	GetByIDAndProjectAndOwner(
		ctx context.Context,
		taskID int64,
		projectID int64,
		ownerID int64,
	) (*Task, error)

	Update(ctx context.Context, task *Task, ownerID int64) error

	Delete(
		ctx context.Context,
		taskID int64,
		projectID int64,
		ownerID int64,
	) (bool, error)
}

type Service struct {
	repo taskRepository
}

func NewService(repo taskRepository) *Service {
	return &Service{repo: repo}
}

type CreateTaskInput struct {
	Title       string       `json:"title"`
	Description *string      `json:"description"`
	Status      TaskStatus   `json:"status"`
	Priority    TaskPriority `json:"priority"`
	DueDate     *Date        `json:"due_date"`
}

type UpdateTaskInput struct {
	Title       string       `json:"title"`
	Description *string      `json:"description"`
	Status      TaskStatus   `json:"status"`
	Priority    TaskPriority `json:"priority"`
	DueDate     *Date        `json:"due_date"`
}

type ListTasksInput struct {
	Page     int
	PageSize int
}

func (s *Service) Create(
	ctx context.Context,
	projectID int64,
	ownerID int64,
	input CreateTaskInput,
) (*Task, error) {
	if err := validateIDs(projectID, ownerID); err != nil {
		return nil, err
	}

	title, err := validateTitle(input.Title)
	if err != nil {
		return nil, err
	}

	status := input.Status
	if status == "" {
		status = TaskStatusTodo
	}
	if !status.IsValid() {
		return nil, fmt.Errorf("%w: unsupported task status", ErrInvalidInput)
	}

	priority := input.Priority
	if priority == "" {
		priority = TaskPriorityMedium
	}
	if !priority.IsValid() {
		return nil, fmt.Errorf("%w: unsupported task priority", ErrInvalidInput)
	}

	dueDate, err := normalizeDueDate(input.DueDate)
	if err != nil {
		return nil, err
	}

	task := &Task{
		ProjectID:   projectID,
		Title:       title,
		Description: normalizeDescription(input.Description),
		Status:      status,
		Priority:    priority,
		DueDate:     dueDate,
	}

	if err := s.repo.Create(ctx, task, ownerID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("%w: project", ErrNotFound)
		}

		return nil, fmt.Errorf("create task: %w", err)
	}

	return task, nil
}

func (s *Service) List(
	ctx context.Context,
	projectID int64,
	ownerID int64,
	input ListTasksInput,
) ([]Task, error) {
	if err := validateIDs(projectID, ownerID); err != nil {
		return nil, err
	}

	page := input.Page
	if page == 0 {
		page = 1
	}
	if page < 1 {
		return nil, fmt.Errorf("%w: page must be greater than zero", ErrInvalidInput)
	}

	pageSize := input.PageSize
	if pageSize == 0 {
		pageSize = DefaultPageSize
	}
	if pageSize < 1 || pageSize > MaxPageSize {
		return nil, fmt.Errorf(
			"%w: page size must be between 1 and %d",
			ErrInvalidInput,
			MaxPageSize,
		)
	}

	// Prevent integer overflow when calculating the SQL offset.
	maxInt := int(^uint(0) >> 1)
	if page-1 > maxInt/pageSize {
		return nil, fmt.Errorf("%w: requested page is too large", ErrInvalidInput)
	}

	offset := (page - 1) * pageSize

	tasks, err := s.repo.ListByProjectAndOwner(
		ctx,
		projectID,
		ownerID,
		pageSize,
		offset,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("%w: project", ErrNotFound)
		}

		return nil, fmt.Errorf("list tasks: %w", err)
	}

	return tasks, nil
}

func (s *Service) Get(
	ctx context.Context,
	taskID int64,
	projectID int64,
	ownerID int64,
) (*Task, error) {
	if err := validateIDs(taskID, projectID, ownerID); err != nil {
		return nil, err
	}

	task, err := s.repo.GetByIDAndProjectAndOwner(
		ctx,
		taskID,
		projectID,
		ownerID,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("%w: task", ErrNotFound)
		}

		return nil, fmt.Errorf("get task: %w", err)
	}

	return task, nil
}

func (s *Service) Update(
	ctx context.Context,
	taskID int64,
	projectID int64,
	ownerID int64,
	input UpdateTaskInput,
) (*Task, error) {
	if err := validateIDs(taskID, projectID, ownerID); err != nil {
		return nil, err
	}

	title, err := validateTitle(input.Title)
	if err != nil {
		return nil, err
	}

	if !input.Status.IsValid() {
		return nil, fmt.Errorf("%w: unsupported or missing task status", ErrInvalidInput)
	}

	if !input.Priority.IsValid() {
		return nil, fmt.Errorf("%w: unsupported or missing task priority", ErrInvalidInput)
	}

	dueDate, err := normalizeDueDate(input.DueDate)
	if err != nil {
		return nil, err
	}

	task := &Task{
		ID:          taskID,
		ProjectID:   projectID,
		Title:       title,
		Description: normalizeDescription(input.Description),
		Status:      input.Status,
		Priority:    input.Priority,
		DueDate:     dueDate,
	}

	if err := s.repo.Update(ctx, task, ownerID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("%w: task", ErrNotFound)
		}

		return nil, fmt.Errorf("update task: %w", err)
	}

	return task, nil
}

func (s *Service) Delete(
	ctx context.Context,
	taskID int64,
	projectID int64,
	ownerID int64,
) error {
	if err := validateIDs(taskID, projectID, ownerID); err != nil {
		return err
	}

	deleted, err := s.repo.Delete(ctx, taskID, projectID, ownerID)
	if err != nil {
		return fmt.Errorf("delete task: %w", err)
	}

	if !deleted {
		return fmt.Errorf("%w: task", ErrNotFound)
	}

	return nil
}

func validateIDs(ids ...int64) error {
	for _, id := range ids {
		if id <= 0 {
			return fmt.Errorf("%w: identifiers must be positive", ErrInvalidInput)
		}
	}

	return nil
}

func validateTitle(value string) (string, error) {
	title := strings.TrimSpace(value)

	if title == "" {
		return "", fmt.Errorf("%w: title is required", ErrInvalidInput)
	}

	if utf8.RuneCountInString(title) > MaxTitleLength {
		return "", fmt.Errorf(
			"%w: title cannot exceed %d characters",
			ErrInvalidInput,
			MaxTitleLength,
		)
	}

	return title, nil
}

func normalizeDescription(value *string) *string {
	if value == nil {
		return nil
	}

	description := strings.TrimSpace(*value)
	if description == "" {
		return nil
	}

	return &description
}

func normalizeDueDate(value *Date) (*Date, error) {
	if value == nil {
		return nil, nil
	}

	if value.Time.IsZero() {
		return nil, fmt.Errorf("%w: due date cannot be zero", ErrInvalidInput)
	}

	date := NewDate(value.Time)
	return &date, nil
}
