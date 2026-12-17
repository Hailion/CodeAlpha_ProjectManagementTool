package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/hailion/codealpha-project-management-tool/internal/users"
)

type fakeRegistrationService struct {
	user          *users.User
	err           error
	findCalls     int
	findEmail     string
	registerCalls int
}

func (f *fakeRegistrationService) FindUnverifiedByEmail(
	ctx context.Context,
	email string,
) (*users.User, error) {
	f.findCalls++
	f.findEmail = email
	return f.user, f.err
}

func (f *fakeRegistrationService) Register(
	ctx context.Context,
	firstName, lastName, email, password string,
) (*users.User, error) {
	f.registerCalls++
	return f.user, f.err
}

type fakeVerificationService struct {
	token         string
	userID        int64
	issueErr      error
	verifyErr     error
	issuedForID   int64
	issuedTo      string
	issuedName    string
	issuedBaseURL string
	verifyCalls   int
	verifiedToken string
}

func (f *fakeVerificationService) Issue(
	ctx context.Context,
	userID int64,
	recipient string,
	firstName string,
	appBaseURL string,
) (string, error) {
	f.issuedForID = userID
	f.issuedTo = recipient
	f.issuedName = firstName
	f.issuedBaseURL = appBaseURL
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

func setupRouter(service RegistrationService) *gin.Engine {
	gin.SetMode(gin.TestMode)

	router := gin.New()

	verificationService := &fakeVerificationService{
		token:  strings.Repeat("a", 43),
		userID: 1,
	}

	handler := NewHandler(
		service,
		verificationService,
		"http://localhost:8080",
		[]byte("01234567890123456789012345678901"),
	)

	router.POST("/api/v1/auth/register", handler.Register)
	router.GET("/api/v1/auth/verify-email", handler.VerifyEmailPage)
	router.POST("/api/v1/auth/verify-email", handler.ConfirmEmail)
	router.POST("/api/v1/auth/resend-verification", handler.ResendVerification)

	return router
}

func setupResendRouter(
	service RegistrationService,
	verificationService *fakeVerificationService,
) *gin.Engine {
	gin.SetMode(gin.TestMode)

	handler := NewHandler(
		service,
		verificationService,
		"http://localhost:8080",
		[]byte("01234567890123456789012345678901"),
	)

	router := gin.New()
	router.POST("/api/v1/auth/resend-verification", handler.ResendVerification)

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

	request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/register", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusAccepted {
		t.Fatalf("expected status 202, got %d: %s", recorder.Code, recorder.Body.String())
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
	service := &fakeRegistrationService{err: users.ErrInvalidInput}
	router := setupRouter(service)

	body := `{"first_name":"","last_name":"User","email":"invalid","password":"123"}`
	request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/register", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Errorf("expected status 400, got %d", recorder.Code)
	}
}

func TestRegisterHandlerDuplicateEmail(t *testing.T) {
	service := &fakeRegistrationService{err: users.ErrEmailAlreadyExists}
	router := setupRouter(service)

	body := `{"first_name":"Test","last_name":"User","email":"test@example.com","password":"Correct-Horse-Battery!"}`
	request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/register", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusConflict {
		t.Errorf("expected status 409, got %d", recorder.Code)
	}
}

func TestRegisterHandlerMalformedJSON(t *testing.T) {
	router := setupRouter(&fakeRegistrationService{})

	request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/register", strings.NewReader(`{"first_name":`))
	request.Header.Set("Content-Type", "application/json")

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Errorf("expected status 400, got %d", recorder.Code)
	}
}

func TestRegisterHandlerInternalError(t *testing.T) {
	service := &fakeRegistrationService{err: errors.New("database unavailable")}
	router := setupRouter(service)

	body := `{"first_name":"Test","last_name":"User","email":"test@example.com","password":"Correct-Horse-Battery!"}`
	request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/register", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusInternalServerError {
		t.Errorf("expected status 500, got %d", recorder.Code)
	}
}

