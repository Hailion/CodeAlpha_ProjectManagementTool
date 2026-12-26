package tasks

import (
	"context"
	"errors"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type mockTaskRepository struct {
	createFn               func(context.Context, *Task, int64) error
	listFn                 func(context.Context, int64, int64, int, int) ([]Task, error)
	getFn                  func(context.Context, int64, int64, int64) (*Task, error)
	updateFn               func(context.Context, *Task, int64) error
	deleteFn               func(context.Context, int64, int64, int64) (bool, error)
	isAssigneeAssignableFn func(context.Context, int64) (bool, error)
}

func (m *mockTaskRepository) IsAssigneeAssignable(
	ctx context.Context,
	userID int64,
) (bool, error) {
	if m.isAssigneeAssignableFn != nil {
		return m.isAssigneeAssignableFn(ctx, userID)
	}
	return false, errors.New("unexpected IsAssigneeAssignable call")
}

func (m *mockTaskRepository) Create(
	ctx context.Context,
	task *Task,
	ownerID int64,
) error {
	if m.createFn != nil {
		return m.createFn(ctx, task, ownerID)
	}
	return errors.New("unexpected Create call")
}

func (m *mockTaskRepository) ListByProjectAndOwner(
	ctx context.Context,
	projectID int64,
	ownerID int64,
	limit int,
	offset int,
) ([]Task, error) {
	if m.listFn != nil {
		return m.listFn(ctx, projectID, ownerID, limit, offset)
	}
	return nil, errors.New("unexpected List call")
}

func (m *mockTaskRepository) GetByIDAndProjectAndOwner(
	ctx context.Context,
	taskID int64,
	projectID int64,
	ownerID int64,
) (*Task, error) {
	if m.getFn != nil {
		return m.getFn(ctx, taskID, projectID, ownerID)
	}
	return nil, errors.New("unexpected Get call")
}

func (m *mockTaskRepository) Update(
	ctx context.Context,
	task *Task,
	ownerID int64,
) error {
	if m.updateFn != nil {
		return m.updateFn(ctx, task, ownerID)
	}
	return errors.New("unexpected Update call")
}

func (m *mockTaskRepository) Delete(
	ctx context.Context,
	taskID int64,
	projectID int64,
	ownerID int64,
) (bool, error) {
	if m.deleteFn != nil {
		return m.deleteFn(ctx, taskID, projectID, ownerID)
	}
	return false, errors.New("unexpected Delete call")
}

func TestServiceCreate(t *testing.T) {
	tests := []struct {
		name          string
		input         CreateTaskInput
		repositoryFn  func(context.Context, *Task, int64) error
		expectedError error
		assertTask    func(*testing.T, *Task)
	}{
		{
			name: "creates task with defaults and normalized fields",
			input: CreateTaskInput{
				Title:       "  Prepare report  ",
				Description: stringPointer("  Project report  "),
			},
			repositoryFn: func(_ context.Context, task *Task, ownerID int64) error {
				require.Equal(t, int64(10), ownerID)
				require.Equal(t, int64(20), task.ProjectID)
				require.Equal(t, "Prepare report", task.Title)
				require.Equal(t, "Project report", *task.Description)
				require.Equal(t, TaskStatusTodo, task.Status)
				require.Equal(t, TaskPriorityMedium, task.Priority)

				task.ID = 30
				task.CreatedAt = time.Now()
				task.UpdatedAt = task.CreatedAt
				return nil
			},
			assertTask: func(t *testing.T, task *Task) {
				require.Equal(t, int64(30), task.ID)
				require.Equal(t, int64(20), task.ProjectID)
				require.Equal(t, "Prepare report", task.Title)
				require.Equal(t, TaskStatusTodo, task.Status)
				require.Equal(t, TaskPriorityMedium, task.Priority)
			},
		},
		{
			name: "creates task with explicit status and priority",
			input: CreateTaskInput{
				Title:    "Implement endpoint",
				Status:   TaskStatusInProgress,
				Priority: TaskPriorityHigh,
			},
			repositoryFn: func(_ context.Context, task *Task, _ int64) error {
				require.Equal(t, TaskStatusInProgress, task.Status)
				require.Equal(t, TaskPriorityHigh, task.Priority)
				return nil
			},
			assertTask: func(t *testing.T, task *Task) {
				require.Equal(t, TaskStatusInProgress, task.Status)
				require.Equal(t, TaskPriorityHigh, task.Priority)
			},
		},
		{
			name: "normalizes empty description to nil",
			input: CreateTaskInput{
				Title:       "Task title",
				Description: stringPointer("   "),
			},
			repositoryFn: func(_ context.Context, task *Task, _ int64) error {
				require.Nil(t, task.Description)
				return nil
			},
			assertTask: func(t *testing.T, task *Task) {
				require.Nil(t, task.Description)
			},
		},
		{
			name: "rejects empty title",
			input: CreateTaskInput{
				Title: "   ",
			},
			expectedError: ErrInvalidInput,
		},
		{
			name: "rejects title exceeding maximum length",
			input: CreateTaskInput{
				Title: string(make([]byte, MaxTitleLength+1)),
			},
			expectedError: ErrInvalidInput,
		},
		{
			name: "rejects invalid status",
			input: CreateTaskInput{
				Title:  "Task title",
				Status: TaskStatus("blocked"),
			},
			expectedError: ErrInvalidInput,
		},
		{
			name: "rejects invalid priority",
			input: CreateTaskInput{
				Title:    "Task title",
				Priority: TaskPriority("urgent"),
			},
			expectedError: ErrInvalidInput,
		},
		{
			name: "translates missing project into not found",
			input: CreateTaskInput{
				Title: "Task title",
			},
			repositoryFn: func(_ context.Context, _ *Task, _ int64) error {
				return pgx.ErrNoRows
			},
			expectedError: ErrNotFound,
		},
		{
			name: "wraps repository errors",
			input: CreateTaskInput{
				Title: "Task title",
			},
			repositoryFn: func(_ context.Context, _ *Task, _ int64) error {
				return errors.New("database unavailable")
			},
			expectedError: errors.New("repository error"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &mockTaskRepository{
				createFn: tt.repositoryFn,
			}
			service := NewService(repo)

			task, err := service.Create(
				context.Background(),
				20,
				10,
				tt.input,
			)

			if tt.expectedError != nil {
				require.Error(t, err)

				if errors.Is(tt.expectedError, ErrInvalidInput) ||
					errors.Is(tt.expectedError, ErrNotFound) {
					require.ErrorIs(t, err, tt.expectedError)
				} else if tt.name == "wraps repository errors" {
					require.ErrorContains(t, err, "database unavailable")
				}
				require.Nil(t, task)
				return
			}

			require.NoError(t, err)
			require.NotNil(t, task)
			if tt.assertTask != nil {
				tt.assertTask(t, task)
			}
		})
	}
}

func TestServiceCreateRejectsInvalidIDs(t *testing.T) {
	service := NewService(&mockTaskRepository{})

	tests := []struct {
		name      string
		projectID int64
		ownerID   int64
	}{
		{"zero project ID", 0, 10},
		{"negative project ID", -1, 10},
		{"zero owner ID", 20, 0},
		{"negative owner ID", 20, -1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := service.Create(
				context.Background(),
				tt.projectID,
				tt.ownerID,
				CreateTaskInput{Title: "Task title"},
			)

			require.ErrorIs(t, err, ErrInvalidInput)
		})
	}
}

