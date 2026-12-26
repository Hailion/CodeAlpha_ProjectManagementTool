package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/hailion/codealpha-project-management-tool/internal/auth"
)

type mockTaskService struct {
	createFunc func(context.Context, int64, int64, CreateTaskInput) (*Task, error)
	listFunc   func(context.Context, int64, int64, ListTasksInput) ([]Task, error)
	getFunc    func(context.Context, int64, int64, int64) (*Task, error)
	updateFunc func(context.Context, int64, int64, int64, UpdateTaskInput) (*Task, error)
	deleteFunc func(context.Context, int64, int64, int64) error
}

func (m *mockTaskService) Create(
	ctx context.Context,
	projectID, ownerID int64,
	input CreateTaskInput,
) (*Task, error) {
	if m.createFunc != nil {
		return m.createFunc(ctx, projectID, ownerID, input)
	}
	return nil, errors.New("unexpected Create call")
}

func (m *mockTaskService) List(
	ctx context.Context,
	projectID, ownerID int64,
	input ListTasksInput,
) ([]Task, error) {
	if m.listFunc != nil {
		return m.listFunc(ctx, projectID, ownerID, input)
	}
	return nil, errors.New("unexpected List call")
}

func (m *mockTaskService) Get(
	ctx context.Context,
	taskID, projectID, ownerID int64,
) (*Task, error) {
	if m.getFunc != nil {
		return m.getFunc(ctx, taskID, projectID, ownerID)
	}
	return nil, errors.New("unexpected Get call")
}

func (m *mockTaskService) Update(
	ctx context.Context,
	taskID, projectID, ownerID int64,
	input UpdateTaskInput,
) (*Task, error) {
	if m.updateFunc != nil {
		return m.updateFunc(ctx, taskID, projectID, ownerID, input)
	}
	return nil, errors.New("unexpected Update call")
}

func (m *mockTaskService) Delete(
	ctx context.Context,
	taskID, projectID, ownerID int64,
) error {
	if m.deleteFunc != nil {
		return m.deleteFunc(ctx, taskID, projectID, ownerID)
	}
	return errors.New("unexpected Delete call")
}

func newTaskHandlerTestRouter(
	t *testing.T,
	service TaskService,
) (*gin.Engine, *auth.TokenManager) {
	t.Helper()

	gin.SetMode(gin.TestMode)

	tokenManager, err := auth.NewTokenManager(
		[]byte("test-secret-with-at-least-32-bytes"),
		"task-test",
		15*time.Minute,
	)
	if err != nil {
		t.Fatalf("create token manager: %v", err)
	}

	handler := NewHandler(service)

	router := gin.New()
	protected := router.Group("/")
	protected.Use(auth.RequireAuthentication(tokenManager))

	protected.POST("/projects/:id/tasks", handler.Create)
	protected.GET("/projects/:id/tasks", handler.List)
	protected.GET("/projects/:id/tasks/:taskId", handler.Get)
	protected.PUT("/projects/:id/tasks/:taskId", handler.Update)
	protected.DELETE("/projects/:id/tasks/:taskId", handler.Delete)

	return router, tokenManager
}

func taskAuthToken(
	t *testing.T,
	manager *auth.TokenManager,
	userID int64,
) string {
	t.Helper()

	token, _, err := manager.Issue(userID, "test@example.com")
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}

	return token
}

func performTaskRequest(
	router http.Handler,
	method, path, token, body string,
) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))

	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}

	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}

	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	return response
}

func taskJSONNumber(value int64) string {
	return strconv.FormatInt(value, 10)
}

func TestTaskHandlerRequiresAuthentication(t *testing.T) {
	service := &mockTaskService{}
	router, _ := newTaskHandlerTestRouter(t, service)

	tests := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, "/projects/1/tasks", `{"title":"Test"}`},
		{http.MethodGet, "/projects/1/tasks", ""},
		{http.MethodGet, "/projects/1/tasks/1", ""},
		{http.MethodPut, "/projects/1/tasks/1", `{"title":"Updated"}`},
		{http.MethodDelete, "/projects/1/tasks/1", ""},
	}

	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			response := performTaskRequest(
				router, tt.method, tt.path, "", tt.body,
			)

			if response.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want %d",
					response.Code, http.StatusUnauthorized)
			}
		})
	}
}

