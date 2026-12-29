package projects

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

const (
	InvitationStatusPending  = "pending"
	InvitationStatusAccepted = "accepted"
	InvitationStatusDeclined = "declined"
	InvitationStatusRevoked  = "revoked"

	invitationTTL = 7 * 24 * time.Hour
)

var (
	ErrInvitationNotFound       = errors.New("invitation not found")
	ErrInvitationAlreadyPending = errors.New("pending invitation already exists")
	ErrInvitationExpired        = errors.New("invitation has expired")
	ErrInvitationNotPending     = errors.New("invitation is no longer pending")
	ErrInviteeNotEligible       = errors.New("invitee must be an existing verified user")
	ErrCannotInviteSelf         = errors.New("owner cannot invite themselves")
	ErrInviteeAlreadyMember     = errors.New("user is already a project member")
)

type Invitation struct {
	ID            int64      `json:"id"`
	ProjectID     int64      `json:"project_id"`
	InvitedUserID int64      `json:"invited_user_id"`
	InvitedBy     int64      `json:"invited_by"`
	Status        string     `json:"status"`
	ExpiresAt     time.Time  `json:"expires_at"`
	RespondedAt   *time.Time `json:"responded_at"`
	CreatedAt     time.Time  `json:"created_at"`
}

const invitationColumns = `
	id,
	project_id,
	invited_user_id,
	invited_by,
	status,
	expires_at,
	responded_at,
	created_at
`

// CreateInvitation creates a pending invitation for a verified user.
// Only the project owner can invite. An expired pending invitation for the
// same project and user is kept as history and marked revoked in the same
// transaction.
func (r *Repository) CreateInvitation(
	ctx context.Context,
	projectID int64,
	ownerID int64,
	invitedUserID int64,
) (*Invitation, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin invitation creation transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	// Lock order: projects row -> project_invitations row -> project_members.
	var actualOwnerID int64

	err = tx.QueryRow(ctx, `
		SELECT owner_id
		FROM projects
		WHERE id = $1
		FOR UPDATE
	`, projectID).Scan(&actualOwnerID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && actualOwnerID != ownerID) {
		return nil, ErrProjectNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lock project for invitation: %w", err)
	}

	if invitedUserID == actualOwnerID {
		return nil, ErrCannotInviteSelf
	}

	var eligible bool

	err = tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM users
			WHERE id = $1
			  AND email_verified_at IS NOT NULL
		)
	`, invitedUserID).Scan(&eligible)
	if err != nil {
		return nil, fmt.Errorf("check invitee eligibility: %w", err)
	}
	if !eligible {
		return nil, ErrInviteeNotEligible
	}

	var isMember bool

	err = tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM project_members
			WHERE project_id = $1
			  AND user_id = $2
		)
	`, projectID, invitedUserID).Scan(&isMember)
	if err != nil {
		return nil, fmt.Errorf("check existing project member: %w", err)
	}
	if isMember {
		return nil, ErrInviteeAlreadyMember
	}

	var pendingID int64
	var active bool

	err = tx.QueryRow(ctx, `
		SELECT id, (expires_at > NOW())
		FROM project_invitations
		WHERE project_id = $1
		  AND invited_user_id = $2
		  AND status = 'pending'
		FOR UPDATE
	`, projectID, invitedUserID).Scan(&pendingID, &active)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("lock pending invitation: %w", err)
	}
	if err == nil {
		if active {
			return nil, ErrInvitationAlreadyPending
		}

		// Keep expired invitation history as revoked.
		_, err = tx.Exec(ctx, `
			UPDATE project_invitations
			SET status = 'revoked',
			    responded_at = NOW()
			WHERE id = $1
		`, pendingID)
		if err != nil {
			return nil, fmt.Errorf("revoke expired pending invitation: %w", err)
		}
	}

	invitation, err := scanInvitation(tx.QueryRow(ctx, `
		INSERT INTO project_invitations (
			project_id,
			invited_user_id,
			invited_by,
			expires_at
		)
		VALUES ($1, $2, $3, NOW() + $4::INTERVAL)
		RETURNING `+invitationColumns,
		projectID,
		invitedUserID,
		ownerID,
		fmt.Sprintf("%d seconds", int64(invitationTTL/time.Second)),
	))
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			switch {
			case pgErr.Code == "23505" &&
				pgErr.ConstraintName == "project_invitations_one_pending":
				return nil, ErrInvitationAlreadyPending
			case pgErr.Code == "23503" &&
				pgErr.ConstraintName == "project_invitations_invited_user_id_fkey":
				return nil, ErrInviteeNotEligible
			}
		}

		return nil, fmt.Errorf("create invitation: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit invitation creation transaction: %w", err)
	}

	return invitation, nil
}