func TestServiceCreateValidatesUnicodeTitleLength(t *testing.T) {
	repo := &mockTaskRepository{
		createFn: func(_ context.Context, _ *Task, _ int64) error {
			return nil
		},
	}
	service := NewService(repo)

	validTitle := ""
	for range MaxTitleLength {
		validTitle += "界"
	}

	_, err := service.Create(
		context.Background(),
		20,
		10,
		CreateTaskInput{Title: validTitle},
	)
	require.NoError(t, err)

	invalidTitle := validTitle + "界"
	_, err = service.Create(
		context.Background(),
		20,
		10,
		CreateTaskInput{Title: invalidTitle},
	)
	require.ErrorIs(t, err, ErrInvalidInput)
}

func TestServiceCreateNormalizesDueDate(t *testing.T) {
	location := time.FixedZone("UTC+3", 3*60*60)
	inputDate := Date{
		Time: time.Date(2026, 12, 24, 15, 30, 0, 0, location),
	}

	repo := &mockTaskRepository{
		createFn: func(_ context.Context, task *Task, _ int64) error {
			require.NotNil(t, task.DueDate)
			require.Equal(t, "2026-12-24", task.DueDate.Format(dateLayout))
			require.Equal(t, 0, task.DueDate.Hour())
			require.Equal(t, "UTC", task.DueDate.Location().String())
			return nil
		},
	}
	service := NewService(repo)

	_, err := service.Create(
		context.Background(),
		20,
		10,
		CreateTaskInput{
			Title:   "Task title",
			DueDate: &inputDate,
		},
	)

	require.NoError(t, err)
}