func TestTaskHandlerCreateUsesAuthenticatedOwner(t *testing.T) {
	service := &mockTaskService{
		createFunc: func(
			_ context.Context,
			projectID, ownerID int64,
			input CreateTaskInput,
		) (*Task, error) {
			if projectID != 10 {
				t.Errorf("projectID = %d, want 10", projectID)
			}
			if ownerID != 42 {
				t.Errorf("ownerID = %d, want 42", ownerID)
			}
			if input.Title != "Test task" {
				t.Errorf("title = %q, want %q", input.Title, "Test task")
			}

			return &Task{
				ID:        1,
				ProjectID: projectID,
				Title:     input.Title,
				Status:    TaskStatusTodo,
				Priority:  TaskPriorityMedium,
			}, nil
		},
	}

	router, manager := newTaskHandlerTestRouter(t, service)
	token := taskAuthToken(t, manager, 42)

	response := performTaskRequest(
		router,
		http.MethodPost,
		"/projects/10/tasks",
		token,
		`{"title":"Test task"}`,
	)

	if response.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d; body: %s",
			response.Code, http.StatusCreated, response.Body.String())
	}

	var task Task
	if err := json.Unmarshal(response.Body.Bytes(), &task); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	if task.ProjectID != 10 {
		t.Errorf("project_id = %d, want 10", task.ProjectID)
	}
}

func TestTaskHandlerListUsesAuthenticatedOwnerAndPagination(t *testing.T) {
	service := &mockTaskService{
		listFunc: func(
			_ context.Context,
			projectID, ownerID int64,
			input ListTasksInput,
		) ([]Task, error) {
			if projectID != 10 {
				t.Errorf("projectID = %d, want 10", projectID)
			}
			if ownerID != 42 {
				t.Errorf("ownerID = %d, want 42", ownerID)
			}
			if input.Page != 2 || input.PageSize != 5 {
				t.Errorf("pagination = %+v, want page 2, page_size 5", input)
			}

			return []Task{}, nil
		},
	}

	router, manager := newTaskHandlerTestRouter(t, service)
	token := taskAuthToken(t, manager, 42)

	response := performTaskRequest(
		router,
		http.MethodGet,
		"/projects/10/tasks?page=2&page_size=5",
		token,
		"",
	)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s",
			response.Code, http.StatusOK, response.Body.String())
	}

	var result struct {
		Tasks    []Task `json:"tasks"`
		Page     int    `json:"page"`
		PageSize int    `json:"page_size"`
	}

	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	if result.Tasks == nil {
		t.Error("tasks should be a non-nil empty array")
	}
	if result.Page != 2 || result.PageSize != 5 {
		t.Errorf("pagination response = page %d, size %d; want 2, 5",
			result.Page, result.PageSize)
	}
}

func TestTaskHandlerListReturnsNotFoundForInaccessibleProject(t *testing.T) {
	service := &mockTaskService{
		listFunc: func(
			_ context.Context,
			_, _ int64,
			_ ListTasksInput,
		) ([]Task, error) {
			return nil, ErrNotFound
		},
	}

	router, manager := newTaskHandlerTestRouter(t, service)
	token := taskAuthToken(t, manager, 42)

	response := performTaskRequest(
		router,
		http.MethodGet,
		"/projects/10/tasks",
		token,
		"",
	)

	if response.Code != http.StatusNotFound {
		t.Fatalf(
			"status = %d, want %d; body: %s",
			response.Code,
			http.StatusNotFound,
			response.Body.String(),
		)
	}
}

func TestTaskHandlerListUsesDefaultPagination(t *testing.T) {
	service := &mockTaskService{
		listFunc: func(
			_ context.Context,
			_, _ int64,
			input ListTasksInput,
		) ([]Task, error) {
			if input.Page != 1 || input.PageSize != DefaultPageSize {
				t.Errorf("pagination = %+v, want page 1, size %d",
					input, DefaultPageSize)
			}
			return []Task{}, nil
		},
	}

	router, manager := newTaskHandlerTestRouter(t, service)
	token := taskAuthToken(t, manager, 42)

	response := performTaskRequest(
		router, http.MethodGet, "/projects/10/tasks", token, "",
	)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d",
			response.Code, http.StatusOK)
	}
}

