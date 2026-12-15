package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/hailion/codealpha-project-management-tool/internal/email"
	"github.com/hailion/codealpha-project-management-tool/internal/users"
)

const (
	maxRegistrationBodyBytes       = 16 << 10 // 16 KiB
	maxResendVerificationBodyBytes = 2 << 10  // 2 KiB

	resendIPLimit         = 10
	resendEmailLimit      = 3
	resendRateLimitWindow = 15 * time.Minute

	resendAcceptedMessage = "if an eligible account exists, a verification email will be sent"
)

type RegistrationService interface {
	Register(
		ctx context.Context,
		firstName, lastName, email, password string,
	) (*users.User, error)

	FindUnverifiedByEmail(
		ctx context.Context,
		email string,
	) (*users.User, error)
}

type VerificationService interface {
	Issue(ctx context.Context, userID int64) (string, error)
	Verify(ctx context.Context, rawToken string) (int64, error)
}

type Handler struct {
	service             RegistrationService
	verificationService VerificationService
	emailSender         email.VerificationSender
	appBaseURL          string
	rateLimiter         *RateLimiter
	rateLimitSecret     []byte
}

func NewHandler(
	service RegistrationService,
	verificationService VerificationService,
	emailSender email.VerificationSender,
	appBaseURL string,
	rateLimitSecret []byte,
) *Handler {
	return &Handler{
		service:             service,
		verificationService: verificationService,
		emailSender:         emailSender,
		appBaseURL:          strings.TrimRight(strings.TrimSpace(appBaseURL), "/"),
		rateLimiter:         NewRateLimiter(),
		rateLimitSecret:     append([]byte(nil), rateLimitSecret...),
	}
}

type registerRequest struct {
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Email     string `json:"email"`
	Password  string `json:"password"`
}

type resendVerificationRequest struct {
	Email string `json:"email"`
}

func resendEmailRateLimitKey(email string, secret []byte) string {
	normalizedEmail := strings.ToLower(strings.TrimSpace(email))

	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write([]byte(normalizedEmail))

	return "email:" + hex.EncodeToString(mac.Sum(nil))
}

func (h *Handler) Register(c *gin.Context) {
	mediaType, _, err := mime.ParseMediaType(c.GetHeader("Content-Type"))

	if err != nil || !strings.EqualFold(mediaType, "application/json") {
		c.JSON(http.StatusUnsupportedMediaType, gin.H{
			"error": "Content-Type must be application/json",
		})
		return
	}

	c.Request.Body = http.MaxBytesReader(
		c.Writer,
		c.Request.Body,
		maxRegistrationBodyBytes,
	)

	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()

	var request registerRequest

	if err := decoder.Decode(&request); err != nil {
		var maxBytesErr *http.MaxBytesError

		if errors.As(err, &maxBytesErr) {
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{
				"error": "request body exceeds the 16 KiB limit",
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

	user, err := h.service.Register(
		c.Request.Context(),
		request.FirstName,
		request.LastName,
		request.Email,
		request.Password,
	)

	if err != nil {
		switch {
		case errors.Is(err, users.ErrInvalidInput):
			c.JSON(http.StatusBadRequest, gin.H{
				"error": err.Error(),
			})

		case errors.Is(err, users.ErrEmailAlreadyExists):
			c.JSON(http.StatusConflict, gin.H{
				"error": "email address is already registered",
			})

		default:
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": "registration failed",
			})
		}

		return
	}

	if user == nil || user.ID <= 0 {
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "registration failed",
		})
		return
	}

	token, err := h.verificationService.Issue(
		c.Request.Context(),
		user.ID,
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "account created but verification could not be initiated",
		})
		return
	}

	if h.appBaseURL == "" {
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "verification URL is not configured",
		})
		return
	}

	verificationURL := fmt.Sprintf(
		"%s/api/v1/auth/verify-email?token=%s",
		h.appBaseURL,
		url.QueryEscape(token),
	)

	if err := h.emailSender.SendVerificationEmail(
		c.Request.Context(),
		user.Email,
		user.FirstName,
		verificationURL,
	); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"error": "account created but verification email could not be sent; try again later",
		})
		return
	}

	c.JSON(http.StatusAccepted, gin.H{
		"message": "registration successful; check your email to verify your account",
		"user":    user,
	})
}

func (h *Handler) VerifyEmailPage(c *gin.Context) {
	token := strings.TrimSpace(c.Query("token"))

	if len(token) != 43 {
		c.String(http.StatusBadRequest, "Invalid or expired verification link.")
		return
	}

	c.Header("Cache-Control", "no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Referrer-Policy", "no-referrer")
	c.Header(
		"Content-Security-Policy",
		"default-src 'none'; form-action 'self'; style-src 'unsafe-inline'",
	)

	safeToken := html.EscapeString(token)

	page := fmt.Sprintf(`<!DOCTYPE html>
<html lang="en">
<head>
	<meta charset="UTF-8">
	<meta name="viewport" content="width=device-width, initial-scale=1">
	<title>Verify your email</title>
</head>
<body>
	<main>
		<h1>Verify your email address</h1>
		<p>Click the button below to complete email verification.</p>
		<form method="POST" action="/api/v1/auth/verify-email">
			<input type="hidden" name="token" value="%s">
			<button type="submit">Verify email address</button>
		</form>
	</main>
</body>
</html>`, safeToken)

	c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(page))
}