func TestServiceCreateRejectsZeroDueDate(t *testing.T) {
	service := NewService(&mockTaskRepository{})

	zeroDate := &Date{}
	_, err := service.Create(
		context.Background(),
		20,
		10,
		CreateTaskInput{
			Title:   "Task title",
			DueDate: zeroDate,
		},
	)

	require.ErrorIs(t, err, ErrInvalidInput)
}

func TestServiceList(t *testing.T) {
	tests := []struct {
		name           string
		input          ListTasksInput
		expectedLimit  int
		expectedOffset int
		expectedError  error
	}{
		{
			name:           "uses default pagination",
			input:          ListTasksInput{},
			expectedLimit:  DefaultPageSize,
			expectedOffset: 0,
		},
		{
			name: "uses custom pagination",
			input: ListTasksInput{
				Page:     3,
				PageSize: 10,
			},
			expectedLimit:  10,
			expectedOffset: 20,
		},
		{
			name: "rejects zero page",
			input: ListTasksInput{
				Page: -1,
			},
			expectedError: ErrInvalidInput,
		},
		{
			name: "rejects zero page size",
			input: ListTasksInput{
				PageSize: -1,
			},
			expectedError: ErrInvalidInput,
		},
		{
			name: "rejects page size above maximum",
			input: ListTasksInput{
				PageSize: MaxPageSize + 1,
			},
			expectedError: ErrInvalidInput,
		},
		{
			name: "rejects offset integer overflow",
			input: ListTasksInput{
				Page:     math.MaxInt,
				PageSize: MaxPageSize,
			},
			expectedError: ErrInvalidInput,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &mockTaskRepository{
				listFn: func(
					_ context.Context,
					projectID int64,
					ownerID int64,
					limit int,
					offset int,
				) ([]Task, error) {
					require.Equal(t, int64(20), projectID)
					require.Equal(t, int64(10), ownerID)
					require.Equal(t, tt.expectedLimit, limit)
					require.Equal(t, tt.expectedOffset, offset)
					return []Task{}, nil
				},
			}

			service := NewService(repo)
			result, err := service.List(
				context.Background(),
				20,
				10,
				tt.input,
			)

			if tt.expectedError != nil {
				require.ErrorIs(t, err, tt.expectedError)
				require.Nil(t, result)
				return
			}

			require.NoError(t, err)
			require.NotNil(t, result)
			require.Empty(t, result)
		})
	}
}

func TestServiceListRepositoryError(t *testing.T) {
	repositoryError := errors.New("database unavailable")
	repo := &mockTaskRepository{
		listFn: func(
			_ context.Context,
			_ int64,
			_ int64,
			_ int,
			_ int,
		) ([]Task, error) {
			return nil, repositoryError
		},
	}

	service := NewService(repo)
	_, err := service.List(
		context.Background(),
		20,
		10,
		ListTasksInput{},
	)

	require.Error(t, err)
	require.ErrorIs(t, err, repositoryError)
}

func TestServiceListTranslatesMissingProject(t *testing.T) {
	repo := &mockTaskRepository{
		listFn: func(
			_ context.Context,
			_ int64,
			_ int64,
			_ int,
			_ int,
		) ([]Task, error) {
			return nil, pgx.ErrNoRows
		},
	}

	service := NewService(repo)

	result, err := service.List(
		context.Background(),
		20,
		10,
		ListTasksInput{},
	)

	require.ErrorIs(t, err, ErrNotFound)
	require.Nil(t, result)
}