func TestTaskHandlerGetUsesCorrectIdentifiers(t *testing.T) {
	service := &mockTaskService{
		getFunc: func(
			_ context.Context,
			taskID, projectID, ownerID int64,
		) (*Task, error) {
			if taskID != 5 || projectID != 10 || ownerID != 42 {
				t.Errorf(
					"identifiers = task %d, project %d, owner %d; want 5, 10, 42",
					taskID, projectID, ownerID,
				)
			}

			return &Task{
				ID:        taskID,
				ProjectID: projectID,
				Title:     "Fetched task",
			}, nil
		},
	}

	router, manager := newTaskHandlerTestRouter(t, service)
	token := taskAuthToken(t, manager, 42)

	response := performTaskRequest(
		router,
		http.MethodGet,
		"/projects/10/tasks/5",
		token,
		"",
	)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s",
			response.Code, http.StatusOK, response.Body.String())
	}
}

func TestTaskHandlerUpdateUsesCorrectIdentifiers(t *testing.T) {
	service := &mockTaskService{
		updateFunc: func(
			_ context.Context,
			taskID, projectID, ownerID int64,
			input UpdateTaskInput,
		) (*Task, error) {
			if taskID != 5 || projectID != 10 || ownerID != 42 {
				t.Errorf(
					"identifiers = task %d, project %d, owner %d; want 5, 10, 42",
					taskID, projectID, ownerID,
				)
			}

			if input.Status != TaskStatusInProgress {
				t.Errorf("status = %q, want %q",
					input.Status, TaskStatusInProgress)
			}

			return &Task{
				ID:        taskID,
				ProjectID: projectID,
				Title:     input.Title,
				Status:    input.Status,
				Priority:  input.Priority,
			}, nil
		},
	}

	router, manager := newTaskHandlerTestRouter(t, service)
	token := taskAuthToken(t, manager, 42)

	response := performTaskRequest(
		router,
		http.MethodPut,
		"/projects/10/tasks/5",
		token,
		`{
			"title":"Updated task",
			"status":"in_progress",
			"priority":"high"
		}`,
	)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s",
			response.Code, http.StatusOK, response.Body.String())
	}
}

func TestTaskHandlerDeleteUsesCorrectIdentifiers(t *testing.T) {
	service := &mockTaskService{
		deleteFunc: func(
			_ context.Context,
			taskID, projectID, ownerID int64,
		) error {
			if taskID != 5 || projectID != 10 || ownerID != 42 {
				t.Errorf(
					"identifiers = task %d, project %d, owner %d; want 5, 10, 42",
					taskID, projectID, ownerID,
				)
			}
			return nil
		},
	}

	router, manager := newTaskHandlerTestRouter(t, service)
	token := taskAuthToken(t, manager, 42)

	response := performTaskRequest(
		router,
		http.MethodDelete,
		"/projects/10/tasks/5",
		token,
		"",
	)

	if response.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d",
			response.Code, http.StatusNoContent)
	}
}

func TestTaskHandlerRejectsInvalidIDs(t *testing.T) {
	service := &mockTaskService{}
	router, manager := newTaskHandlerTestRouter(t, service)
	token := taskAuthToken(t, manager, 42)

	tests := []struct {
		name string
		path string
	}{
		{"invalid project ID", "/projects/abc/tasks"},
		{"zero project ID", "/projects/0/tasks"},
		{"negative project ID", "/projects/-1/tasks"},
		{"invalid task ID", "/projects/10/tasks/abc"},
		{"zero task ID", "/projects/10/tasks/0"},
		{"negative task ID", "/projects/10/tasks/-1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			response := performTaskRequest(
				router, http.MethodGet, tt.path, token, "",
			)

			if response.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d; body: %s",
					response.Code, http.StatusBadRequest, response.Body.String())
			}
		})
	}
}

