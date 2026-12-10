package auth

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/hailion/codealpha-project-management-tool/internal/users"
)

const maxRegistrationBodyBytes = 16 << 10 // 16 KiB

type RegistrationService interface {
	Register(
		ctx context.Context,
		firstName, lastName, email, password string,
	) (*users.User, error)
}

type Handler struct {
	service RegistrationService
}

func NewHandler(service RegistrationService) *Handler {
	return &Handler{service: service}
}

type registerRequest struct {
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Email     string `json:"email"`
	Password  string `json:"password"`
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

	// A request must contain exactly one JSON value.
	// Reject trailing objects or additional data.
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

	c.JSON(http.StatusCreated, gin.H{
		"message": "user registered successfully",
		"user":    user,
	})
}