// ListInvitationsByProject returns all invitations for a project owned by
// ownerID. Non-owners and missing projects get ErrProjectNotFound.
// The ownership check and the invitation read use one statement so both see
// the same snapshot.
func (r *Repository) ListInvitationsByProject(
	ctx context.Context,
	projectID int64,
	ownerID int64,
) ([]Invitation, error) {
	rows, err := r.db.Query(ctx, `
		SELECT
			i.id,
			i.project_id,
			i.invited_user_id,
			i.invited_by,
			i.status,
			i.expires_at,
			i.responded_at,
			i.created_at
		FROM projects p
		LEFT JOIN project_invitations i ON i.project_id = p.id
		WHERE p.id = $1
		  AND p.owner_id = $2
		ORDER BY i.created_at DESC NULLS LAST, i.id DESC
	`, projectID, ownerID)
	if err != nil {
		return nil, fmt.Errorf("list project invitations: %w", err)
	}
	defer rows.Close()

	invitations := make([]Invitation, 0)
	projectFound := false

	for rows.Next() {
		projectFound = true

		var id pgtype.Int8
		var invitationProjectID pgtype.Int8
		var invitedUserID pgtype.Int8
		var invitedBy pgtype.Int8
		var status pgtype.Text
		var expiresAt pgtype.Timestamptz
		var respondedAt pgtype.Timestamptz
		var createdAt pgtype.Timestamptz

		err := rows.Scan(
			&id,
			&invitationProjectID,
			&invitedUserID,
			&invitedBy,
			&status,
			&expiresAt,
			&respondedAt,
			&createdAt,
		)
		if err != nil {
			return nil, fmt.Errorf("scan project invitation: %w", err)
		}

		if !id.Valid {
			// LEFT JOIN row for an existing project with no invitations.
			continue
		}

		invitation := Invitation{
			ID:            id.Int64,
			ProjectID:     invitationProjectID.Int64,
			InvitedUserID: invitedUserID.Int64,
			InvitedBy:     invitedBy.Int64,
			Status:        status.String,
			ExpiresAt:     expiresAt.Time,
			CreatedAt:     createdAt.Time,
		}
		if respondedAt.Valid {
			value := respondedAt.Time
			invitation.RespondedAt = &value
		}

		invitations = append(invitations, invitation)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate project invitations: %w", err)
	}

	if !projectFound {
		return nil, ErrProjectNotFound
	}

	return invitations, nil
}