func TestTaskHandlerRejectsInvalidJSONRequests(t *testing.T) {
	service := &mockTaskService{}
	router, manager := newTaskHandlerTestRouter(t, service)
	token := taskAuthToken(t, manager, 42)

	tests := []struct {
		name        string
		contentType string
		body        string
		wantStatus  int
	}{
		{
			name:        "malformed JSON",
			contentType: "application/json",
			body:        `{"title":`,
			wantStatus:  http.StatusBadRequest,
		},
		{
			name:        "unknown field",
			contentType: "application/json",
			body:        `{"title":"Test","owner_id":99}`,
			wantStatus:  http.StatusBadRequest,
		},
		{
			name:        "trailing JSON",
			contentType: "application/json",
			body:        `{"title":"Test"} {"title":"Another"}`,
			wantStatus:  http.StatusBadRequest,
		},
		{
			name:       "missing content type",
			body:       `{"title":"Test"}`,
			wantStatus: http.StatusUnsupportedMediaType,
		},
		{
			name:        "wrong content type",
			contentType: "text/plain",
			body:        `{"title":"Test"}`,
			wantStatus:  http.StatusUnsupportedMediaType,
		},
		{
			name:        "invalid date",
			contentType: "application/json",
			body:        `{"title":"Test","due_date":"24-12-2026"}`,
			wantStatus:  http.StatusBadRequest,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := httptest.NewRequest(
				http.MethodPost,
				"/projects/10/tasks",
				strings.NewReader(tt.body),
			)
			request.Header.Set("Authorization", "Bearer "+token)

			if tt.contentType != "" {
				request.Header.Set("Content-Type", tt.contentType)
			}

			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)

			if response.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body: %s",
					response.Code, tt.wantStatus, response.Body.String())
			}
		})
	}
}

func TestTaskHandlerRejectsOversizedRequestBody(t *testing.T) {
	service := &mockTaskService{}
	router, manager := newTaskHandlerTestRouter(t, service)
	token := taskAuthToken(t, manager, 42)

	body := `{"title":"` + strings.Repeat("a", maxTaskBodyBytes) + `"}`

	response := performTaskRequest(
		router,
		http.MethodPost,
		"/projects/10/tasks",
		token,
		body,
	)

	if response.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want %d",
			response.Code, http.StatusRequestEntityTooLarge)
	}
}

func TestTaskHandlerRejectsInvalidPagination(t *testing.T) {
	service := &mockTaskService{}
	router, manager := newTaskHandlerTestRouter(t, service)
	token := taskAuthToken(t, manager, 42)

	tests := []string{
		"?page=0",
		"?page=-1",
		"?page=abc",
		"?page=",
		"?page=1&page=2",
		"?page_size=0",
		"?page_size=101",
		"?page_size=abc",
		"?page_size=1&page_size=2",
		"?unknown=value",
	}

	for _, query := range tests {
		t.Run(query, func(t *testing.T) {
			response := performTaskRequest(
				router,
				http.MethodGet,
				"/projects/10/tasks"+query,
				token,
				"",
			)

			if response.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d; body: %s",
					response.Code, http.StatusBadRequest, response.Body.String())
			}
		})
	}
}

func TestTaskHandlerMapsServiceErrors(t *testing.T) {
	tests := []struct {
		name       string
		serviceErr error
		wantStatus int
	}{
		{
			name:       "invalid input",
			serviceErr: ErrInvalidInput,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "not found",
			serviceErr: ErrNotFound,
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "internal error",
			serviceErr: errors.New("database connection failed"),
			wantStatus: http.StatusInternalServerError,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := &mockTaskService{
				getFunc: func(
					context.Context,
					int64, int64, int64,
				) (*Task, error) {
					return nil, tt.serviceErr
				},
			}

			router, manager := newTaskHandlerTestRouter(t, service)
			token := taskAuthToken(t, manager, 42)

			response := performTaskRequest(
				router,
				http.MethodGet,
				"/projects/10/tasks/5",
				token,
				"",
			)

			if response.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body: %s",
					response.Code, tt.wantStatus, response.Body.String())
			}
		})
	}
}

