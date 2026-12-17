package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/hailion/codealpha-project-management-tool/internal/users"
)

type fakeLoginService struct {
	user *users.User
	err  error
}

func (f *fakeLoginService) Authenticate(
	ctx context.Context,
	email string,
	password string,
) (*users.User, error) {
	return f.user, f.err
}

func setupLoginRouter(
	service LoginService,
	t *testing.T,
) *gin.Engine {
	t.Helper()

	tokenManager, err := NewTokenManager(
		[]byte(strings.Repeat("s", 32)),
		"test-issuer",
		15*time.Minute,
	)
	if err != nil {
		t.Fatal(err)
	}

	gin.SetMode(gin.TestMode)

	handler := NewLoginHandler(
		service,
		tokenManager,
		[]byte(strings.Repeat("r", 32)),
	)

	router := gin.New()
	router.POST("/api/v1/auth/login", handler.Login)

	return router
}

func TestLoginSuccess(t *testing.T) {
	service := &fakeLoginService{
		user: &users.User{
			ID:        1,
			FirstName: "Haileamlak",
			LastName:  "Gashaw",
			Email:     "haile@example.com",
		},
	}

	router := setupLoginRouter(service, t)

	body := `{
		"email": "haile@example.com",
		"password": "Correct-Horse-Battery!"
	}`

	request := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/auth/login",
		strings.NewReader(body),
	)
	request.Header.Set("Content-Type", "application/json")
	request.RemoteAddr = "192.0.2.10:12345"

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf(
			"expected status %d, got %d: %s",
			http.StatusOK,
			recorder.Code,
			recorder.Body.String(),
		)
	}

	var response struct {
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
		User        struct {
			ID    int64  `json:"id"`
			Email string `json:"email"`
		} `json:"user"`
	}

	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}

	if response.AccessToken == "" {
		t.Fatal("expected access token")
	}

	if response.TokenType != "Bearer" {
		t.Fatalf("expected Bearer token type, got %q", response.TokenType)
	}

	if response.User.ID != 1 {
		t.Fatalf("expected user ID 1, got %d", response.User.ID)
	}

	if response.User.Email != "haile@example.com" {
		t.Fatalf("unexpected user email: %q", response.User.Email)
	}

	if strings.Contains(recorder.Body.String(), "password_hash") {
		t.Fatal("response must not expose password hash")
	}
}

func TestLoginHidesAuthenticationFailureDetails(t *testing.T) {
	tests := []struct {
		name string
		err  error
	}{
		{
			name: "invalid credentials",
			err:  users.ErrInvalidCredentials,
		},
		{
			name: "unverified email",
			err:  users.ErrEmailNotVerified,
		},
	}

	var responses []string

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			router := setupLoginRouter(
				&fakeLoginService{err: tt.err},
				t,
			)

			body := `{
				"email": "haile@example.com",
				"password": "Wrong-Password!"
			}`

			request := httptest.NewRequest(
				http.MethodPost,
				"/api/v1/auth/login",
				strings.NewReader(body),
			)
			request.Header.Set("Content-Type", "application/json")
			request.RemoteAddr = "192.0.2.10:12345"

			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, request)

			if recorder.Code != http.StatusUnauthorized {
				t.Fatalf(
					"expected status %d, got %d",
					http.StatusUnauthorized,
					recorder.Code,
				)
			}

			responses = append(responses, recorder.Body.String())
		})
	}

	if responses[0] != responses[1] {
		t.Fatalf(
			"authentication failures reveal different responses:\n%s\n%s",
			responses[0],
			responses[1],
		)
	}
}

func TestLoginInternalError(t *testing.T) {
	router := setupLoginRouter(
		&fakeLoginService{
			err: errors.New("database unavailable"),
		},
		t,
	)

	body := `{
		"email": "haile@example.com",
		"password": "Correct-Horse-Battery!"
	}`

	request := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/auth/login",
		strings.NewReader(body),
	)
	request.Header.Set("Content-Type", "application/json")
	request.RemoteAddr = "192.0.2.10:12345"

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf(
			"expected status %d, got %d",
			http.StatusInternalServerError,
			recorder.Code,
		)
	}
}
