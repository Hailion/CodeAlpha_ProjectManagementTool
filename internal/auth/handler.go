package auth

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/hailion/codealpha-project-management-tool/internal/users"
)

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
	return &Handler{
		service: service,
	}
}

type registerRequest struct {
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Email     string `json:"email"`
	Password  string `json:"password"`
}

func (h *Handler) Register(c *gin.Context) {
	var request registerRequest

	c.Request.Body = http.MaxBytesReader(
		c.Writer,
		c.Request.Body,
		1<<20, // 1 MiB
	)

	if err := c.ShouldBindJSON(&request); err != nil {
		var maxBytesErr *http.MaxBytesError

		if errors.As(err, &maxBytesErr) {
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{
				"error": "request body exceeds the 1 MiB limit",
			})
			return
		}

		c.JSON(http.StatusBadRequest, gin.H{
			"error": "invalid JSON request",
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