func TestRegisterHandlerOversizedRequest(t *testing.T) {
	router := setupRouter(&fakeRegistrationService{})

	largeBody := `{"first_name":"` + strings.Repeat("A", 1<<20) + `"}`
	request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/register", strings.NewReader(largeBody))
	request.Header.Set("Content-Type", "application/json")

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("expected status 413, got %d: %s", recorder.Code, recorder.Body.String())
	}
}

func TestRegisterRejectsUnknownJSONField(t *testing.T) {
	router := setupRouter(&fakeRegistrationService{})

	body := `{"first_name":"Test","last_name":"User","email":"test@example.com","password":"Correct-Horse-Battery!","is_admin":true}`
	request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/register", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d", recorder.Code)
	}
}

func TestRegisterRejectsTrailingJSONValue(t *testing.T) {
	router := setupRouter(&fakeRegistrationService{})

	body := `{"first_name":"Test","last_name":"User","email":"test@example.com","password":"Correct-Horse-Battery!"} {}`
	request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/register", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d", recorder.Code)
	}
}

func TestRegisterRequiresJSONContentType(t *testing.T) {
	router := setupRouter(&fakeRegistrationService{})

	request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/register", strings.NewReader(`{}`))
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("expected status 415, got %d", recorder.Code)
	}
}

func TestVerifyEmailPageDoesNotConsumeToken(t *testing.T) {
	verificationService := &fakeVerificationService{
		token: strings.Repeat("a", 43),
	}
	handler := NewHandler(
		&fakeRegistrationService{},
		verificationService,
		"http://localhost:8080",
		[]byte("01234567890123456789012345678901"),
	)

	router := gin.New()
	router.GET("/api/v1/auth/verify-email", handler.VerifyEmailPage)

	token := strings.Repeat("a", 43)
	request := httptest.NewRequest(http.MethodGet, "/api/v1/auth/verify-email?token="+token, nil)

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

	if verificationService.verifyCalls != 0 {
		t.Error("GET verification page must not consume the token")
	}
}

func TestVerifyEmailPageRejectsMalformedToken(t *testing.T) {
	router := setupRouter(&fakeRegistrationService{})

	request := httptest.NewRequest(http.MethodGet, "/api/v1/auth/verify-email?token=invalid", nil)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d", recorder.Code)
	}
}

func TestConfirmEmailSuccess(t *testing.T) {
	router := setupRouter(&fakeRegistrationService{})

	token := strings.Repeat("a", 43)
	request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/verify-email", strings.NewReader("token="+token))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", recorder.Code, recorder.Body.String())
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
		"http://localhost:8080",
		[]byte("01234567890123456789012345678901"),
	)

	router := gin.New()
	router.POST("/api/v1/auth/verify-email", handler.ConfirmEmail)

	request := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/auth/verify-email",
		strings.NewReader("token="+strings.Repeat("a", 43)),
	)
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")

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

	body := "token=" + strings.Repeat("a", 43) + "&token=" + strings.Repeat("b", 43)
	request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/verify-email", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d", recorder.Code)
	}
}

func TestConfirmEmailRejectsUnexpectedFormFields(t *testing.T) {
	router := setupRouter(&fakeRegistrationService{})

	body := "token=" + strings.Repeat("a", 43) + "&extra=value"
	request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/verify-email", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d", recorder.Code)
	}
}

func TestResendVerificationSuccess(t *testing.T) {
	service := &fakeRegistrationService{
		user: &users.User{
			ID:        7,
			FirstName: "Test",
			LastName:  "User",
			Email:     "test@example.com",
		},
	}

	verificationService := &fakeVerificationService{
		token: strings.Repeat("a", 43),
	}

	router := setupResendRouter(service, verificationService)

	request := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/auth/resend-verification",
		strings.NewReader(`{"email":"test@example.com"}`),
	)
	request.Header.Set("Content-Type", "application/json")

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusAccepted {
		t.Fatalf("expected status 202, got %d: %s", recorder.Code, recorder.Body.String())
	}

	if service.findCalls != 1 {
		t.Fatalf("expected 1 account lookup, got %d", service.findCalls)
	}

	if verificationService.issuedForID != 7 {
		t.Errorf("expected token for user ID 7, got %d", verificationService.issuedForID)
	}

	if verificationService.issuedTo != "test@example.com" {
		t.Errorf("unexpected recipient: %s", verificationService.issuedTo)
	}

	if verificationService.issuedName != "Test" {
		t.Errorf("unexpected first name: %s", verificationService.issuedName)
	}

	if verificationService.issuedBaseURL != "http://localhost:8080" {
		t.Errorf("unexpected base URL: %s", verificationService.issuedBaseURL)
	}
}

