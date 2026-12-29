package projects

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/hailion/codealpha-project-management-tool/internal/auth"
	"github.com/hailion/codealpha-project-management-tool/internal/users"
	"github.com/jackc/pgx/v5"
)

type fakeInvitationService struct {
	invitation         *Invitation
	invitations        []Invitation
	err                error
	listByProjectErr   error
	createErr          error
	calls              int
	createCalls        int
	listByProjectCalls int
	lastInvID          int64
	lastProject        int64
	lastOwner          int64
	lastInvitee        int64
	lastUser           int64
	lastListProject    int64
	lastListOwner      int64
}

func (f *fakeInvitationService) CreateInvitation(
	_ context.Context,
	projectID, ownerID, invitedUserID int64,
) (*Invitation, error) {
	f.calls++
	f.createCalls++
	f.lastProject = projectID
	f.lastOwner = ownerID
	f.lastInvitee = invitedUserID
	if f.createErr != nil {
		return f.invitation, f.createErr
	}
	return f.invitation, f.err
}

func (f *fakeInvitationService) ListInvitationsByProject(
	_ context.Context,
	projectID, ownerID int64,
) ([]Invitation, error) {
	f.calls++
	f.listByProjectCalls++
	f.lastProject = projectID
	f.lastOwner = ownerID
	f.lastListProject = projectID
	f.lastListOwner = ownerID
	if f.listByProjectErr != nil {
		return f.invitations, f.listByProjectErr
	}
	return f.invitations, f.err
}

func (f *fakeInvitationService) ListInvitationsForUser(
	_ context.Context,
	userID int64,
) ([]Invitation, error) {
	f.calls++
	f.lastUser = userID
	return f.invitations, f.err
}

func (f *fakeInvitationService) RevokeInvitation(
	_ context.Context,
	invitationID, projectID, ownerID int64,
) (*Invitation, error) {
	f.calls++
	f.lastInvID = invitationID
	f.lastProject = projectID
	f.lastOwner = ownerID
	return f.invitation, f.err
}

func (f *fakeInvitationService) AcceptInvitation(
	_ context.Context,
	invitationID, userID int64,
) (*Invitation, error) {
	f.calls++
	f.lastInvID = invitationID
	f.lastUser = userID
	return f.invitation, f.err
}

func (f *fakeInvitationService) DeclineInvitation(
	_ context.Context,
	invitationID, userID int64,
) (*Invitation, error) {
	f.calls++
	f.lastInvID = invitationID
	f.lastUser = userID
	return f.invitation, f.err
}

type fakeInviteeLookup struct {
	user  *users.User
	err   error
	calls int
	email string
}

func (f *fakeInviteeLookup) GetByEmail(
	_ context.Context,
	email string,
) (*users.User, error) {
	f.calls++
	f.email = email
	return f.user, f.err
}

func newInvitationTestRouter(
	t *testing.T,
	service InvitationService,
	lookup InviteeLookup,
) (*gin.Engine, *auth.TokenManager) {
	t.Helper()

	gin.SetMode(gin.TestMode)

	tokenManager, err := auth.NewTokenManager(
		[]byte("test-secret-with-at-least-32-bytes"),
		"invitation-test",
		15*time.Minute,
	)
	if err != nil {
		t.Fatalf("create token manager: %v", err)
	}

	handler := NewInvitationHandler(service, lookup)

	router := gin.New()
	protected := router.Group("/")
	protected.Use(auth.RequireAuthentication(tokenManager))

	protected.POST("/projects/:id/invitations", handler.Create)
	protected.GET("/projects/:id/invitations", handler.ListByProject)
	protected.DELETE("/projects/:id/invitations/:invitationId", handler.Revoke)
	protected.GET("/invitations", handler.ListReceived)
	protected.POST("/invitations/:invitationId/accept", handler.Accept)
	protected.POST("/invitations/:invitationId/decline", handler.Decline)

	return router, tokenManager
}

func verifiedTestUser(id int64, email string) *users.User {
	verifiedAt := time.Now()
	return &users.User{
		ID:              id,
		Email:           email,
		EmailVerifiedAt: &verifiedAt,
	}
}

func decodeInvitationResponse(
	t *testing.T,
	response *httptest.ResponseRecorder,
) Invitation {
	t.Helper()

	var invitation Invitation
	if err := json.Unmarshal(response.Body.Bytes(), &invitation); err != nil {
		t.Fatalf("decode invitation response: %v; body: %s",
			err, response.Body.String())
	}

	return invitation
}

