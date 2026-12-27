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

	router, manager, _ := newProjectTestRouterWithRepository(t)
	return router, manager
}

func newProjectTestRouterWithRepository(
	t *testing.T,
) (*gin.Engine, *auth.TokenManager, *mockProjectRepository) {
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

	repo := newMockProjectRepository()
	service := NewService(repo)
	handler := NewHandler(service)

	router := gin.New()
	protected := router.Group("/")
	protected.Use(auth.RequireAuthentication(tokenManager))

	protected.POST("/projects", handler.Create)
	protected.GET("/projects", handler.List)
	protected.GET("/projects/:id", handler.Get)
	protected.PUT("/projects/:id", handler.Update)
	protected.DELETE("/projects/:id", handler.Delete)

	return router, tokenManager, repo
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

	if project.Role != RoleOwner {
		t.Errorf("role = %q, want %q", project.Role, RoleOwner)
	}

	if project.MemberCount != 1 {
		t.Errorf("member_count = %d, want 1", project.MemberCount)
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

	var body map[string]string
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode not-found response: %v", err)
	}

	if body["error"] != "project not found" {
		t.Errorf("error = %q, want %q", body["error"], "project not found")
	}
}

func TestProjectHandlerMemberCanListAndGetProject(t *testing.T) {
	router, manager, repo := newProjectTestRouterWithRepository(t)

	ownerToken := projectAuthToken(t, manager, 1)
	memberToken := projectAuthToken(t, manager, 2)
	otherMemberToken := projectAuthToken(t, manager, 3)
	unrelatedToken := projectAuthToken(t, manager, 99)

	created := performProjectRequest(
		router,
		http.MethodPost,
		"/projects",
		ownerToken,
		`{"name":"Shared Project"}`,
	)
	if created.Code != http.StatusCreated {
		t.Fatalf("create status = %d; body: %s",
			created.Code, created.Body.String())
	}

	var project Project
	if err := json.Unmarshal(created.Body.Bytes(), &project); err != nil {
		t.Fatalf("decode created project: %v", err)
	}

	repo.addMember(project.ID, 2)
	repo.addMember(project.ID, 3)

	path := "/projects/" + jsonNumber(project.ID)

	t.Run("member get", func(t *testing.T) {
		response := performProjectRequest(router, http.MethodGet, path, memberToken, "")
		if response.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d; body: %s",
				response.Code, http.StatusOK, response.Body.String())
		}

		var got Project
		if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
			t.Fatalf("decode response: %v", err)
		}

		if got.ID != project.ID || got.OwnerID != 1 {
			t.Errorf("unexpected project identity: %+v", got)
		}

		if got.Role != RoleMember {
			t.Errorf("role = %q, want %q", got.Role, RoleMember)
		}

		if got.MemberCount != 3 {
			t.Errorf("member_count = %d, want 3", got.MemberCount)
		}
	})

	t.Run("member list", func(t *testing.T) {
		response := performProjectRequest(router, http.MethodGet, "/projects", otherMemberToken, "")
		if response.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d; body: %s",
				response.Code, http.StatusOK, response.Body.String())
		}

		var body struct {
			Projects []Project `json:"projects"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode response: %v", err)
		}

		if len(body.Projects) != 1 {
			t.Fatalf("got %d projects, want 1", len(body.Projects))
		}

		listed := body.Projects[0]
		if listed.ID != project.ID || listed.Role != RoleMember || listed.MemberCount != 3 {
			t.Errorf("unexpected listed project: %+v", listed)
		}
	})

	t.Run("owner list and get include owner role", func(t *testing.T) {
		listed := performProjectRequest(router, http.MethodGet, "/projects", ownerToken, "")
		if listed.Code != http.StatusOK {
			t.Fatalf("list status = %d", listed.Code)
		}

		var body struct {
			Projects []Project `json:"projects"`
		}
		if err := json.Unmarshal(listed.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode list: %v", err)
		}

		if len(body.Projects) != 1 {
			t.Fatalf("got %d projects, want 1", len(body.Projects))
		}

		if body.Projects[0].Role != RoleOwner || body.Projects[0].MemberCount != 3 {
			t.Errorf("unexpected owner list item: %+v", body.Projects[0])
		}

		fetched := performProjectRequest(router, http.MethodGet, path, ownerToken, "")
		if fetched.Code != http.StatusOK {
			t.Fatalf("get status = %d", fetched.Code)
		}

		var got Project
		if err := json.Unmarshal(fetched.Body.Bytes(), &got); err != nil {
			t.Fatalf("decode get: %v", err)
		}

		if got.Role != RoleOwner || got.MemberCount != 3 {
			t.Errorf("unexpected owner get: %+v", got)
		}
	})

	t.Run("unrelated user get", func(t *testing.T) {
		response := performProjectRequest(router, http.MethodGet, path, unrelatedToken, "")
		if response.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want %d; body: %s",
				response.Code, http.StatusNotFound, response.Body.String())
		}

		var body map[string]string
		if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode response: %v", err)
		}

		if body["error"] != "project not found" {
			t.Errorf("error = %q, want %q", body["error"], "project not found")
		}
	})

	t.Run("unrelated user list", func(t *testing.T) {
		response := performProjectRequest(router, http.MethodGet, "/projects", unrelatedToken, "")
		if response.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
		}

		var body struct {
			Projects []Project `json:"projects"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode response: %v", err)
		}

		if body.Projects == nil || len(body.Projects) != 0 {
			t.Errorf("projects = %v, want empty array", body.Projects)
		}

		if strings.Contains(response.Body.String(), "Shared Project") {
			t.Error("list leaked private project data")
		}
	})

	t.Run("member cannot update or delete", func(t *testing.T) {
		update := performProjectRequest(
			router,
			http.MethodPut,
			path,
			memberToken,
			`{"name":"Member Update"}`,
		)
		if update.Code != http.StatusNotFound {
			t.Fatalf("member update status = %d, want %d; body: %s",
				update.Code, http.StatusNotFound, update.Body.String())
		}

		if repo.projects[project.ID].Name != "Shared Project" {
			t.Error("member update changed the project")
		}

		del := performProjectRequest(router, http.MethodDelete, path, memberToken, "")
		if del.Code != http.StatusNotFound {
			t.Fatalf("member delete status = %d, want %d; body: %s",
				del.Code, http.StatusNotFound, del.Body.String())
		}

		if _, exists := repo.projects[project.ID]; !exists {
			t.Fatal("member delete removed the project")
		}
	})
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

	if updatedProject.Role != RoleOwner || updatedProject.MemberCount != 1 {
		t.Errorf("updated project role = %q, member_count = %d, want owner 1",
			updatedProject.Role, updatedProject.MemberCount)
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