func TestResendVerificationDoesNotRevealIneligibleAccount(t *testing.T) {
	testCases := []struct {
		name string
		user *users.User
	}{
		{name: "unknown account", user: nil},
		{name: "no unverified account found", user: nil},
	}

	var responseBodies []string

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			service := &fakeRegistrationService{user: tc.user}
			verificationService := &fakeVerificationService{}
			router := setupResendRouter(service, verificationService)

			request := httptest.NewRequest(
				http.MethodPost,
				"/api/v1/auth/resend-verification",
				strings.NewReader(`{"email":"test@example.com"}`),
			)
			request.Header.Set("Content-Type", "application/json")

			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, request)

			if recorder.Code != http.StatusAccepted {
				t.Fatalf("expected status 202, got %d", recorder.Code)
			}

			responseBodies = append(responseBodies, strings.TrimSpace(recorder.Body.String()))

			if verificationService.issuedForID != 0 {
				t.Error("ineligible account must not trigger token issuance")
			}
		})
	}

	if responseBodies[0] != responseBodies[1] {
		t.Errorf("account outcomes returned different responses: %q and %q", responseBodies[0], responseBodies[1])
	}
}

func TestResendVerificationRateLimit(t *testing.T) {
	service := &fakeRegistrationService{
		user: &users.User{
			ID:        7,
			FirstName: "Test",
			Email:     "test@example.com",
		},
	}
	verificationService := &fakeVerificationService{}
	router := setupResendRouter(service, verificationService)

	for i := 0; i < resendEmailLimit; i++ {
		request := httptest.NewRequest(
			http.MethodPost,
			"/api/v1/auth/resend-verification",
			strings.NewReader(`{"email":"test@example.com"}`),
		)
		request.Header.Set("Content-Type", "application/json")

		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)

		if recorder.Code != http.StatusAccepted {
			t.Fatalf("request %d: expected status 202, got %d", i+1, recorder.Code)
		}
	}

	if service.findCalls != resendEmailLimit {
		t.Fatalf("expected %d account lookups, got %d", resendEmailLimit, service.findCalls)
	}

	request := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/auth/resend-verification",
		strings.NewReader(`{"email":"test@example.com"}`),
	)
	request.Header.Set("Content-Type", "application/json")

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusAccepted {
		t.Fatalf("expected status 202, got %d: %s", recorder.Code, recorder.Body.String())
	}

	if service.findCalls != resendEmailLimit {
		t.Errorf("rate-limited request should not perform account lookup; got %d lookups", service.findCalls)
	}
}