func TestServiceGet(t *testing.T) {
	expectedTask := &Task{
		ID:        30,
		ProjectID: 20,
		Title:     "Task title",
	}

	t.Run("returns task", func(t *testing.T) {
		repo := &mockTaskRepository{
			getFn: func(
				_ context.Context,
				taskID int64,
				projectID int64,
				ownerID int64,
			) (*Task, error) {
				require.Equal(t, int64(30), taskID)
				require.Equal(t, int64(20), projectID)
				require.Equal(t, int64(10), ownerID)
				return expectedTask, nil
			},
		}

		service := NewService(repo)
		task, err := service.Get(context.Background(), 30, 20, 10)

		require.NoError(t, err)
		require.Equal(t, expectedTask, task)
	})

	t.Run("translates missing task", func(t *testing.T) {
		repo := &mockTaskRepository{
			getFn: func(
				_ context.Context,
				_ int64,
				_ int64,
				_ int64,
			) (*Task, error) {
				return nil, pgx.ErrNoRows
			},
		}

		service := NewService(repo)
		task, err := service.Get(context.Background(), 30, 20, 10)

		require.ErrorIs(t, err, ErrNotFound)
		require.Nil(t, task)
	})

	t.Run("wraps repository error", func(t *testing.T) {
		repositoryError := errors.New("database unavailable")
		repo := &mockTaskRepository{
			getFn: func(
				_ context.Context,
				_ int64,
				_ int64,
				_ int64,
			) (*Task, error) {
				return nil, repositoryError
			},
		}

		service := NewService(repo)
		_, err := service.Get(context.Background(), 30, 20, 10)

		require.ErrorIs(t, err, repositoryError)
	})

	t.Run("rejects invalid identifiers", func(t *testing.T) {
		service := NewService(&mockTaskRepository{})
		_, err := service.Get(context.Background(), 0, 20, 10)

		require.ErrorIs(t, err, ErrInvalidInput)
	})
}

func TestServiceUpdate(t *testing.T) {
	validInput := UpdateTaskInput{
		Title:       "Updated task",
		Description: stringPointer("Updated description"),
		Status:      TaskStatusInProgress,
		Priority:    TaskPriorityHigh,
	}

	t.Run("updates task", func(t *testing.T) {
		repo := &mockTaskRepository{
			updateFn: func(_ context.Context, task *Task, ownerID int64) error {
				require.Equal(t, int64(10), ownerID)
				require.Equal(t, int64(30), task.ID)
				require.Equal(t, int64(20), task.ProjectID)
				require.Equal(t, "Updated task", task.Title)
				require.Equal(t, TaskStatusInProgress, task.Status)
				require.Equal(t, TaskPriorityHigh, task.Priority)

				task.UpdatedAt = time.Now()
				return nil
			},
		}

		service := NewService(repo)
		task, err := service.Update(
			context.Background(),
			30,
			20,
			10,
			validInput,
		)

		require.NoError(t, err)
		require.Equal(t, "Updated task", task.Title)
	})

	t.Run("rejects missing status", func(t *testing.T) {
		input := validInput
		input.Status = ""

		service := NewService(&mockTaskRepository{})
		_, err := service.Update(context.Background(), 30, 20, 10, input)

		require.ErrorIs(t, err, ErrInvalidInput)
	})

	t.Run("rejects missing priority", func(t *testing.T) {
		input := validInput
		input.Priority = ""

		service := NewService(&mockTaskRepository{})
		_, err := service.Update(context.Background(), 30, 20, 10, input)

		require.ErrorIs(t, err, ErrInvalidInput)
	})

	t.Run("rejects invalid title", func(t *testing.T) {
		input := validInput
		input.Title = "   "

		service := NewService(&mockTaskRepository{})
		_, err := service.Update(context.Background(), 30, 20, 10, input)

		require.ErrorIs(t, err, ErrInvalidInput)
	})

	t.Run("translates missing task", func(t *testing.T) {
		repo := &mockTaskRepository{
			updateFn: func(_ context.Context, _ *Task, _ int64) error {
				return pgx.ErrNoRows
			},
		}

		service := NewService(repo)
		_, err := service.Update(
			context.Background(),
			30,
			20,
			10,
			validInput,
		)

		require.ErrorIs(t, err, ErrNotFound)
	})

	t.Run("wraps repository error", func(t *testing.T) {
		repositoryError := errors.New("database unavailable")
		repo := &mockTaskRepository{
			updateFn: func(_ context.Context, _ *Task, _ int64) error {
				return repositoryError
			},
		}

		service := NewService(repo)
		_, err := service.Update(
			context.Background(),
			30,
			20,
			10,
			validInput,
		)

		require.ErrorIs(t, err, repositoryError)
	})
}

