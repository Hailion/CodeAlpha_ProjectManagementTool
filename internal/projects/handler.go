package projects

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/hailion/codealpha-project-management-tool/internal/auth"
)

const maxProjectBodyBytes = 16 << 10

type ProjectService interface {
	Create(ctx context.Context, ownerID int64, name string, description *string) (*Project, error)
	ListByOwner(ctx context.Context, ownerID int64) ([]Project, error)
	GetByID(ctx context.Context, projectID, ownerID int64) (*Project, error)
	Update(ctx context.Context, projectID, ownerID int64, name string, description *string) (*Project, error)
	Delete(ctx context.Context, projectID, ownerID int64) error
}

type Handler struct {
	service ProjectService
}

func NewHandler(service ProjectService) *Handler {
	return &Handler{service: service}
}

type projectRequest struct {
	Name        string  `json:"name"`
	Description *string `json:"description"`
}

func (h *Handler) Create(c *gin.Context) {
	ownerID, ok := authenticatedOwnerID(c)
	if !ok {
		return
	}

	var request projectRequest
	if !decodeProjectRequest(c, &request) {
		return
	}

	project, err := h.service.Create(
		c.Request.Context(),
		ownerID,
		request.Name,
		request.Description,
	)
	if err != nil {
		handleProjectError(c, err)
		return
	}

	c.JSON(http.StatusCreated, project)
}

func (h *Handler) List(c *gin.Context) {
	ownerID, ok := authenticatedOwnerID(c)
	if !ok {
		return
	}

	projects, err := h.service.ListByOwner(c.Request.Context(), ownerID)
	if err != nil {
		handleProjectError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{"projects": projects})
}

func (h *Handler) Get(c *gin.Context) {
	ownerID, ok := authenticatedOwnerID(c)
	if !ok {
		return
	}

	projectID, ok := parseProjectID(c)
	if !ok {
		return
	}

	project, err := h.service.GetByID(
		c.Request.Context(),
		projectID,
		ownerID,
	)
	if err != nil {
		handleProjectError(c, err)
		return
	}

	c.JSON(http.StatusOK, project)
}

func (h *Handler) Update(c *gin.Context) {
	ownerID, ok := authenticatedOwnerID(c)
	if !ok {
		return
	}

	projectID, ok := parseProjectID(c)
	if !ok {
		return
	}

	var request projectRequest
	if !decodeProjectRequest(c, &request) {
		return
	}

	project, err := h.service.Update(
		c.Request.Context(),
		projectID,
		ownerID,
		request.Name,
		request.Description,
	)
	if err != nil {
		handleProjectError(c, err)
		return
	}

	c.JSON(http.StatusOK, project)
}

func (h *Handler) Delete(c *gin.Context) {
	ownerID, ok := authenticatedOwnerID(c)
	if !ok {
		return
	}

	projectID, ok := parseProjectID(c)
	if !ok {
		return
	}

	if err := h.service.Delete(
		c.Request.Context(),
		projectID,
		ownerID,
	); err != nil {
		handleProjectError(c, err)
		return
	}

	c.Status(http.StatusNoContent)
}

func authenticatedOwnerID(c *gin.Context) (int64, bool) {
	ownerID, ok := auth.AuthenticatedUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{
			"error": "authentication required",
		})
		return 0, false
	}

	return ownerID, true
}

func parseProjectID(c *gin.Context) (int64, bool) {
	projectID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || projectID <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "invalid project ID",
		})
		return 0, false
	}

	return projectID, true
}

func decodeProjectRequest(c *gin.Context, destination *projectRequest) bool {
	mediaType := strings.ToLower(strings.TrimSpace(strings.Split(
		c.GetHeader("Content-Type"), ";",
	)[0]))

	if mediaType != "application/json" {
		c.JSON(http.StatusUnsupportedMediaType, gin.H{
			"error": "Content-Type must be application/json",
		})
		return false
	}

	c.Request.Body = http.MaxBytesReader(
		c.Writer,
		c.Request.Body,
		maxProjectBodyBytes,
	)

	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(destination); err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{
				"error": "request body exceeds the 16 KiB limit",
			})
			return false
		}

		c.JSON(http.StatusBadRequest, gin.H{
			"error": "invalid JSON request",
		})
		return false
	}

	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "request body must contain exactly one JSON object",
		})
		return false
	}

	return true
}

func handleProjectError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, ErrInvalidInput):
		c.JSON(http.StatusBadRequest, gin.H{
			"error": err.Error(),
		})
	case errors.Is(err, ErrProjectNotFound):
		c.JSON(http.StatusNotFound, gin.H{
			"error": "project not found",
		})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "project operation failed",
		})
	}
}