func TestTaskHandlerCreateWithAssignee(t *testing.T) {
	assigneeID := int64(50)

	service := &mockTaskService{
		createFunc: func(
			_ context.Context,
			projectID, ownerID int64,
			input CreateTaskInput,
		) (*Task, error) {
			if input.AssigneeID == nil {
				t.Fatal("assignee_id was not forwarded")
			}
			if *input.AssigneeID != assigneeID {
				t.Fatalf("assignee_id = %d, want %d",
					*input.AssigneeID, assigneeID)
			}

			return &Task{
				ID:         1,
				ProjectID:  projectID,
				AssigneeID: input.AssigneeID,
				Title:      input.Title,
				Status:     TaskStatusTodo,
				Priority:   TaskPriorityMedium,
			}, nil
		},
	}

	router, manager := newTaskHandlerTestRouter(t, service)
	token := taskAuthToken(t, manager, 42)

	response := performTaskRequest(
		router,
		http.MethodPost,
		"/projects/10/tasks",
		token,
		`{"title":"Assigned task","assignee_id":50}`,
	)

	if response.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d; body: %s",
			response.Code, http.StatusCreated, response.Body.String())
	}

	var task Task
	if err := json.Unmarshal(response.Body.Bytes(), &task); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	if task.AssigneeID == nil || *task.AssigneeID != assigneeID {
		t.Fatalf("response assignee_id = %v, want %d",
			task.AssigneeID, assigneeID)
	}
}

func TestTaskHandlerUpdateAssignee(t *testing.T) {
	assigneeID := int64(75)

	tests := []struct {
		name       string
		body       string
		expectedID *int64
	}{
		{
			name:       "assigns task",
			body:       `{"title":"Updated task","assignee_id":75}`,
			expectedID: &assigneeID,
		},
		{
			name:       "clears assignment",
			body:       `{"title":"Updated task","assignee_id":null}`,
			expectedID: nil,
		},
		{
			name:       "clears omitted assignment",
			body:       `{"title":"Updated task"}`,
			expectedID: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := &mockTaskService{
				updateFunc: func(
					_ context.Context,
					taskID, projectID, ownerID int64,
					input UpdateTaskInput,
				) (*Task, error) {
					if input.AssigneeID == nil {
						if tt.expectedID != nil {
							t.Fatal("expected assignee ID, got nil")
						}
					} else if tt.expectedID == nil ||
						*input.AssigneeID != *tt.expectedID {
						t.Fatalf("assignee_id = %d, expected %v",
							*input.AssigneeID, tt.expectedID)
					}

					return &Task{
						ID:         taskID,
						ProjectID:  projectID,
						AssigneeID: input.AssigneeID,
						Title:      input.Title,
					}, nil
				},
			}

			router, manager := newTaskHandlerTestRouter(t, service)
			token := taskAuthToken(t, manager, 42)

			response := performTaskRequest(
				router,
				http.MethodPut,
				"/projects/10/tasks/5",
				token,
				tt.body,
			)

			if response.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d; body: %s",
					response.Code, http.StatusOK, response.Body.String())
			}

			var task Task
			if err := json.Unmarshal(response.Body.Bytes(), &task); err != nil {
				t.Fatalf("decode response: %v", err)
			}

			if task.AssigneeID == nil {
				if tt.expectedID != nil {
					t.Fatalf("response assignee_id is nil, want %d",
						*tt.expectedID)
				}
			} else if tt.expectedID == nil ||
				*task.AssigneeID != *tt.expectedID {
				t.Fatalf("response assignee_id = %d, expected %v",
					*task.AssigneeID, tt.expectedID)
			}
		})
	}
}

func TestTaskHandlerRejectsInvalidAssigneeID(t *testing.T) {
	service := &mockTaskService{
		createFunc: func(
			_ context.Context,
			_, _ int64,
			input CreateTaskInput,
		) (*Task, error) {
			if input.AssigneeID != nil && *input.AssigneeID <= 0 {
				return nil, ErrInvalidInput
			}

			return nil, errors.New("unexpected valid assignee")
		},
	}
	router, manager := newTaskHandlerTestRouter(t, service)
	token := taskAuthToken(t, manager, 42)

	tests := []struct {
		name string
		body string
	}{
		{"zero ID", `{"title":"Test","assignee_id":0}`},
		{"negative ID", `{"title":"Test","assignee_id":-1}`},
		{"string ID", `{"title":"Test","assignee_id":"50"}`},
		{"invalid ID type", `{"title":"Test","assignee_id":true}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			response := performTaskRequest(
				router,
				http.MethodPost,
				"/projects/10/tasks",
				token,
				tt.body,
			)

			if response.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d; body: %s",
					response.Code, http.StatusBadRequest,
					response.Body.String())
			}
		})
	}
}
