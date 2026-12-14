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
	"github.com/hailion/codealpha-project-management-tool/internal/email"
	"github.com/hailion/codealpha-project-management-tool/internal/users"
)

type fakeRegistrationService struct {
	user *users.User
	err  error
}

func (f *fakeRegistrationService) FindUnverifiedByEmail(
	ctx context.Context,
	email string,
) (*users.User, error) {
	return f.user, f.err
}

func (f *fakeRegistrationService) Register(
	ctx context.Context,
	firstName, lastName, email, password string,
) (*users.User, error) {
	return f.user, f.err
}

type fakeVerificationService struct {
	token         string
	userID        int64
	issueErr      error
	verifyErr     error
	issuedForID   int64
	verifyCalls   int
	verifiedToken string
}

func (f *fakeVerificationService) Issue(
	ctx context.Context,
	userID int64,
) (string, error) {
	f.issuedForID = userID
	return f.token, f.issueErr
}

func (f *fakeVerificationService) Verify(
	ctx context.Context,
	rawToken string,
) (int64, error) {
	f.verifyCalls++
	f.verifiedToken = rawToken
	return f.userID, f.verifyErr
}

type fakeEmailSender struct {
	recipient       string
	firstName       string
	verificationURL string
	err             error
}

func (f *fakeEmailSender) SendVerificationEmail(
	ctx context.Context,
	recipient string,
	firstName string,
	verificationURL string,
) error {
	f.recipient = recipient
	f.firstName = firstName
	f.verificationURL = verificationURL
	return f.err
}

var _ email.VerificationSender = (*fakeEmailSender)(nil)

func setupRouter(service RegistrationService) *gin.Engine {
	gin.SetMode(gin.TestMode)

	router := gin.New()

	verificationService := &fakeVerificationService{
		token:  strings.Repeat("a", 43),
		userID: 1,
	}

	emailSender := &fakeEmailSender{}

	handler := NewHandler(
		service,
		verificationService,
		emailSender,
		"http://localhost:8080",
	)

	router.POST("/api/v1/auth/register", handler.Register)
	router.GET("/api/v1/auth/verify-email", handler.VerifyEmailPage)
	router.POST("/api/v1/auth/verify-email", handler.ConfirmEmail)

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

	if recorder.Code != http.StatusAccepted {
		t.Fatalf(
			"expected status 202, got %d: %s",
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

func TestVerifyEmailPageDoesNotConsumeToken(t *testing.T) {
	service := &fakeRegistrationService{}
	router := setupRouter(service)

	token := strings.Repeat("a", 43)

	request := httptest.NewRequest(
		http.MethodGet,
		"/api/v1/auth/verify-email?token="+token,
		nil,
	)

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", recorder.Code)
	}

	if !strings.Contains(recorder.Body.String(), "Verify email address") {
		t.Error("expected verification confirmation page")
	}

	if !strings.Contains(recorder.Body.String(), token) {
		t.Error("expected confirmation form to contain the token")
	}
}

func TestVerifyEmailPageRejectsMalformedToken(t *testing.T) {
	router := setupRouter(&fakeRegistrationService{})

	request := httptest.NewRequest(
		http.MethodGet,
		"/api/v1/auth/verify-email?token=invalid",
		nil,
	)

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d", recorder.Code)
	}
}

func TestConfirmEmailSuccess(t *testing.T) {
	router := setupRouter(&fakeRegistrationService{})

	token := strings.Repeat("a", 43)

	request := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/auth/verify-email",
		strings.NewReader("token="+token),
	)

	request.Header.Set(
		"Content-Type",
		"application/x-www-form-urlencoded",
	)

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf(
			"expected status 200, got %d: %s",
			recorder.Code,
			recorder.Body.String(),
		)
	}

	if !strings.Contains(recorder.Body.String(), "verified successfully") {
		t.Error("expected successful verification message")
	}
}

func TestConfirmEmailRejectsInvalidToken(t *testing.T) {
	gin.SetMode(gin.TestMode)

	verificationService := &fakeVerificationService{
		token:     strings.Repeat("a", 43),
		verifyErr: errors.New("invalid or expired token"),
	}

	handler := NewHandler(
		&fakeRegistrationService{},
		verificationService,
		&fakeEmailSender{},
		"http://localhost:8080",
	)

	router := gin.New()
	router.POST("/api/v1/auth/verify-email", handler.ConfirmEmail)

	request := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/auth/verify-email",
		strings.NewReader("token="+strings.Repeat("a", 43)),
	)

	request.Header.Set(
		"Content-Type",
		"application/x-www-form-urlencoded",
	)

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d", recorder.Code)
	}
}

func TestConfirmEmailRejectsUnsupportedContentType(t *testing.T) {
	router := setupRouter(&fakeRegistrationService{})

	request := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/auth/verify-email",
		strings.NewReader("token="+strings.Repeat("a", 43)),
	)

	request.Header.Set("Content-Type", "text/plain")

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("expected status 415, got %d", recorder.Code)
	}
}

func TestConfirmEmailRejectsDuplicateTokenFields(t *testing.T) {
	router := setupRouter(&fakeRegistrationService{})

	body := "token=" + strings.Repeat("a", 43) +
		"&token=" + strings.Repeat("b", 43)

	request := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/auth/verify-email",
		strings.NewReader(body),
	)
	request.Header.Set(
		"Content-Type",
		"application/x-www-form-urlencoded",
	)

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d", recorder.Code)
	}
}

func TestConfirmEmailRejectsUnexpectedFormFields(t *testing.T) {
	router := setupRouter(&fakeRegistrationService{})

	body := "token=" + strings.Repeat("a", 43) + "&extra=value"

	request := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/auth/verify-email",
		strings.NewReader(body),
	)
	request.Header.Set(
		"Content-Type",
		"application/x-www-form-urlencoded",
	)

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d", recorder.Code)
	}
}
