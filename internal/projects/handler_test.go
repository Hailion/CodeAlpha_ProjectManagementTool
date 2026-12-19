package projects

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/hailion/codealpha-project-management-tool/internal/auth"
)

func newProjectTestRouter(t *testing.T) (*gin.Engine, *auth.TokenManager) {
	t.Helper()

	gin.SetMode(gin.TestMode)

	tokenManager, err := auth.NewTokenManager(
		[]byte("test-secret-with-at-least-32-bytes"),
		"project-test",
		15*time.Minute,
	)
	if err != nil {
		t.Fatalf("create token manager: %v", err)
	}

	service := NewService(newMockProjectRepository())
	handler := NewHandler(service)

	router := gin.New()
	protected := router.Group("/")
	protected.Use(auth.RequireAuthentication(tokenManager))

	protected.POST("/projects", handler.Create)
	protected.GET("/projects", handler.List)
	protected.GET("/projects/:id", handler.Get)
	protected.PUT("/projects/:id", handler.Update)
	protected.DELETE("/projects/:id", handler.Delete)

	return router, tokenManager
}

func projectAuthToken(t *testing.T, manager *auth.TokenManager, userID int64) string {
	t.Helper()

	token, _, err := manager.Issue(userID, "test@example.com")
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}

	return token
}

func performProjectRequest(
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

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	return recorder
}

func TestProjectHandlerRequiresAuthentication(t *testing.T) {
	router, _ := newProjectTestRouter(t)

	tests := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, "/projects", `{"name":"Test"}`},
		{http.MethodGet, "/projects", ""},
		{http.MethodGet, "/projects/1", ""},
		{http.MethodPut, "/projects/1", `{"name":"Updated"}`},
		{http.MethodDelete, "/projects/1", ""},
	}

	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			response := performProjectRequest(
				router, tt.method, tt.path, "", tt.body,
			)

			if response.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want %d",
					response.Code, http.StatusUnauthorized)
			}
		})
	}
}

func TestProjectHandlerCreateUsesAuthenticatedOwner(t *testing.T) {
	router, manager := newProjectTestRouter(t)
	token := projectAuthToken(t, manager, 42)

	response := performProjectRequest(
		router,
		http.MethodPost,
		"/projects",
		token,
		`{"name":"My Project","description":"Test description"}`,
	)

	if response.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d; body: %s",
			response.Code, http.StatusCreated, response.Body.String())
	}

	var project Project
	if err := json.Unmarshal(response.Body.Bytes(), &project); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	if project.OwnerID != 42 {
		t.Errorf("owner_id = %d, want 42", project.OwnerID)
	}
}

func TestProjectHandlerRejectsClientSuppliedOwnerID(t *testing.T) {
	router, manager := newProjectTestRouter(t)
	token := projectAuthToken(t, manager, 42)

	response := performProjectRequest(
		router,
		http.MethodPost,
		"/projects",
		token,
		`{"name":"My Project","owner_id":99}`,
	)

	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d",
			response.Code, http.StatusBadRequest)
	}
}