func TestServiceDelete(t *testing.T) {
	t.Run("deletes task", func(t *testing.T) {
		repo := &mockTaskRepository{
			deleteFn: func(
				_ context.Context,
				taskID int64,
				projectID int64,
				ownerID int64,
			) (bool, error) {
				require.Equal(t, int64(30), taskID)
				require.Equal(t, int64(20), projectID)
				require.Equal(t, int64(10), ownerID)
				return true, nil
			},
		}

		service := NewService(repo)
		err := service.Delete(context.Background(), 30, 20, 10)

		require.NoError(t, err)
	})

	t.Run("returns not found when task does not exist", func(t *testing.T) {
		repo := &mockTaskRepository{
			deleteFn: func(
				_ context.Context,
				_ int64,
				_ int64,
				_ int64,
			) (bool, error) {
				return false, nil
			},
		}

		service := NewService(repo)
		err := service.Delete(context.Background(), 30, 20, 10)

		require.ErrorIs(t, err, ErrNotFound)
	})

	t.Run("wraps repository error", func(t *testing.T) {
		repositoryError := errors.New("database unavailable")
		repo := &mockTaskRepository{
			deleteFn: func(
				_ context.Context,
				_ int64,
				_ int64,
				_ int64,
			) (bool, error) {
				return false, repositoryError
			},
		}

		service := NewService(repo)
		err := service.Delete(context.Background(), 30, 20, 10)

		require.ErrorIs(t, err, repositoryError)
	})

	t.Run("rejects invalid identifiers", func(t *testing.T) {
		service := NewService(&mockTaskRepository{})
		err := service.Delete(context.Background(), 0, 20, 10)

		require.ErrorIs(t, err, ErrInvalidInput)
	})
}

func TestServiceErrorsCanBeIdentified(t *testing.T) {
	invalidErr := fmt.Errorf("%w: invalid title", ErrInvalidInput)
	notFoundErr := fmt.Errorf("%w: task", ErrNotFound)

	require.True(t, errors.Is(invalidErr, ErrInvalidInput))
	require.True(t, errors.Is(notFoundErr, ErrNotFound))
}

func stringPointer(value string) *string {
	return &value
}

func int64Pointer(value int64) *int64 {
	return &value
}

var _ taskRepository = (*mockTaskRepository)(nil)

var _ = assert.Equal