// ListInvitationsForUser returns all invitations sent to userID.
func (r *Repository) ListInvitationsForUser(
	ctx context.Context,
	userID int64,
) ([]Invitation, error) {
	rows, err := r.db.Query(ctx, `
		SELECT `+invitationColumns+`
		FROM project_invitations
		WHERE invited_user_id = $1
		ORDER BY created_at DESC, id DESC
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("list received invitations: %w", err)
	}
	defer rows.Close()

	invitations := make([]Invitation, 0)

	for rows.Next() {
		invitation, err := scanInvitation(rows)
		if err != nil {
			return nil, fmt.Errorf("scan received invitation: %w", err)
		}

		invitations = append(invitations, *invitation)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate received invitations: %w", err)
	}

	return invitations, nil
}

// RevokeInvitation revokes a pending invitation. Only the project owner can
// revoke an invitation of their project.
func (r *Repository) RevokeInvitation(
	ctx context.Context,
	invitationID int64,
	projectID int64,
	ownerID int64,
) (*Invitation, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin invitation revocation transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	var actualOwnerID int64

	err = tx.QueryRow(ctx, `
		SELECT owner_id
		FROM projects
		WHERE id = $1
		FOR UPDATE
	`, projectID).Scan(&actualOwnerID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && actualOwnerID != ownerID) {
		return nil, ErrProjectNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lock project for invitation revocation: %w", err)
	}

	var lockedID int64

	err = tx.QueryRow(ctx, `
		SELECT id
		FROM project_invitations
		WHERE id = $1
		  AND project_id = $2
		FOR UPDATE
	`, invitationID, projectID).Scan(&lockedID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrInvitationNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lock invitation for revocation: %w", err)
	}

	invitation, err := scanInvitation(tx.QueryRow(ctx, `
		UPDATE project_invitations
		SET status = 'revoked',
		    responded_at = NOW()
		WHERE id = $1
		  AND project_id = $2
		  AND status = 'pending'
		RETURNING `+invitationColumns,
		invitationID,
		projectID,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrInvitationNotPending
	}
	if err != nil {
		return nil, fmt.Errorf("revoke invitation: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit invitation revocation transaction: %w", err)
	}

	return invitation, nil
}

// AcceptInvitation accepts a pending invitation and adds the invited user as
// a project member in one transaction.
func (r *Repository) AcceptInvitation(
	ctx context.Context,
	invitationID int64,
	userID int64,
) (*Invitation, error) {
	return r.respondToInvitation(ctx, invitationID, userID, true)
}

// DeclineInvitation declines a pending invitation.
func (r *Repository) DeclineInvitation(
	ctx context.Context,
	invitationID int64,
	userID int64,
) (*Invitation, error) {
	return r.respondToInvitation(ctx, invitationID, userID, false)
}

func (r *Repository) respondToInvitation(
	ctx context.Context,
	invitationID int64,
	userID int64,
	accept bool,
) (*Invitation, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin invitation response transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	// Read the project ID without a lock. Only the invited user can find a row.
	var projectID int64

	err = tx.QueryRow(ctx, `
		SELECT project_id
		FROM project_invitations
		WHERE id = $1
		  AND invited_user_id = $2
	`, invitationID, userID).Scan(&projectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrInvitationNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find invitation for response: %w", err)
	}

	var lockedProjectID int64

	err = tx.QueryRow(ctx, `
		SELECT id
		FROM projects
		WHERE id = $1
		FOR UPDATE
	`, projectID).Scan(&lockedProjectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrInvitationNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lock project for invitation response: %w", err)
	}

	var status string
	var active bool

	err = tx.QueryRow(ctx, `
		SELECT status, (expires_at > NOW())
		FROM project_invitations
		WHERE id = $1
		  AND project_id = $2
		  AND invited_user_id = $3
		FOR UPDATE
	`, invitationID, projectID, userID).Scan(&status, &active)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrInvitationNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lock invitation for response: %w", err)
	}

	if status != InvitationStatusPending {
		return nil, ErrInvitationNotPending
	}
	if !active {
		return nil, ErrInvitationExpired
	}

	if accept {
		_, err = tx.Exec(ctx, `
			INSERT INTO project_members (project_id, user_id)
			VALUES ($1, $2)
			ON CONFLICT (project_id, user_id) DO NOTHING
		`, projectID, userID)
		if err != nil {
			return nil, fmt.Errorf("add project member: %w", err)
		}
	}

	nextStatus := InvitationStatusDeclined
	if accept {
		nextStatus = InvitationStatusAccepted
	}

	invitation, err := scanInvitation(tx.QueryRow(ctx, `
		UPDATE project_invitations
		SET status = $2,
		    responded_at = NOW()
		WHERE id = $1
		  AND project_id = $3
		  AND invited_user_id = $4
		  AND status = 'pending'
		RETURNING `+invitationColumns,
		invitationID,
		nextStatus,
		projectID,
		userID,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrInvitationNotPending
	}
	if err != nil {
		return nil, fmt.Errorf("respond to invitation: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit invitation response transaction: %w", err)
	}

	return invitation, nil
}

func scanInvitation(row pgx.Row) (*Invitation, error) {
	invitation := &Invitation{}
	var respondedAt pgtype.Timestamptz

	err := row.Scan(
		&invitation.ID,
		&invitation.ProjectID,
		&invitation.InvitedUserID,
		&invitation.InvitedBy,
		&invitation.Status,
		&invitation.ExpiresAt,
		&respondedAt,
		&invitation.CreatedAt,
	)
	if err != nil {
		return nil, err
	}

	if respondedAt.Valid {
		value := respondedAt.Time
		invitation.RespondedAt = &value
	}

	return invitation, nil
}