func TestProjectHandlerRejectsInvalidCreateRequests(t *testing.T) {
	router, manager := newProjectTestRouter(t)
	token := projectAuthToken(t, manager, 42)

	tests := []struct {
		name        string
		contentType string
		body        string
		wantStatus  int
	}{
		{
			name:        "malformed JSON",
			contentType: "application/json",
			body:        `{"name":`,
			wantStatus:  http.StatusBadRequest,
		},
		{
			name:        "unknown field",
			contentType: "application/json",
			body:        `{"name":"Test","unexpected":true}`,
			wantStatus:  http.StatusBadRequest,
		},
		{
			name:        "trailing JSON",
			contentType: "application/json",
			body:        `{"name":"Test"} {"name":"Another"}`,
			wantStatus:  http.StatusBadRequest,
		},
		{
			name:        "missing content type",
			contentType: "",
			body:        `{"name":"Test"}`,
			wantStatus:  http.StatusUnsupportedMediaType,
		},
		{
			name:        "empty name",
			contentType: "application/json",
			body:        `{"name":"   "}`,
			wantStatus:  http.StatusBadRequest,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := httptest.NewRequest(
				http.MethodPost,
				"/projects",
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

func TestProjectHandlerRejectsInvalidProjectID(t *testing.T) {
	router, manager := newProjectTestRouter(t)
	token := projectAuthToken(t, manager, 42)

	tests := []string{"abc", "0", "-1"}

	for _, id := range tests {
		t.Run(id, func(t *testing.T) {
			response := performProjectRequest(
				router,
				http.MethodGet,
				"/projects/"+id,
				token,
				"",
			)

			if response.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d",
					response.Code, http.StatusBadRequest)
			}
		})
	}
}

func TestProjectHandlerPreventsCrossOwnerAccess(t *testing.T) {
	router, manager := newProjectTestRouter(t)

	ownerToken := projectAuthToken(t, manager, 42)
	otherToken := projectAuthToken(t, manager, 99)

	created := performProjectRequest(
		router,
		http.MethodPost,
		"/projects",
		ownerToken,
		`{"name":"Private Project"}`,
	)

	if created.Code != http.StatusCreated {
		t.Fatalf("create status = %d; body: %s",
			created.Code, created.Body.String())
	}

	var project Project
	if err := json.Unmarshal(created.Body.Bytes(), &project); err != nil {
		t.Fatalf("decode created project: %v", err)
	}

	response := performProjectRequest(
		router,
		http.MethodGet,
		"/projects/"+jsonNumber(project.ID),
		otherToken,
		"",
	)

	if response.Code != http.StatusNotFound {
		t.Fatalf("cross-owner status = %d, want %d",
			response.Code, http.StatusNotFound)
	}
}

func TestProjectHandlerCRUD(t *testing.T) {
	router, manager := newProjectTestRouter(t)
	token := projectAuthToken(t, manager, 42)

	created := performProjectRequest(
		router,
		http.MethodPost,
		"/projects",
		token,
		`{"name":"Original Project"}`,
	)
	if created.Code != http.StatusCreated {
		t.Fatalf("create status = %d; body: %s",
			created.Code, created.Body.String())
	}

	var project Project
	if err := json.Unmarshal(created.Body.Bytes(), &project); err != nil {
		t.Fatalf("decode created project: %v", err)
	}

	path := "/projects/" + jsonNumber(project.ID)

	listed := performProjectRequest(
		router, http.MethodGet, "/projects", token, "",
	)
	if listed.Code != http.StatusOK {
		t.Fatalf("list status = %d", listed.Code)
	}

	fetched := performProjectRequest(
		router, http.MethodGet, path, token, "",
	)
	if fetched.Code != http.StatusOK {
		t.Fatalf("get status = %d", fetched.Code)
	}

	updated := performProjectRequest(
		router,
		http.MethodPut,
		path,
		token,
		`{"name":"Updated Project"}`,
	)
	if updated.Code != http.StatusOK {
		t.Fatalf("update status = %d; body: %s",
			updated.Code, updated.Body.String())
	}

	var updatedProject Project
	if err := json.Unmarshal(updated.Body.Bytes(), &updatedProject); err != nil {
		t.Fatalf("decode updated project: %v", err)
	}
	if updatedProject.Name != "Updated Project" {
		t.Errorf("updated name = %q, want %q",
			updatedProject.Name, "Updated Project")
	}

	deleted := performProjectRequest(
		router, http.MethodDelete, path, token, "",
	)
	if deleted.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d, want %d",
			deleted.Code, http.StatusNoContent)
	}

	afterDelete := performProjectRequest(
		router, http.MethodGet, path, token, "",
	)
	if afterDelete.Code != http.StatusNotFound {
		t.Fatalf("get after delete status = %d, want %d",
			afterDelete.Code, http.StatusNotFound)
	}
}

func jsonNumber(value int64) string {
	return strconv.FormatInt(value, 10)
}