func TestServiceCreateAssigneeValidation(t *testing.T) {
	verifiedAssigneeID := int64(50)
	unverifiedAssigneeID := int64(51)
	nonexistentAssigneeID := int64(52)

	tests := []struct {
		name          string
		assigneeID    *int64
		assignable    bool
		lookupError   error
		expectedError error
	}{
		{
			name:       "accepts verified assignee",
			assigneeID: &verifiedAssigneeID,
			assignable: true,
		},
		{
			name:          "rejects unverified assignee",
			assigneeID:    &unverifiedAssigneeID,
			expectedError: ErrInvalidInput,
		},
		{
			name:          "rejects nonexistent assignee",
			assigneeID:    &nonexistentAssigneeID,
			expectedError: ErrInvalidInput,
		},
		{
			name:          "rejects zero assignee ID",
			assigneeID:    int64Pointer(0),
			expectedError: ErrInvalidInput,
		},
		{
			name:          "rejects negative assignee ID",
			assigneeID:    int64Pointer(-1),
			expectedError: ErrInvalidInput,
		},
		{
			name:        "propagates eligibility lookup error",
			assigneeID:  &verifiedAssigneeID,
			lookupError: errors.New("database unavailable"),
		},
		{
			name: "allows task without assignee",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lookupCalled := false
			createCalled := false

			repo := &mockTaskRepository{
				isAssigneeAssignableFn: func(
					_ context.Context,
					userID int64,
				) (bool, error) {
					lookupCalled = true
					require.NotNil(t, tt.assigneeID)
					require.Equal(t, *tt.assigneeID, userID)
					return tt.assignable, tt.lookupError
				},
				createFn: func(
					_ context.Context,
					task *Task,
					ownerID int64,
				) error {
					createCalled = true
					require.Equal(t, int64(10), ownerID)
					require.Equal(t, tt.assigneeID, task.AssigneeID)
					return nil
				},
			}

			service := NewService(repo)
			task, err := service.Create(
				context.Background(),
				20,
				10,
				CreateTaskInput{
					Title:      "Assignment test",
					AssigneeID: tt.assigneeID,
				},
			)

			if tt.expectedError != nil {
				require.Error(t, err)
				require.ErrorIs(t, err, tt.expectedError)
				require.Nil(t, task)
				require.False(t, createCalled)
				return
			}

			if tt.lookupError != nil {
				require.Error(t, err)
				require.ErrorIs(t, err, tt.lookupError)
				require.Nil(t, task)
				require.False(t, createCalled)
				return
			}

			require.NoError(t, err)
			require.NotNil(t, task)
			require.True(t, createCalled)
			require.Equal(t, tt.assigneeID, task.AssigneeID)
			require.Equal(t, tt.assigneeID != nil, lookupCalled)
		})
	}
}

func TestServiceUpdateAssigneeValidation(t *testing.T) {
	verifiedAssigneeID := int64(50)
	unverifiedAssigneeID := int64(51)

	tests := []struct {
		name          string
		assigneeID    *int64
		assignable    bool
		expectedError error
	}{
		{
			name:       "accepts verified assignee",
			assigneeID: &verifiedAssigneeID,
			assignable: true,
		},
		{
			name:          "rejects unverified assignee",
			assigneeID:    &unverifiedAssigneeID,
			expectedError: ErrInvalidInput,
		},
		{
			name:          "rejects zero assignee ID",
			assigneeID:    int64Pointer(0),
			expectedError: ErrInvalidInput,
		},
		{
			name:          "rejects negative assignee ID",
			assigneeID:    int64Pointer(-1),
			expectedError: ErrInvalidInput,
		},
		{
			name: "clears assignment when nil",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lookupCalled := false
			updateCalled := false

			repo := &mockTaskRepository{
				isAssigneeAssignableFn: func(
					_ context.Context,
					userID int64,
				) (bool, error) {
					lookupCalled = true
					require.NotNil(t, tt.assigneeID)
					require.Equal(t, *tt.assigneeID, userID)
					return tt.assignable, nil
				},
				updateFn: func(
					_ context.Context,
					task *Task,
					ownerID int64,
				) error {
					updateCalled = true
					require.Equal(t, int64(10), ownerID)
					require.Equal(t, int64(30), task.ID)
					require.Equal(t, tt.assigneeID, task.AssigneeID)
					return nil
				},
			}

			service := NewService(repo)
			task, err := service.Update(
				context.Background(),
				30,
				20,
				10,
				UpdateTaskInput{
					Title:      "Updated task",
					Status:     TaskStatusInProgress,
					Priority:   TaskPriorityHigh,
					AssigneeID: tt.assigneeID,
				},
			)

			if tt.expectedError != nil {
				require.ErrorIs(t, err, tt.expectedError)
				require.Nil(t, task)
				require.False(t, updateCalled)
				return
			}

			require.NoError(t, err)
			require.NotNil(t, task)
			require.True(t, updateCalled)
			require.Equal(t, tt.assigneeID, task.AssigneeID)
			require.Equal(t, tt.assigneeID != nil, lookupCalled)
		})
	}
}