func TestResendVerificationFailurePaths(t *testing.T) {
	testCases := []struct {
		name      string
		lookupErr error
		issueErr  error
	}{
		{
			name:      "account lookup failure",
			lookupErr: errors.New("database unavailable"),
		},
		{
			name:     "token issuance failure",
			issueErr: errors.New("token generation failed"),
		},
	}

	var responseBodies []string

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			service := &fakeRegistrationService{
				user: &users.User{
					ID:        7,
					FirstName: "Test",
					Email:     "test@example.com",
				},
				err: tc.lookupErr,
			}

			verificationService := &fakeVerificationService{
				token:    strings.Repeat("a", 43),
				issueErr: tc.issueErr,
			}

			router := setupResendRouter(service, verificationService)

			request := httptest.NewRequest(
				http.MethodPost,
				"/api/v1/auth/resend-verification",
				strings.NewReader(`{"email":"test@example.com"}`),
			)
			request.Header.Set("Content-Type", "application/json")

			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, request)

			if recorder.Code != http.StatusAccepted {
				t.Fatalf("expected status 202, got %d: %s", recorder.Code, recorder.Body.String())
			}

			body := strings.TrimSpace(recorder.Body.String())
			responseBodies = append(responseBodies, body)

			if strings.Contains(body, "database unavailable") ||
				strings.Contains(body, "token generation failed") {
				t.Errorf("response exposed an internal error: %s", body)
			}
		})
	}

	for i := 1; i < len(responseBodies); i++ {
		if responseBodies[i] != responseBodies[0] {
			t.Errorf("failure scenarios returned different responses: %q and %q", responseBodies[0], responseBodies[i])
		}
	}
}

func TestResendEmailRateLimitKeyNormalizesEmail(t *testing.T) {
	secret := []byte("01234567890123456789012345678901")

	first := resendEmailRateLimitKey(" User@Example.com ", secret)
	second := resendEmailRateLimitKey("user@example.com", secret)

	if first != second {
		t.Fatal("expected normalized email addresses to produce the same rate-limit key")
	}
}

func TestResendEmailRateLimitKeySeparatesEmails(t *testing.T) {
	secret := []byte("01234567890123456789012345678901")

	first := resendEmailRateLimitKey("first@example.com", secret)
	second := resendEmailRateLimitKey("second@example.com", secret)

	if first == second {
		t.Fatal("expected different email addresses to produce different rate-limit keys")
	}
}

func TestResendEmailRateLimitKeyDependsOnSecret(t *testing.T) {
	firstSecret := []byte("01234567890123456789012345678901")
	secondSecret := []byte("abcdefghijklmnopqrstuvwxyz123456")

	first := resendEmailRateLimitKey("user@example.com", firstSecret)
	second := resendEmailRateLimitKey("user@example.com", secondSecret)

	if first == second {
		t.Fatal("expected different secrets to produce different rate-limit keys")
	}
}

func TestResendVerificationRejectsInvalidRequests(t *testing.T) {
	testCases := []struct {
		name        string
		contentType string
		body        string
		wantStatus  int
	}{
		{
			name:        "unsupported content type",
			contentType: "text/plain",
			body:        `{"email":"test@example.com"}`,
			wantStatus:  http.StatusUnsupportedMediaType,
		},
		{
			name:        "malformed JSON",
			contentType: "application/json",
			body:        `{"email":`,
			wantStatus:  http.StatusBadRequest,
		},
		{
			name:        "unknown JSON field",
			contentType: "application/json",
			body:        `{"email":"test@example.com","extra":"value"}`,
			wantStatus:  http.StatusBadRequest,
		},
		{
			name:        "trailing JSON value",
			contentType: "application/json",
			body:        `{"email":"test@example.com"} {}`,
			wantStatus:  http.StatusBadRequest,
		},
		{
			name:        "oversized request body",
			contentType: "application/json",
			body: `{"email":"test@example.com","extra":"` +
				strings.Repeat("a", maxResendVerificationBodyBytes),
			wantStatus: http.StatusRequestEntityTooLarge,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			service := &fakeRegistrationService{}
			verificationService := &fakeVerificationService{}
			router := setupResendRouter(service, verificationService)

			request := httptest.NewRequest(
				http.MethodPost,
				"/api/v1/auth/resend-verification",
				strings.NewReader(tc.body),
			)
			request.Header.Set("Content-Type", tc.contentType)

			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, request)

			if recorder.Code != tc.wantStatus {
				t.Fatalf("expected status %d, got %d: %s", tc.wantStatus, recorder.Code, recorder.Body.String())
			}

			if service.findCalls != 0 {
				t.Errorf("invalid request reached account lookup; got %d calls", service.findCalls)
			}
		})
	}
}

