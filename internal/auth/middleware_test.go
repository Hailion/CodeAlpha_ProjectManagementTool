package auth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestRequireAuthenticationRejectsInvalidRequests(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tokenManager, err := NewTokenManager(
		[]byte(strings.Repeat("a", 32)),
		"project-management-tool",
		15*60*1e9,
	)
	if err != nil {
		t.Fatalf("NewTokenManager() error = %v", err)
	}

	validToken, _, err := tokenManager.Issue(42, "user@example.com")
	if err != nil {
		t.Fatalf("Issue() error = %v", err)
	}

	tests := []struct {
		name         string
		manager      *TokenManager
		header       string
		wantNextCall bool
	}{
		{
			name:    "missing authorization header",
			manager: tokenManager,
		},
		{
			name:    "malformed authorization header",
			manager: tokenManager,
			header:  "Bearer",
		},
		{
			name:    "wrong authorization scheme",
			manager: tokenManager,
			header:  "Basic " + validToken,
		},
		{
			name:    "invalid token",
			manager: tokenManager,
			header:  "Bearer invalid.token.value",
		},
		{
			name:    "nil token manager",
			manager: nil,
			header:  "Bearer " + validToken,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			nextCalled := false

			router := gin.New()
			router.GET(
				"/protected",
				RequireAuthentication(tt.manager),
				func(c *gin.Context) {
					nextCalled = true
					c.Status(http.StatusOK)
				},
			)

			request := httptest.NewRequest(http.MethodGet, "/protected", nil)
			if tt.header != "" {
				request.Header.Set("Authorization", tt.header)
			}

			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, request)

			if recorder.Code != http.StatusUnauthorized {
				t.Fatalf(
					"status = %d, want %d; body = %s",
					recorder.Code,
					http.StatusUnauthorized,
					recorder.Body.String(),
				)
			}

			if nextCalled {
				t.Fatal("protected handler was called for an unauthorized request")
			}

			if !strings.Contains(recorder.Body.String(), "authentication required") {
				t.Fatalf("unexpected response body: %s", recorder.Body.String())
			}
		})
	}
}

func TestRequireAuthenticationSetsAuthenticatedUserID(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tokenManager, err := NewTokenManager(
		[]byte(strings.Repeat("b", 32)),
		"project-management-tool",
		15*60*1e9,
	)
	if err != nil {
		t.Fatalf("NewTokenManager() error = %v", err)
	}

	const expectedUserID int64 = 42

	token, _, err := tokenManager.Issue(expectedUserID, "user@example.com")
	if err != nil {
		t.Fatalf("Issue() error = %v", err)
	}

	router := gin.New()
	router.GET(
		"/protected",
		RequireAuthentication(tokenManager),
		func(c *gin.Context) {
			userID, ok := AuthenticatedUserID(c)
			if !ok {
				c.JSON(http.StatusInternalServerError, gin.H{
					"error": "authenticated user ID missing",
				})
				return
			}

			c.JSON(http.StatusOK, gin.H{
				"user_id": userID,
			})
		},
	)

	request := httptest.NewRequest(http.MethodGet, "/protected", nil)
	request.Header.Set("Authorization", "Bearer "+token)

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf(
			"status = %d, want %d; body = %s",
			recorder.Code,
			http.StatusOK,
			recorder.Body.String(),
		)
	}

	if !strings.Contains(recorder.Body.String(), `"user_id":42`) {
		t.Fatalf("response does not contain the expected user ID: %s", recorder.Body.String())
	}
}

func TestAuthenticatedUserIDWithoutAuthentication(t *testing.T) {
	gin.SetMode(gin.TestMode)

	context, _ := gin.CreateTestContext(httptest.NewRecorder())

	userID, ok := AuthenticatedUserID(context)
	if ok {
		t.Fatalf("AuthenticatedUserID() ok = true, want false; userID = %d", userID)
	}

	if userID != 0 {
		t.Fatalf("AuthenticatedUserID() userID = %d, want 0", userID)
	}

	if userID, ok := AuthenticatedUserID(nil); ok || userID != 0 {
		t.Fatalf("AuthenticatedUserID(nil) = (%d, %t), want (0, false)", userID, ok)
	}
}