func (h *Handler) ConfirmEmail(c *gin.Context) {
	mediaType, _, err := mime.ParseMediaType(c.GetHeader("Content-Type"))
	if err != nil || !strings.EqualFold(mediaType, "application/x-www-form-urlencoded") {
		c.String(http.StatusUnsupportedMediaType, "Unsupported content type.")
		return
	}

	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1024)

	if err := c.Request.ParseForm(); err != nil {
		c.String(http.StatusBadRequest, "Invalid verification request.")
		return
	}

	tokenValues, exists := c.Request.PostForm["token"]

	if !exists || len(tokenValues) != 1 || len(c.Request.PostForm) != 1 {
		c.String(http.StatusBadRequest, "Invalid verification request.")
		return
	}

	token := strings.TrimSpace(tokenValues[0])

	if len(token) != 43 {
		c.String(http.StatusBadRequest, "Invalid or expired verification link.")
		return
	}

	_, err = h.verificationService.Verify(c.Request.Context(), token)
	if err != nil {
		c.String(
			http.StatusBadRequest,
			"This verification link is invalid, expired, or has already been used.",
		)
		return
	}

	c.Header("Cache-Control", "no-store")
	c.Header("X-Content-Type-Options", "nosniff")

	c.String(
		http.StatusOK,
		"Your email address has been verified successfully. You can now sign in.",
	)
}

func (h *Handler) ResendVerification(c *gin.Context) {
	// Validate content type.
	mediaType, _, err := mime.ParseMediaType(c.GetHeader("Content-Type"))
	if err != nil || !strings.EqualFold(mediaType, "application/json") {
		c.JSON(http.StatusUnsupportedMediaType, gin.H{
			"error": "Content-Type must be application/json",
		})
		return
	}

	// Limit request body size.
	c.Request.Body = http.MaxBytesReader(
		c.Writer,
		c.Request.Body,
		maxResendVerificationBodyBytes,
	)

	// Strict JSON decoding.
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()

	var request resendVerificationRequest

	if err := decoder.Decode(&request); err != nil {
		var maxBytesErr *http.MaxBytesError

		if errors.As(err, &maxBytesErr) {
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{
				"error": "request body exceeds the 2 KiB limit",
			})
			return
		}

		c.JSON(http.StatusBadRequest, gin.H{
			"error": "invalid JSON request",
		})
		return
	}

	// Reject trailing JSON values or malformed trailing content.
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "request body must contain exactly one JSON object",
		})
		return
	}

	// Apply IP-based rate limiting using the direct connection address.
	clientIP := c.Request.RemoteAddr

	if host, _, err := net.SplitHostPort(clientIP); err == nil {
		clientIP = host
	}

	if !h.rateLimiter.Allow(
		"ip:"+clientIP,
		resendIPLimit,
		resendRateLimitWindow,
	) {
		c.JSON(http.StatusTooManyRequests, gin.H{
			"error": "too many requests; try again later",
		})
		return
	}

	// Normalize email before applying the email-based limit.
	emailAddress := strings.ToLower(strings.TrimSpace(request.Email))

	if !h.rateLimiter.Allow(
		resendEmailRateLimitKey(emailAddress, h.rateLimitSecret),
		resendEmailLimit,
		resendRateLimitWindow,
	) {
		c.JSON(http.StatusAccepted, gin.H{
			"message": resendAcceptedMessage,
		})
		return
	}

	// Look up only unverified accounts.
	user, err := h.service.FindUnverifiedByEmail(
		c.Request.Context(),
		emailAddress,
	)

	// Do not reveal whether an account exists or is verified.
	if err != nil {
		if !errors.Is(err, users.ErrInvalidInput) {
			log.Printf("resend verification: account lookup failed: %v", err)
		}

		c.JSON(http.StatusAccepted, gin.H{
			"message": resendAcceptedMessage,
		})
		return
	}

	if user == nil || user.ID <= 0 {
		c.JSON(http.StatusAccepted, gin.H{
			"message": resendAcceptedMessage,
		})
		return
	}

	if h.appBaseURL == "" {
		log.Printf("resend verification: application base URL is not configured")

		c.JSON(http.StatusAccepted, gin.H{
			"message": resendAcceptedMessage,
		})
		return
	}

	// Issue a new token. The verification repository invalidates
	// previous unused tokens when issuing a replacement.
	token, err := h.verificationService.Issue(
		c.Request.Context(),
		user.ID,
	)

	if err != nil {
		log.Printf("resend verification: token issuance failed: %v", err)

		c.JSON(http.StatusAccepted, gin.H{
			"message": resendAcceptedMessage,
		})
		return
	}

	verificationURL := fmt.Sprintf(
		"%s/api/v1/auth/verify-email?token=%s",
		h.appBaseURL,
		url.QueryEscape(token),
	)

	// Send the replacement verification email.
	if err := h.emailSender.SendVerificationEmail(
		c.Request.Context(),
		user.Email,
		user.FirstName,
		verificationURL,
	); err != nil {
		log.Printf("resend verification: email delivery failed: %v", err)
	}

	// Always return the same response for account eligibility outcomes.
	c.JSON(http.StatusAccepted, gin.H{
		"message": resendAcceptedMessage,
	})
}