func decodeInvitationListResponse(
	t *testing.T,
	response *httptest.ResponseRecorder,
) []Invitation {
	t.Helper()

	var body struct {
		Invitations []Invitation `json:"invitations"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode invitation list response: %v; body: %s",
			err, response.Body.String())
	}

	return body.Invitations
}

func assertInvitationErrorResponse(
	t *testing.T,
	response *httptest.ResponseRecorder,
	wantStatus int,
	wantError string,
) {
	t.Helper()

	if response.Code != wantStatus {
		t.Fatalf("status = %d, want %d; body: %s",
			response.Code, wantStatus, response.Body.String())
	}

	var body map[string]string
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode error response: %v", err)
	}

	if body["error"] != wantError {
		t.Errorf("error = %q, want %q", body["error"], wantError)
	}
}

func TestInvitationHandlerRequiresAuthentication(t *testing.T) {
	service := &fakeInvitationService{}
	lookup := &fakeInviteeLookup{}
	router, _ := newInvitationTestRouter(t, service, lookup)

	tests := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, "/projects/1/invitations", `{"email":"invitee@example.com"}`},
		{http.MethodGet, "/projects/1/invitations", ""},
		{http.MethodDelete, "/projects/1/invitations/2", ""},
		{http.MethodGet, "/invitations", ""},
		{http.MethodPost, "/invitations/2/accept", ""},
		{http.MethodPost, "/invitations/2/decline", ""},
	}

	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			response := performProjectRequest(
				router, tt.method, tt.path, "", tt.body,
			)

			if response.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want %d; body: %s",
					response.Code, http.StatusUnauthorized, response.Body.String())
			}
		})
	}

	if service.calls != 0 {
		t.Errorf("service calls = %d, want 0", service.calls)
	}

	if lookup.calls != 0 {
		t.Errorf("lookup calls = %d, want 0", lookup.calls)
	}
}

func TestInvitationHandlerCreateSuccess(t *testing.T) {
	service := &fakeInvitationService{
		invitation: &Invitation{
			ID:            10,
			ProjectID:     5,
			InvitedUserID: 7,
			InvitedBy:     1,
			Status:        InvitationStatusPending,
		},
	}
	lookup := &fakeInviteeLookup{
		user: verifiedTestUser(7, "invitee@example.com"),
	}
	router, manager := newInvitationTestRouter(t, service, lookup)
	token := projectAuthToken(t, manager, 1)

	response := performProjectRequest(
		router,
		http.MethodPost,
		"/projects/5/invitations",
		token,
		`{"email":"  Invitee@Example.com  "}`,
	)

	if response.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d; body: %s",
			response.Code, http.StatusCreated, response.Body.String())
	}

	if lookup.calls != 1 || lookup.email != "invitee@example.com" {
		t.Errorf("lookup calls = %d, email = %q, want 1 and normalized email",
			lookup.calls, lookup.email)
	}

	if service.listByProjectCalls != 1 ||
		service.lastListProject != 5 || service.lastListOwner != 1 {
		t.Errorf("authorization calls = %d, project = %d, owner = %d; want 1, 5, 1",
			service.listByProjectCalls, service.lastListProject, service.lastListOwner)
	}

	if service.createCalls != 1 {
		t.Errorf("create calls = %d, want 1", service.createCalls)
	}

	if service.lastProject != 5 || service.lastOwner != 1 || service.lastInvitee != 7 {
		t.Errorf("service args = project %d, owner %d, invitee %d; want 5, 1, 7",
			service.lastProject, service.lastOwner, service.lastInvitee)
	}

	invitation := decodeInvitationResponse(t, response)
	if invitation.ID != 10 || invitation.Status != InvitationStatusPending {
		t.Errorf("unexpected invitation response: %+v", invitation)
	}
}

func TestInvitationHandlerCreateRejectsClientSuppliedIDs(t *testing.T) {
	tests := []string{
		`{"email":"invitee@example.com","owner_id":99}`,
		`{"email":"invitee@example.com","invited_user_id":99}`,
		`{"email":"invitee@example.com","user_id":99}`,
	}

	for _, body := range tests {
		t.Run(body, func(t *testing.T) {
			service := &fakeInvitationService{}
			lookup := &fakeInviteeLookup{
				user: verifiedTestUser(7, "invitee@example.com"),
			}
			router, manager := newInvitationTestRouter(t, service, lookup)
			token := projectAuthToken(t, manager, 1)

			response := performProjectRequest(
				router, http.MethodPost, "/projects/5/invitations", token, body,
			)

			assertInvitationErrorResponse(
				t, response, http.StatusBadRequest, "invalid JSON request",
			)

			if service.calls != 0 || lookup.calls != 0 {
				t.Errorf("service calls = %d, lookup calls = %d, want 0, 0",
					service.calls, lookup.calls)
			}
		})
	}
}

func TestInvitationHandlerCreateValidation(t *testing.T) {
	t.Run("invalid project IDs", func(t *testing.T) {
		for _, id := range []string{"abc", "0", "-1"} {
			t.Run(id, func(t *testing.T) {
				service := &fakeInvitationService{}
				lookup := &fakeInviteeLookup{
					user: verifiedTestUser(7, "invitee@example.com"),
				}
				router, manager := newInvitationTestRouter(t, service, lookup)
				token := projectAuthToken(t, manager, 1)

				response := performProjectRequest(
					router,
					http.MethodPost,
					"/projects/"+id+"/invitations",
					token,
					`{"email":"invitee@example.com"}`,
				)

				assertInvitationErrorResponse(
					t, response, http.StatusBadRequest, "invalid project ID",
				)

				if service.calls != 0 || lookup.calls != 0 {
					t.Errorf("service calls = %d, lookup calls = %d, want 0, 0",
						service.calls, lookup.calls)
				}
			})
		}
	})

	invalidEmails := []string{
		"",
		"   ",
		"not-an-email",
		"user@",
		"@example.com",
		strings.Repeat("a", 250) + "@example.com",
	}

	t.Run("invalid emails", func(t *testing.T) {
		for _, email := range invalidEmails {
			label := email
			if len(label) > 40 {
				label = label[:40]
			}

			t.Run(label, func(t *testing.T) {
				service := &fakeInvitationService{}
				lookup := &fakeInviteeLookup{
					user: verifiedTestUser(7, "invitee@example.com"),
				}
				router, manager := newInvitationTestRouter(t, service, lookup)
				token := projectAuthToken(t, manager, 1)

				response := performProjectRequest(
					router,
					http.MethodPost,
					"/projects/5/invitations",
					token,
					fmt.Sprintf(`{"email":%q}`, email),
				)

				assertInvitationErrorResponse(
					t, response, http.StatusBadRequest, "invalid email address",
				)

				if service.calls != 0 || lookup.calls != 0 {
					t.Errorf("service calls = %d, lookup calls = %d, want 0, 0",
						service.calls, lookup.calls)
				}
			})
		}
	})

	bodyTests := []struct {
		name       string
		body       string
		wantStatus int
		wantError  string
	}{
		{
			name:       "malformed JSON",
			body:       `{"email":`,
			wantStatus: http.StatusBadRequest,
			wantError:  "invalid JSON request",
		},
		{
			name:       "unknown field",
			body:       `{"email":"invitee@example.com","role":"owner"}`,
			wantStatus: http.StatusBadRequest,
			wantError:  "invalid JSON request",
		},
		{
			name:       "trailing JSON",
			body:       `{"email":"invitee@example.com"} {}`,
			wantStatus: http.StatusBadRequest,
			wantError:  "request body must contain exactly one JSON object",
		},
		{
			name:       "oversized body",
			body:       `{"email":"` + strings.Repeat("a", maxInvitationBodyBytes) + `"}`,
			wantStatus: http.StatusRequestEntityTooLarge,
			wantError:  "request body exceeds the 16 KiB limit",
		},
	}

	for _, tt := range bodyTests {
		t.Run(tt.name, func(t *testing.T) {
			service := &fakeInvitationService{}
			lookup := &fakeInviteeLookup{
				user: verifiedTestUser(7, "invitee@example.com"),
			}
			router, manager := newInvitationTestRouter(t, service, lookup)
			token := projectAuthToken(t, manager, 1)

			response := performProjectRequest(
				router, http.MethodPost, "/projects/5/invitations", token, tt.body,
			)

			assertInvitationErrorResponse(t, response, tt.wantStatus, tt.wantError)

			if service.calls != 0 || lookup.calls != 0 {
				t.Errorf("service calls = %d, lookup calls = %d, want 0, 0",
					service.calls, lookup.calls)
			}
		})
	}

	t.Run("missing content type", func(t *testing.T) {
		service := &fakeInvitationService{}
		lookup := &fakeInviteeLookup{
			user: verifiedTestUser(7, "invitee@example.com"),
		}
		router, manager := newInvitationTestRouter(t, service, lookup)
		token := projectAuthToken(t, manager, 1)

		request := httptest.NewRequest(
			http.MethodPost,
			"/projects/5/invitations",
			strings.NewReader(`{"email":"invitee@example.com"}`),
		)
		request.Header.Set("Authorization", "Bearer "+token)

		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)

		assertInvitationErrorResponse(
			t, response, http.StatusUnsupportedMediaType,
			"Content-Type must be application/json",
		)

		if service.calls != 0 || lookup.calls != 0 {
			t.Errorf("service calls = %d, lookup calls = %d, want 0, 0",
				service.calls, lookup.calls)
		}
	})
}

func TestInvitationHandlerCreateLookupFailures(t *testing.T) {
	tests := []struct {
		name       string
		lookup     *fakeInviteeLookup
		wantStatus int
		wantError  string
	}{
		{
			name:       "unknown email",
			lookup:     &fakeInviteeLookup{err: pgx.ErrNoRows},
			wantStatus: http.StatusBadRequest,
			wantError:  "invitee must be an existing verified user",
		},
		{
			name:       "nil user",
			lookup:     &fakeInviteeLookup{user: nil},
			wantStatus: http.StatusBadRequest,
			wantError:  "invitee must be an existing verified user",
		},
		{
			name: "unverified user",
			lookup: &fakeInviteeLookup{
				user: &users.User{ID: 7, Email: "invitee@example.com"},
			},
			wantStatus: http.StatusBadRequest,
			wantError:  "invitee must be an existing verified user",
		},
		{
			name:       "lookup error",
			lookup:     &fakeInviteeLookup{err: errors.New("database lookup secret")},
			wantStatus: http.StatusInternalServerError,
			wantError:  "invitation operation failed",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := &fakeInvitationService{}
			router, manager := newInvitationTestRouter(t, service, tt.lookup)
			token := projectAuthToken(t, manager, 1)

			response := performProjectRequest(
				router,
				http.MethodPost,
				"/projects/5/invitations",
				token,
				`{"email":"invitee@example.com"}`,
			)

			assertInvitationErrorResponse(
				t, response, tt.wantStatus, tt.wantError,
			)

			if strings.Contains(response.Body.String(), "secret") {
				t.Error("response leaked an internal error detail")
			}

			if service.calls != 1 {
				t.Errorf("service calls = %d, want 1", service.calls)
			}
			if service.createCalls != 0 {
				t.Errorf("create calls = %d, want 0", service.createCalls)
			}
		})
	}
}

func TestInvitationHandlerCreateDomainErrors(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantError  string
	}{
		{
			name:       "invalid input",
			err:        fmt.Errorf("%w: bad request", ErrInvalidInput),
			wantStatus: http.StatusBadRequest,
			wantError:  "invalid input",
		},
		{
			name:       "project not found",
			err:        ErrProjectNotFound,
			wantStatus: http.StatusNotFound,
			wantError:  "project not found",
		},
		{
			name:       "self invitation",
			err:        ErrCannotInviteSelf,
			wantStatus: http.StatusConflict,
			wantError:  "owner cannot invite themselves",
		},
		{
			name:       "existing member",
			err:        ErrInviteeAlreadyMember,
			wantStatus: http.StatusConflict,
			wantError:  "user is already a project member",
		},
		{
			name:       "duplicate pending invitation",
			err:        ErrInvitationAlreadyPending,
			wantStatus: http.StatusConflict,
			wantError:  "pending invitation already exists",
		},
		{
			name:       "ineligible invitee",
			err:        ErrInviteeNotEligible,
			wantStatus: http.StatusBadRequest,
			wantError:  "invitee must be an existing verified user",
		},
		{
			name:       "unexpected error",
			err:        errors.New("insert invitation: database secret"),
			wantStatus: http.StatusInternalServerError,
			wantError:  "invitation operation failed",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := &fakeInvitationService{createErr: tt.err}
			lookup := &fakeInviteeLookup{
				user: verifiedTestUser(7, "invitee@example.com"),
			}
			router, manager := newInvitationTestRouter(t, service, lookup)
			token := projectAuthToken(t, manager, 1)

			response := performProjectRequest(
				router,
				http.MethodPost,
				"/projects/5/invitations",
				token,
				`{"email":"invitee@example.com"}`,
			)

			assertInvitationErrorResponse(
				t, response, tt.wantStatus, tt.wantError,
			)

			if strings.Contains(response.Body.String(), "secret") {
				t.Error("response leaked an internal error detail")
			}

			if service.listByProjectCalls != 1 {
				t.Errorf("authorization calls = %d, want 1",
					service.listByProjectCalls)
			}
			if service.lastListProject != 5 || service.lastListOwner != 1 {
				t.Errorf("authorization args = project %d, owner %d; want 5, 1",
					service.lastListProject, service.lastListOwner)
			}
			if lookup.calls != 1 || lookup.email != "invitee@example.com" {
				t.Errorf("lookup calls = %d, email = %q; want 1 and normalized email",
					lookup.calls, lookup.email)
			}
			if service.createCalls != 1 {
				t.Fatalf("create calls = %d, want 1", service.createCalls)
			}
			if service.lastProject != 5 || service.lastOwner != 1 || service.lastInvitee != 7 {
				t.Errorf("create args = project %d, owner %d, invitee %d; want 5, 1, 7",
					service.lastProject, service.lastOwner, service.lastInvitee)
			}
		})
	}
}

func TestInvitationHandlerListProjectInvitations(t *testing.T) {
	service := &fakeInvitationService{
		invitations: []Invitation{
			{ID: 10, ProjectID: 5, Status: InvitationStatusPending},
		},
	}
	lookup := &fakeInviteeLookup{}
	router, manager := newInvitationTestRouter(t, service, lookup)
	token := projectAuthToken(t, manager, 1)

	response := performProjectRequest(
		router, http.MethodGet, "/projects/5/invitations", token, "",
	)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s",
			response.Code, http.StatusOK, response.Body.String())
	}

	if service.lastProject != 5 || service.lastOwner != 1 {
		t.Errorf("service args = project %d, owner %d; want 5, 1",
			service.lastProject, service.lastOwner)
	}

	invitations := decodeInvitationListResponse(t, response)
	if len(invitations) != 1 || invitations[0].ID != 10 {
		t.Errorf("unexpected invitations: %+v", invitations)
	}
}

func TestInvitationHandlerListProjectInvitationsErrors(t *testing.T) {
	t.Run("invalid project ID", func(t *testing.T) {
		service := &fakeInvitationService{}
		router, manager := newInvitationTestRouter(
			t, service, &fakeInviteeLookup{},
		)
		token := projectAuthToken(t, manager, 1)

		response := performProjectRequest(
			router, http.MethodGet, "/projects/0/invitations", token, "",
		)

		assertInvitationErrorResponse(
			t, response, http.StatusBadRequest, "invalid project ID",
		)

		if service.calls != 0 {
			t.Errorf("service calls = %d, want 0", service.calls)
		}
	})

	t.Run("service errors", func(t *testing.T) {
		tests := []struct {
			name       string
			err        error
			wantStatus int
			wantError  string
		}{
			{
				name:       "not found",
				err:        ErrProjectNotFound,
				wantStatus: http.StatusNotFound,
				wantError:  "project not found",
			},
			{
				name:       "invalid input",
				err:        ErrInvalidInput,
				wantStatus: http.StatusBadRequest,
				wantError:  "invalid input",
			},
			{
				name:       "unexpected",
				err:        errors.New("query failed: secret"),
				wantStatus: http.StatusInternalServerError,
				wantError:  "invitation operation failed",
			},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				service := &fakeInvitationService{err: tt.err}
				router, manager := newInvitationTestRouter(
					t, service, &fakeInviteeLookup{},
				)
				token := projectAuthToken(t, manager, 2)

				response := performProjectRequest(
					router, http.MethodGet, "/projects/5/invitations", token, "",
				)

				assertInvitationErrorResponse(
					t, response, tt.wantStatus, tt.wantError,
				)

				if strings.Contains(response.Body.String(), "secret") {
					t.Error("response leaked an internal error detail")
				}
			})
		}
	})
}

func TestInvitationHandlerListReceivedInvitations(t *testing.T) {
	service := &fakeInvitationService{
		invitations: []Invitation{
			{ID: 12, ProjectID: 5, InvitedUserID: 9, Status: InvitationStatusPending},
		},
	}
	router, manager := newInvitationTestRouter(
		t, service, &fakeInviteeLookup{},
	)
	token := projectAuthToken(t, manager, 9)

	response := performProjectRequest(
		router, http.MethodGet, "/invitations?user_id=99", token, "",
	)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s",
			response.Code, http.StatusOK, response.Body.String())
	}

	if service.lastUser != 9 {
		t.Errorf("service user ID = %d, want 9", service.lastUser)
	}

	invitations := decodeInvitationListResponse(t, response)
	if len(invitations) != 1 || invitations[0].InvitedUserID != 9 {
		t.Errorf("unexpected invitations: %+v", invitations)
	}
}

func TestInvitationHandlerListReceivedInvitationsUnexpectedError(t *testing.T) {
	service := &fakeInvitationService{
		err: errors.New("query failed: secret"),
	}
	router, manager := newInvitationTestRouter(
		t, service, &fakeInviteeLookup{},
	)
	token := projectAuthToken(t, manager, 9)

	response := performProjectRequest(
		router, http.MethodGet, "/invitations", token, "",
	)

	assertInvitationErrorResponse(
		t, response, http.StatusInternalServerError,
		"invitation operation failed",
	)

	if strings.Contains(response.Body.String(), "secret") {
		t.Error("response leaked an internal error detail")
	}
}

func TestInvitationHandlerRevoke(t *testing.T) {
	service := &fakeInvitationService{
		invitation: &Invitation{
			ID:        11,
			ProjectID: 5,
			Status:    InvitationStatusRevoked,
		},
	}
	router, manager := newInvitationTestRouter(
		t, service, &fakeInviteeLookup{},
	)
	token := projectAuthToken(t, manager, 1)

	response := performProjectRequest(
		router,
		http.MethodDelete,
		"/projects/5/invitations/11",
		token,
		"",
	)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s",
			response.Code, http.StatusOK, response.Body.String())
	}

	if service.lastInvID != 11 || service.lastProject != 5 || service.lastOwner != 1 {
		t.Errorf("service args = invitation %d, project %d, owner %d; want 11, 5, 1",
			service.lastInvID, service.lastProject, service.lastOwner)
	}

	invitation := decodeInvitationResponse(t, response)
	if invitation.ID != 11 || invitation.Status != InvitationStatusRevoked {
		t.Errorf("unexpected invitation response: %+v", invitation)
	}
}

func TestInvitationHandlerRevokeValidation(t *testing.T) {
	t.Run("invalid project ID", func(t *testing.T) {
		service := &fakeInvitationService{}
		router, manager := newInvitationTestRouter(
			t, service, &fakeInviteeLookup{},
		)
		token := projectAuthToken(t, manager, 1)

		response := performProjectRequest(
			router, http.MethodDelete, "/projects/abc/invitations/11", token, "",
		)

		assertInvitationErrorResponse(
			t, response, http.StatusBadRequest, "invalid project ID",
		)

		if service.calls != 0 {
			t.Errorf("service calls = %d, want 0", service.calls)
		}
	})

	t.Run("invalid invitation ID", func(t *testing.T) {
		for _, id := range []string{"abc", "0", "-1"} {
			t.Run(id, func(t *testing.T) {
				service := &fakeInvitationService{}
				router, manager := newInvitationTestRouter(
					t, service, &fakeInviteeLookup{},
				)
				token := projectAuthToken(t, manager, 1)

				response := performProjectRequest(
					router,
					http.MethodDelete,
					"/projects/5/invitations/"+id,
					token,
					"",
				)

				assertInvitationErrorResponse(
					t, response, http.StatusBadRequest, "invalid invitation ID",
				)

				if service.calls != 0 {
					t.Errorf("service calls = %d, want 0", service.calls)
				}
			})
		}
	})
}

func TestInvitationHandlerRevokeDomainErrors(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantError  string
	}{
		{
			name:       "project not found",
			err:        ErrProjectNotFound,
			wantStatus: http.StatusNotFound,
			wantError:  "project not found",
		},
		{
			name:       "invitation not found",
			err:        ErrInvitationNotFound,
			wantStatus: http.StatusNotFound,
			wantError:  "invitation not found",
		},
		{
			name:       "not pending",
			err:        ErrInvitationNotPending,
			wantStatus: http.StatusConflict,
			wantError:  "invitation is no longer pending",
		},
		{
			name:       "invalid input",
			err:        fmt.Errorf("%w: bad request", ErrInvalidInput),
			wantStatus: http.StatusBadRequest,
			wantError:  "invalid input",
		},
		{
			name:       "unexpected",
			err:        errors.New("update failed: database secret"),
			wantStatus: http.StatusInternalServerError,
			wantError:  "invitation operation failed",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := &fakeInvitationService{err: tt.err}
			router, manager := newInvitationTestRouter(
				t, service, &fakeInviteeLookup{},
			)
			token := projectAuthToken(t, manager, 1)

			response := performProjectRequest(
				router,
				http.MethodDelete,
				"/projects/5/invitations/11",
				token,
				"",
			)

			assertInvitationErrorResponse(
				t, response, tt.wantStatus, tt.wantError,
			)

			if strings.Contains(response.Body.String(), "secret") {
				t.Error("response leaked an internal error detail")
			}
		})
	}
}

func TestInvitationHandlerAccept(t *testing.T) {
	service := &fakeInvitationService{
		invitation: &Invitation{
			ID:            11,
			ProjectID:     5,
			InvitedUserID: 9,
			Status:        InvitationStatusAccepted,
		},
	}
	router, manager := newInvitationTestRouter(
		t, service, &fakeInviteeLookup{},
	)
	token := projectAuthToken(t, manager, 9)

	response := performProjectRequest(
		router,
		http.MethodPost,
		"/invitations/11/accept?user_id=99",
		token,
		`{"user_id":99}`,
	)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s",
			response.Code, http.StatusOK, response.Body.String())
	}

	if service.lastInvID != 11 || service.lastUser != 9 {
		t.Errorf("service args = invitation %d, user %d; want 11, 9",
			service.lastInvID, service.lastUser)
	}

	invitation := decodeInvitationResponse(t, response)
	if invitation.Status != InvitationStatusAccepted {
		t.Errorf("unexpected invitation response: %+v", invitation)
	}
}

func TestInvitationHandlerAcceptValidation(t *testing.T) {
	for _, id := range []string{"abc", "0", "-1"} {
		t.Run(id, func(t *testing.T) {
			service := &fakeInvitationService{}
			router, manager := newInvitationTestRouter(
				t, service, &fakeInviteeLookup{},
			)
			token := projectAuthToken(t, manager, 9)

			response := performProjectRequest(
				router,
				http.MethodPost,
				"/invitations/"+id+"/accept",
				token,
				"",
			)

			assertInvitationErrorResponse(
				t, response, http.StatusBadRequest, "invalid invitation ID",
			)

			if service.calls != 0 {
				t.Errorf("service calls = %d, want 0", service.calls)
			}
		})
	}
}

func TestInvitationHandlerAcceptDomainErrors(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantError  string
	}{
		{
			name:       "invitation not found",
			err:        ErrInvitationNotFound,
			wantStatus: http.StatusNotFound,
			wantError:  "invitation not found",
		},
		{
			name:       "expired invitation",
			err:        ErrInvitationExpired,
			wantStatus: http.StatusConflict,
			wantError:  "invitation has expired",
		},
		{
			name:       "not pending",
			err:        ErrInvitationNotPending,
			wantStatus: http.StatusConflict,
			wantError:  "invitation is no longer pending",
		},
		{
			name:       "invalid input",
			err:        fmt.Errorf("%w: bad request", ErrInvalidInput),
			wantStatus: http.StatusBadRequest,
			wantError:  "invalid input",
		},
		{
			name:       "unexpected",
			err:        errors.New("accept failed: database secret"),
			wantStatus: http.StatusInternalServerError,
			wantError:  "invitation operation failed",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := &fakeInvitationService{err: tt.err}
			router, manager := newInvitationTestRouter(
				t, service, &fakeInviteeLookup{},
			)
			token := projectAuthToken(t, manager, 9)

			response := performProjectRequest(
				router, http.MethodPost, "/invitations/11/accept", token, "",
			)

			assertInvitationErrorResponse(
				t, response, tt.wantStatus, tt.wantError,
			)

			if strings.Contains(response.Body.String(), "secret") {
				t.Error("response leaked an internal error detail")
			}
		})
	}
}

func TestInvitationHandlerDecline(t *testing.T) {
	service := &fakeInvitationService{
		invitation: &Invitation{
			ID:            11,
			ProjectID:     5,
			InvitedUserID: 9,
			Status:        InvitationStatusDeclined,
		},
	}
	router, manager := newInvitationTestRouter(
		t, service, &fakeInviteeLookup{},
	)
	token := projectAuthToken(t, manager, 9)

	response := performProjectRequest(
		router,
		http.MethodPost,
		"/invitations/11/decline?user_id=99",
		token,
		`{"user_id":99}`,
	)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s",
			response.Code, http.StatusOK, response.Body.String())
	}

	if service.lastInvID != 11 || service.lastUser != 9 {
		t.Errorf("service args = invitation %d, user %d; want 11, 9",
			service.lastInvID, service.lastUser)
	}

	invitation := decodeInvitationResponse(t, response)
	if invitation.Status != InvitationStatusDeclined {
		t.Errorf("unexpected invitation response: %+v", invitation)
	}
}

func TestInvitationHandlerDeclineValidation(t *testing.T) {
	for _, id := range []string{"abc", "0", "-1"} {
		t.Run(id, func(t *testing.T) {
			service := &fakeInvitationService{}
			router, manager := newInvitationTestRouter(
				t, service, &fakeInviteeLookup{},
			)
			token := projectAuthToken(t, manager, 9)

			response := performProjectRequest(
				router,
				http.MethodPost,
				"/invitations/"+id+"/decline",
				token,
				"",
			)

			assertInvitationErrorResponse(
				t, response, http.StatusBadRequest, "invalid invitation ID",
			)

			if service.calls != 0 {
				t.Errorf("service calls = %d, want 0", service.calls)
			}
		})
	}
}

func TestInvitationHandlerDeclineDomainErrors(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantError  string
	}{
		{
			name:       "invitation not found",
			err:        ErrInvitationNotFound,
			wantStatus: http.StatusNotFound,
			wantError:  "invitation not found",
		},
		{
			name:       "expired invitation",
			err:        ErrInvitationExpired,
			wantStatus: http.StatusConflict,
			wantError:  "invitation has expired",
		},
		{
			name:       "not pending",
			err:        ErrInvitationNotPending,
			wantStatus: http.StatusConflict,
			wantError:  "invitation is no longer pending",
		},
		{
			name:       "invalid input",
			err:        fmt.Errorf("%w: bad request", ErrInvalidInput),
			wantStatus: http.StatusBadRequest,
			wantError:  "invalid input",
		},
		{
			name:       "unexpected",
			err:        errors.New("decline failed: database secret"),
			wantStatus: http.StatusInternalServerError,
			wantError:  "invitation operation failed",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := &fakeInvitationService{err: tt.err}
			router, manager := newInvitationTestRouter(
				t, service, &fakeInviteeLookup{},
			)
			token := projectAuthToken(t, manager, 9)

			response := performProjectRequest(
				router, http.MethodPost, "/invitations/11/decline", token, "",
			)

			assertInvitationErrorResponse(
				t, response, tt.wantStatus, tt.wantError,
			)

			if strings.Contains(response.Body.String(), "secret") {
				t.Error("response leaked an internal error detail")
			}
		})
	}
}

func TestInvitationHandlerCreateAuthorizationBeforeLookup(t *testing.T) {
	var firstBody string

	for _, tc := range []struct {
		name   string
		lookup *fakeInviteeLookup
	}{
		{
			name:   "existing verified invitee",
			lookup: &fakeInviteeLookup{user: verifiedTestUser(7, "invitee@example.com")},
		},
		{
			name:   "unknown invitee",
			lookup: &fakeInviteeLookup{err: pgx.ErrNoRows},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service := &fakeInvitationService{err: ErrProjectNotFound}
			router, manager := newInvitationTestRouter(t, service, tc.lookup)
			token := projectAuthToken(t, manager, 1)

			response := performProjectRequest(
				router,
				http.MethodPost,
				"/projects/5/invitations",
				token,
				`{"email":"invitee@example.com"}`,
			)

			assertInvitationErrorResponse(
				t, response, http.StatusNotFound, "project not found",
			)

			if tc.lookup.calls != 0 {
				t.Errorf("lookup calls = %d, want 0", tc.lookup.calls)
			}
			if service.listByProjectCalls != 1 {
				t.Errorf("authorization calls = %d, want 1", service.listByProjectCalls)
			}
			if service.lastListOwner != 1 {
				t.Errorf("authorization owner = %d, want 1", service.lastListOwner)
			}
			if service.createCalls != 0 {
				t.Errorf("create calls = %d, want 0", service.createCalls)
			}
			if strings.Contains(response.Body.String(), "invitee@example.com") {
				t.Error("response leaked invitee existence")
			}

			if firstBody == "" {
				firstBody = response.Body.String()
			} else if response.Body.String() != firstBody {
				t.Errorf("responses differ: %q vs %q",
					response.Body.String(), firstBody)
			}
		})
	}
}

func TestInvitationHandlerCreateUsesAuthenticatedUserID(t *testing.T) {
	service := &fakeInvitationService{
		invitation: &Invitation{
			ID:            10,
			ProjectID:     5,
			InvitedUserID: 7,
			InvitedBy:     42,
			Status:        InvitationStatusPending,
		},
	}
	lookup := &fakeInviteeLookup{
		user: verifiedTestUser(7, "invitee@example.com"),
	}
	router, manager := newInvitationTestRouter(t, service, lookup)
	token := projectAuthToken(t, manager, 42)

	response := performProjectRequest(
		router,
		http.MethodPost,
		"/projects/5/invitations",
		token,
		`{"email":"invitee@example.com"}`,
	)

	if response.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d; body: %s",
			response.Code, http.StatusCreated, response.Body.String())
	}

	if service.lastListOwner != 42 {
		t.Errorf("authorization owner = %d, want 42", service.lastListOwner)
	}
	if service.lastOwner != 42 {
		t.Errorf("creation owner = %d, want 42", service.lastOwner)
	}
	if service.lastProject != 5 {
		t.Errorf("creation project = %d, want 5", service.lastProject)
	}
}
