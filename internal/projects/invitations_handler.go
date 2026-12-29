package projects

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/mail"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/hailion/codealpha-project-management-tool/internal/auth"
	"github.com/hailion/codealpha-project-management-tool/internal/users"
	"github.com/jackc/pgx/v5"
)

const (
	maxInvitationBodyBytes  = 16 << 10
	maxInvitationEmailBytes = 255
)

type InvitationService interface {
	CreateInvitation(ctx context.Context, projectID, ownerID, invitedUserID int64) (*Invitation, error)
	ListInvitationsByProject(ctx context.Context, projectID, ownerID int64) ([]Invitation, error)
	ListInvitationsForUser(ctx context.Context, userID int64) ([]Invitation, error)
	RevokeInvitation(ctx context.Context, invitationID, projectID, ownerID int64) (*Invitation, error)
	AcceptInvitation(ctx context.Context, invitationID, userID int64) (*Invitation, error)
	DeclineInvitation(ctx context.Context, invitationID, userID int64) (*Invitation, error)
}

// InviteeLookup resolves an email address to an existing user.
// users.Repository already implements this method.
type InviteeLookup interface {
	GetByEmail(ctx context.Context, email string) (*users.User, error)
}

type InvitationHandler struct {
	service InvitationService
	users   InviteeLookup
}

func NewInvitationHandler(service InvitationService, lookup InviteeLookup) *InvitationHandler {
	return &InvitationHandler{service: service, users: lookup}
}

type createInvitationRequest struct {
	Email string `json:"email"`
}

func (h *InvitationHandler) Create(c *gin.Context) {
	ownerID, ok := authenticatedInvitationUserID(c)
	if !ok {
		return
	}

	projectID, ok := parseProjectID(c)
	if !ok {
		return
	}

	var request createInvitationRequest
	if !decodeInvitationRequest(c, &request) {
		return
	}

	email, ok := normalizeInvitationEmail(request.Email)
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "invalid email address",
		})
		return
	}

	// Verify project ownership before resolving the invitee. This prevents
	// leaking whether an email belongs to an existing user to callers who
	// are not the project owner.
	if _, err := h.service.ListInvitationsByProject(
		c.Request.Context(),
		projectID,
		ownerID,
	); err != nil {
		handleInvitationError(c, err)
		return
	}

	invitee, err := h.users.GetByEmail(c.Request.Context(), email)
	if errors.Is(err, pgx.ErrNoRows) {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "invitee must be an existing verified user",
		})
		return
	}
	if err != nil {
		handleInvitationError(c, err)
		return
	}
	if invitee == nil || invitee.ID <= 0 || invitee.EmailVerifiedAt == nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "invitee must be an existing verified user",
		})
		return
	}

	invitation, err := h.service.CreateInvitation(
		c.Request.Context(),
		projectID,
		ownerID,
		invitee.ID,
	)
	if err != nil {
		handleInvitationError(c, err)
		return
	}

	c.JSON(http.StatusCreated, invitation)
}

func (h *InvitationHandler) ListByProject(c *gin.Context) {
	ownerID, ok := authenticatedInvitationUserID(c)
	if !ok {
		return
	}

	projectID, ok := parseProjectID(c)
	if !ok {
		return
	}

	invitations, err := h.service.ListInvitationsByProject(
		c.Request.Context(),
		projectID,
		ownerID,
	)
	if err != nil {
		handleInvitationError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{"invitations": invitations})
}

func (h *InvitationHandler) ListReceived(c *gin.Context) {
	userID, ok := authenticatedInvitationUserID(c)
	if !ok {
		return
	}

	invitations, err := h.service.ListInvitationsForUser(
		c.Request.Context(),
		userID,
	)
	if err != nil {
		handleInvitationError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{"invitations": invitations})
}

func (h *InvitationHandler) Revoke(c *gin.Context) {
	ownerID, ok := authenticatedInvitationUserID(c)
	if !ok {
		return
	}

	projectID, ok := parseProjectID(c)
	if !ok {
		return
	}

	invitationID, ok := parseInvitationID(c)
	if !ok {
		return
	}

	invitation, err := h.service.RevokeInvitation(
		c.Request.Context(),
		invitationID,
		projectID,
		ownerID,
	)
	if err != nil {
		handleInvitationError(c, err)
		return
	}

	c.JSON(http.StatusOK, invitation)
}

func (h *InvitationHandler) Accept(c *gin.Context) {
	userID, ok := authenticatedInvitationUserID(c)
	if !ok {
		return
	}

	invitationID, ok := parseInvitationID(c)
	if !ok {
		return
	}

	invitation, err := h.service.AcceptInvitation(
		c.Request.Context(),
		invitationID,
		userID,
	)
	if err != nil {
		handleInvitationError(c, err)
		return
	}

	c.JSON(http.StatusOK, invitation)
}

func (h *InvitationHandler) Decline(c *gin.Context) {
	userID, ok := authenticatedInvitationUserID(c)
	if !ok {
		return
	}

	invitationID, ok := parseInvitationID(c)
	if !ok {
		return
	}

	invitation, err := h.service.DeclineInvitation(
		c.Request.Context(),
		invitationID,
		userID,
	)
	if err != nil {
		handleInvitationError(c, err)
		return
	}

	c.JSON(http.StatusOK, invitation)
}

func authenticatedInvitationUserID(c *gin.Context) (int64, bool) {
	userID, ok := auth.AuthenticatedUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{
			"error": "authentication required",
		})
		return 0, false
	}

	return userID, true
}

func parseInvitationID(c *gin.Context) (int64, bool) {
	invitationID, err := strconv.ParseInt(c.Param("invitationId"), 10, 64)
	if err != nil || invitationID <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "invalid invitation ID",
		})
		return 0, false
	}

	return invitationID, true
}

func normalizeInvitationEmail(value string) (string, bool) {
	email := strings.ToLower(strings.TrimSpace(value))
	if email == "" || len(email) > maxInvitationEmailBytes {
		return "", false
	}

	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email {
		return "", false
	}

	parts := strings.Split(email, "@")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", false
	}

	return email, true
}

func decodeInvitationRequest(
	c *gin.Context,
	destination *createInvitationRequest,
) bool {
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
		maxInvitationBodyBytes,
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

func handleInvitationError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, ErrInvalidInput):
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "invalid input",
		})
	case errors.Is(err, ErrProjectNotFound):
		c.JSON(http.StatusNotFound, gin.H{
			"error": "project not found",
		})
	case errors.Is(err, ErrInvitationNotFound):
		c.JSON(http.StatusNotFound, gin.H{
			"error": "invitation not found",
		})
	case errors.Is(err, ErrInvitationAlreadyPending):
		c.JSON(http.StatusConflict, gin.H{
			"error": "pending invitation already exists",
		})
	case errors.Is(err, ErrInviteeAlreadyMember):
		c.JSON(http.StatusConflict, gin.H{
			"error": "user is already a project member",
		})
	case errors.Is(err, ErrCannotInviteSelf):
		c.JSON(http.StatusConflict, gin.H{
			"error": "owner cannot invite themselves",
		})
	case errors.Is(err, ErrInvitationExpired):
		c.JSON(http.StatusConflict, gin.H{
			"error": "invitation has expired",
		})
	case errors.Is(err, ErrInvitationNotPending):
		c.JSON(http.StatusConflict, gin.H{
			"error": "invitation is no longer pending",
		})
	case errors.Is(err, ErrInviteeNotEligible):
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "invitee must be an existing verified user",
		})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "invitation operation failed",
		})
	}
}
