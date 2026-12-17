package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/hailion/codealpha-project-management-tool/internal/users"
)

const (
	maxLoginBodyBytes = 4 << 10

	loginIPLimit         = 10
	loginEmailLimit      = 5
	loginRateLimitWindow = 15 * time.Minute

	loginFailureMessage = "invalid email or password"
)

type LoginService interface {
	Authenticate(
		ctx context.Context,
		email string,
		password string,
	) (*users.User, error)
}

type LoginHandler struct {
	service         LoginService
	tokenManager    *TokenManager
	rateLimiter     *RateLimiter
	rateLimitSecret []byte
}

func NewLoginHandler(
	service LoginService,
	tokenManager *TokenManager,
	rateLimitSecret []byte,
) *LoginHandler {
	return &LoginHandler{
		service:         service,
		tokenManager:    tokenManager,
		rateLimiter:     NewRateLimiter(),
		rateLimitSecret: append([]byte(nil), rateLimitSecret...),
	}
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func loginEmailRateLimitKey(email string, secret []byte) string {
	normalizedEmail := strings.ToLower(strings.TrimSpace(email))

	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write([]byte(normalizedEmail))

	return "login:email:" + hex.EncodeToString(mac.Sum(nil))
}

func loginClientIP(remoteAddr string) string {
	if host, _, err := net.SplitHostPort(remoteAddr); err == nil {
		return host
	}

	return remoteAddr
}

func (h *LoginHandler) Login(c *gin.Context) {
	mediaType, _, err := mime.ParseMediaType(
		c.GetHeader("Content-Type"),
	)
	if err != nil || !strings.EqualFold(mediaType, "application/json") {
		c.JSON(http.StatusUnsupportedMediaType, gin.H{
			"error": "Content-Type must be application/json",
		})
		return
	}

	clientIP := loginClientIP(c.Request.RemoteAddr)

	if !h.rateLimiter.Allow(
		"login:ip:"+clientIP,
		loginIPLimit,
		loginRateLimitWindow,
	) {
		c.JSON(http.StatusTooManyRequests, gin.H{
			"error": "too many login attempts; try again later",
		})
		return
	}

	c.Request.Body = http.MaxBytesReader(
		c.Writer,
		c.Request.Body,
		maxLoginBodyBytes,
	)

	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()

	var request loginRequest

	if err := decoder.Decode(&request); err != nil {
		var maxBytesErr *http.MaxBytesError

		if errors.As(err, &maxBytesErr) {
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{
				"error": "request body exceeds the 4 KiB limit",
			})
			return
		}

		c.JSON(http.StatusBadRequest, gin.H{
			"error": "invalid JSON request",
		})
		return
	}

	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "request body must contain exactly one JSON object",
		})
		return
	}

	email := strings.ToLower(strings.TrimSpace(request.Email))

	if email != "" && !h.rateLimiter.Allow(
		loginEmailRateLimitKey(email, h.rateLimitSecret),
		loginEmailLimit,
		loginRateLimitWindow,
	) {
		c.JSON(http.StatusTooManyRequests, gin.H{
			"error": "too many login attempts; try again later",
		})
		return
	}

	user, err := h.service.Authenticate(
		c.Request.Context(),
		email,
		request.Password,
	)

	if err != nil {
		switch {
		case errors.Is(err, users.ErrInvalidCredentials),
			errors.Is(err, users.ErrEmailNotVerified):
			c.JSON(http.StatusUnauthorized, gin.H{
				"error": loginFailureMessage,
			})

		default:
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": "login failed",
			})
		}
		return
	}

	if user == nil || user.ID <= 0 {
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "login failed",
		})
		return
	}

	accessToken, expiresAt, err := h.tokenManager.Issue(
		user.ID,
		user.Email,
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "login failed",
		})
		return
	}

	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{
		"access_token": accessToken,
		"token_type":   "Bearer",
		"expires_at":   expiresAt,
		"user": gin.H{
			"id":         user.ID,
			"first_name": user.FirstName,
			"last_name":  user.LastName,
			"email":      user.Email,
		},
	})
}
