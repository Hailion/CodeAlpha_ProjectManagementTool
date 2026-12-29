package projects

import (
	"context"
	"fmt"
)

// CreateInvitation sends a pending invitation to a verified user.
// Only the project owner can invite. Repository errors keep their meaning.
func (s *Service) CreateInvitation(
	ctx context.Context,
	projectID int64,
	ownerID int64,
	invitedUserID int64,
) (*Invitation, error) {
	if projectID <= 0 || ownerID <= 0 || invitedUserID <= 0 {
		return nil, fmt.Errorf(
			"%w: project, owner, and invitee IDs must be positive",
			ErrInvalidInput,
		)
	}

	invitation, err := s.repo.CreateInvitation(
		ctx,
		projectID,
		ownerID,
		invitedUserID,
	)
	if err != nil {
		return nil, fmt.Errorf("create invitation: %w", err)
	}
	if invitation == nil {
		return nil, fmt.Errorf("create invitation: repository returned nil invitation without error")
	}

	return invitation, nil
}

// ListInvitationsByProject returns all invitations for a project owned by
// ownerID.
func (s *Service) ListInvitationsByProject(
	ctx context.Context,
	projectID int64,
	ownerID int64,
) ([]Invitation, error) {
	if projectID <= 0 || ownerID <= 0 {
		return nil, ErrInvalidInput
	}

	invitations, err := s.repo.ListInvitationsByProject(ctx, projectID, ownerID)
	if err != nil {
		return nil, fmt.Errorf("list project invitations: %w", err)
	}

	if invitations == nil {
		invitations = make([]Invitation, 0)
	}

	return invitations, nil
}

func (s *Service) ListInvitationsForUser(
	ctx context.Context,
	userID int64,
) ([]Invitation, error) {
	if userID <= 0 {
		return nil, ErrInvalidInput
	}

	invitations, err := s.repo.ListInvitationsForUser(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list user invitations: %w", err)
	}

	if invitations == nil {
		invitations = make([]Invitation, 0)
	}

	return invitations, nil
}

// RevokeInvitation revokes a pending invitation of a project owned by ownerID.
func (s *Service) RevokeInvitation(
	ctx context.Context,
	invitationID int64,
	projectID int64,
	ownerID int64,
) (*Invitation, error) {
	if invitationID <= 0 || projectID <= 0 || ownerID <= 0 {
		return nil, fmt.Errorf(
			"%w: invitation, project, and owner IDs must be positive",
			ErrInvalidInput,
		)
	}

	invitation, err := s.repo.RevokeInvitation(
		ctx,
		invitationID,
		projectID,
		ownerID,
	)
	if err != nil {
		return nil, fmt.Errorf("revoke invitation: %w", err)
	}
	if invitation == nil {
		return nil, fmt.Errorf("revoke invitation: repository returned nil invitation without error")
	}

	return invitation, nil
}

// AcceptInvitation accepts a pending invitation for the invited user and adds
// the user to the project.
func (s *Service) AcceptInvitation(
	ctx context.Context,
	invitationID int64,
	userID int64,
) (*Invitation, error) {
	if invitationID <= 0 || userID <= 0 {
		return nil, fmt.Errorf(
			"%w: invitation and user IDs must be positive",
			ErrInvalidInput,
		)
	}

	invitation, err := s.repo.AcceptInvitation(ctx, invitationID, userID)
	if err != nil {
		return nil, fmt.Errorf("accept invitation: %w", err)
	}
	if invitation == nil {
		return nil, fmt.Errorf("accept invitation: repository returned nil invitation without error")
	}

	return invitation, nil
}

// DeclineInvitation declines a pending invitation for the invited user.
func (s *Service) DeclineInvitation(
	ctx context.Context,
	invitationID int64,
	userID int64,
) (*Invitation, error) {
	if invitationID <= 0 || userID <= 0 {
		return nil, fmt.Errorf(
			"%w: invitation and user IDs must be positive",
			ErrInvalidInput,
		)
	}

	invitation, err := s.repo.DeclineInvitation(ctx, invitationID, userID)
	if err != nil {
		return nil, fmt.Errorf("decline invitation: %w", err)
	}
	if invitation == nil {
		return nil, fmt.Errorf("decline invitation: repository returned nil invitation without error")
	}

	return invitation, nil
}