func TestResendVerificationIPRateLimit(t *testing.T) {
	service := &fakeRegistrationService{}
	verificationService := &fakeVerificationService{}
	router := setupResendRouter(service, verificationService)

	for i := 0; i < resendIPLimit; i++ {
		body := `{"email":"user` + strconv.Itoa(i) + `@example.com"}`

		request := httptest.NewRequest(
			http.MethodPost,
			"/api/v1/auth/resend-verification",
			strings.NewReader(body),
		)
		request.Header.Set("Content-Type", "application/json")
		request.RemoteAddr = "192.0.2.10:54321"

		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)

		if recorder.Code != http.StatusAccepted {
			t.Fatalf("request %d: expected status 202, got %d: %s", i+1, recorder.Code, recorder.Body.String())
		}
	}

	if service.findCalls != resendIPLimit {
		t.Fatalf("expected %d account lookups, got %d", resendIPLimit, service.findCalls)
	}

	request := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/auth/resend-verification",
		strings.NewReader(`{"email":"another@example.com"}`),
	)
	request.Header.Set("Content-Type", "application/json")
	request.RemoteAddr = "192.0.2.10:54321"

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusTooManyRequests {
		t.Fatalf("expected status 429, got %d: %s", recorder.Code, recorder.Body.String())
	}

	if service.findCalls != resendIPLimit {
		t.Errorf("IP-limited request should not perform account lookup; got %d lookups", service.findCalls)
	}
}

func TestRegisterEmailRateLimit(t *testing.T) {
	service := &fakeRegistrationService{
		user: &users.User{ID: 1},
	}

	router := setupRouter(service)

	body := `{
		"first_name": "Test",
		"last_name": "User",
		"email": "test@example.com",
		"password": "StrongPassword123!"
	}`

	for i := 0; i < registerEmailLimit; i++ {
		request := httptest.NewRequest(
			http.MethodPost,
			"/api/v1/auth/register",
			strings.NewReader(body),
		)
		request.Header.Set("Content-Type", "application/json")

		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)

		if response.Code != http.StatusAccepted {
			t.Fatalf(
				"attempt %d: expected status %d, got %d",
				i+1,
				http.StatusAccepted,
				response.Code,
			)
		}
	}

	request := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/auth/register",
		strings.NewReader(body),
	)
	request.Header.Set("Content-Type", "application/json")

	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	if response.Code != http.StatusTooManyRequests {
		t.Fatalf(
			"expected status %d after email limit, got %d",
			http.StatusTooManyRequests,
			response.Code,
		)
	}

	if service.registerCalls != registerEmailLimit {
		t.Fatalf(
			"expected %d registration calls, got %d",
			registerEmailLimit,
			service.registerCalls,
		)
	}
}

func TestRegisterIPRateLimit(t *testing.T) {
	service := &fakeRegistrationService{
		user: &users.User{ID: 1},
	}

	router := setupRouter(service)

	for i := 0; i < registerIPLimit+1; i++ {
		body := fmt.Sprintf(`{
			"first_name": "Test",
			"last_name": "User",
			"email": "test%d@example.com",
			"password": "StrongPassword123!"
		}`, i)

		request := httptest.NewRequest(
			http.MethodPost,
			"/api/v1/auth/register",
			strings.NewReader(body),
		)
		request.Header.Set("Content-Type", "application/json")
		request.RemoteAddr = "192.0.2.10:12345"

		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)

		if i < registerIPLimit && response.Code != http.StatusAccepted {
			t.Fatalf(
				"attempt %d: expected status %d, got %d",
				i+1,
				http.StatusAccepted,
				response.Code,
			)
		}

		if i == registerIPLimit && response.Code != http.StatusTooManyRequests {
			t.Fatalf(
				"expected status %d after IP limit, got %d",
				http.StatusTooManyRequests,
				response.Code,
			)
		}
	}

	if service.registerCalls != registerIPLimit {
		t.Fatalf(
			"expected %d registration calls, got %d",
			registerIPLimit,
			service.registerCalls,
		)
	}
}
