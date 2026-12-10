package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/hailion/codealpha-project-management-tool/internal/users"
)

type fakeRegistrationService struct {
	user *users.User
	err  error
}

func (f *fakeRegistrationService) Register(
	ctx context.Context,
	firstName, lastName, email, password string,
) (*users.User, error) {
	return f.user, f.err
}

func setupRouter(service RegistrationService) *gin.Engine {
	gin.SetMode(gin.TestMode)

	router := gin.New()
	handler := NewHandler(service)

	router.POST("/api/v1/auth/register", handler.Register)

	return router
}

func TestRegisterHandlerSuccess(t *testing.T) {
	service := &fakeRegistrationService{
		user: &users.User{
			ID:           1,
			FirstName:    "Test",
			LastName:     "User",
			Email:        "test@example.com",
			PasswordHash: "secret-hash",
		},
	}

	router := setupRouter(service)

	body := `{
		"first_name": "Test",
		"last_name": "User",
		"email": "test@example.com",
		"password": "Correct-Horse-Battery!"
	}`

	request := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/auth/register",
		strings.NewReader(body),
	)

	request.Header.Set("Content-Type", "application/json")

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusCreated {
		t.Fatalf(
			"expected status 201, got %d: %s",
			recorder.Code,
			recorder.Body.String(),
		)
	}

	var response map[string]interface{}

	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("invalid JSON response: %v", err)
	}

	user, ok := response["user"].(map[string]interface{})

	if !ok {
		t.Fatal("expected user object in response")
	}

	if _, exists := user["password_hash"]; exists {
		t.Error("password hash must not appear in response")
	}
}

func TestRegisterHandlerInvalidInput(t *testing.T) {
	service := &fakeRegistrationService{
		err: users.ErrInvalidInput,
	}

	router := setupRouter(service)

	body := `{
		"first_name": "",
		"last_name": "User",
		"email": "invalid",
		"password": "123"
	}`

	request := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/auth/register",
		strings.NewReader(body),
	)

	request.Header.Set("Content-Type", "application/json")

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Errorf("expected status 400, got %d", recorder.Code)
	}
}

func TestRegisterHandlerDuplicateEmail(t *testing.T) {
	service := &fakeRegistrationService{
		err: users.ErrEmailAlreadyExists,
	}

	router := setupRouter(service)

	body := `{
		"first_name": "Test",
		"last_name": "User",
		"email": "test@example.com",
		"password": "Correct-Horse-Battery!"
	}`

	request := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/auth/register",
		strings.NewReader(body),
	)

	request.Header.Set("Content-Type", "application/json")

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusConflict {
		t.Errorf("expected status 409, got %d", recorder.Code)
	}
}

func TestRegisterHandlerMalformedJSON(t *testing.T) {
	service := &fakeRegistrationService{}
	router := setupRouter(service)

	request := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/auth/register",
		strings.NewReader(`{"first_name":`),
	)

	request.Header.Set("Content-Type", "application/json")

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Errorf("expected status 400, got %d", recorder.Code)
	}
}

func TestRegisterHandlerInternalError(t *testing.T) {
	service := &fakeRegistrationService{
		err: errors.New("database unavailable"),
	}

	router := setupRouter(service)

	body := `{
		"first_name": "Test",
		"last_name": "User",
		"email": "test@example.com",
		"password": "Correct-Horse-Battery!"
	}`

	request := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/auth/register",
		strings.NewReader(body),
	)

	request.Header.Set("Content-Type", "application/json")

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusInternalServerError {
		t.Errorf("expected status 500, got %d", recorder.Code)
	}
}

func TestRegisterHandlerOversizedRequest(t *testing.T) {
	service := &fakeRegistrationService{}
	router := setupRouter(service)

	largeBody := `{"first_name":"` +
		strings.Repeat("A", 1<<20) +
		`"}`

	request := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/auth/register",
		strings.NewReader(largeBody),
	)

	request.Header.Set("Content-Type", "application/json")

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusRequestEntityTooLarge {
		t.Errorf(
			"expected status 413, got %d: %s",
			recorder.Code,
			recorder.Body.String(),
		)
	}
}

func TestRegisterRejectsUnknownJSONField(t *testing.T) {
	service := &fakeRegistrationService{}
	router := setupRouter(service)

	body := `{
		"first_name": "Test",
		"last_name": "User",
		"email": "test@example.com",
		"password": "Correct-Horse-Battery!",
		"is_admin": true
	}`

	request := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/auth/register",
		strings.NewReader(body),
	)

	request.Header.Set("Content-Type", "application/json")

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d", recorder.Code)
	}
}

func TestRegisterRejectsTrailingJSONValue(t *testing.T) {
	service := &fakeRegistrationService{}
	router := setupRouter(service)

	body := `{
		"first_name": "Test",
		"last_name": "User",
		"email": "test@example.com",
		"password": "Correct-Horse-Battery!"
	} {}`

	request := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/auth/register",
		strings.NewReader(body),
	)

	request.Header.Set("Content-Type", "application/json")

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d", recorder.Code)
	}
}

func TestRegisterRequiresJSONContentType(t *testing.T) {
	service := &fakeRegistrationService{}
	router := setupRouter(service)

	request := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/auth/register",
		strings.NewReader(`{}`),
	)

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("expected status 415, got %d", recorder.Code)
	}
}
