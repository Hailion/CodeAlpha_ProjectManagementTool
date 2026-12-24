package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/hailion/codealpha-project-management-tool/internal/auth"
)

const maxTaskBodyBytes = 16 << 10

type TaskService interface {
	Create(
		ctx context.Context,
		projectID int64,
		ownerID int64,
		input CreateTaskInput,
	) (*Task, error)

	List(
		ctx context.Context,
		projectID int64,
		ownerID int64,
		input ListTasksInput,
	) ([]Task, error)

	Get(
		ctx context.Context,
		taskID int64,
		projectID int64,
		ownerID int64,
	) (*Task, error)

	Update(
		ctx context.Context,
		taskID int64,
		projectID int64,
		ownerID int64,
		input UpdateTaskInput,
	) (*Task, error)

	Delete(
		ctx context.Context,
		taskID int64,
		projectID int64,
		ownerID int64,
	) error
}

type Handler struct {
	service TaskService
}

func NewHandler(service TaskService) *Handler {
	return &Handler{service: service}
}

func (h *Handler) Create(c *gin.Context) {
	ownerID, ok := authenticatedOwnerID(c)
	if !ok {
		return
	}

	projectID, ok := parseProjectID(c)
	if !ok {
		return
	}

	var input CreateTaskInput
	if !decodeTaskRequest(c, &input) {
		return
	}

	task, err := h.service.Create(
		c.Request.Context(),
		projectID,
		ownerID,
		input,
	)
	if err != nil {
		handleTaskError(c, err)
		return
	}

	c.JSON(http.StatusCreated, task)
}

func (h *Handler) List(c *gin.Context) {
	ownerID, ok := authenticatedOwnerID(c)
	if !ok {
		return
	}

	projectID, ok := parseProjectID(c)
	if !ok {
		return
	}

	input, ok := parseListTasksInput(c.Request.URL.Query())
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "invalid pagination parameters",
		})
		return
	}

	tasks, err := h.service.List(
		c.Request.Context(),
		projectID,
		ownerID,
		input,
	)
	if err != nil {
		handleTaskError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"tasks":     tasks,
		"page":      input.Page,
		"page_size": input.PageSize,
	})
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

	taskID, ok := parseTaskID(c)
	if !ok {
		return
	}

	task, err := h.service.Get(
		c.Request.Context(),
		taskID,
		projectID,
		ownerID,
	)
	if err != nil {
		handleTaskError(c, err)
		return
	}

	c.JSON(http.StatusOK, task)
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

	taskID, ok := parseTaskID(c)
	if !ok {
		return
	}

	var input UpdateTaskInput
	if !decodeTaskRequest(c, &input) {
		return
	}

	task, err := h.service.Update(
		c.Request.Context(),
		taskID,
		projectID,
		ownerID,
		input,
	)
	if err != nil {
		handleTaskError(c, err)
		return
	}

	c.JSON(http.StatusOK, task)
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

	taskID, ok := parseTaskID(c)
	if !ok {
		return
	}

	if err := h.service.Delete(
		c.Request.Context(),
		taskID,
		projectID,
		ownerID,
	); err != nil {
		handleTaskError(c, err)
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

func parseTaskID(c *gin.Context) (int64, bool) {
	taskID, err := strconv.ParseInt(c.Param("taskId"), 10, 64)
	if err != nil || taskID <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "invalid task ID",
		})
		return 0, false
	}

	return taskID, true
}

func parseListTasksInput(query url.Values) (ListTasksInput, bool) {
	input := ListTasksInput{
		Page:     1,
		PageSize: DefaultPageSize,
	}

	// Reject unknown query parameters instead of silently ignoring typos.
	for key := range query {
		if key != "page" && key != "page_size" {
			return ListTasksInput{}, false
		}
	}

	if values, exists := query["page"]; exists {
		if len(values) != 1 || values[0] == "" {
			return ListTasksInput{}, false
		}

		page, err := strconv.Atoi(values[0])
		if err != nil || page < 1 {
			return ListTasksInput{}, false
		}

		input.Page = page
	}

	if values, exists := query["page_size"]; exists {
		if len(values) != 1 || values[0] == "" {
			return ListTasksInput{}, false
		}

		pageSize, err := strconv.Atoi(values[0])
		if err != nil || pageSize < 1 || pageSize > MaxPageSize {
			return ListTasksInput{}, false
		}

		input.PageSize = pageSize
	}

	return input, true
}

func decodeTaskRequest(c *gin.Context, destination any) bool {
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
		maxTaskBodyBytes,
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

func handleTaskError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, ErrInvalidInput):
		c.JSON(http.StatusBadRequest, gin.H{
			"error": err.Error(),
		})

	case errors.Is(err, ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{
			"error": "task or project not found",
		})

	default:
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "task operation failed",
		})
	}
}
