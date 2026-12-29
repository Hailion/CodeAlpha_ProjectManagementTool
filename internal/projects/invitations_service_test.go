package projects

import (
	"context"
	"errors"
	"sort"
	"strings"
	"testing"
	"time"
)

func (m *mockProjectRepository) CreateInvitation(
	_ context.Context,
	projectID int64,
	ownerID int64,
	invitedUserID int64,
) (*Invitation, error) {
	if m.invitationErr != nil {
		return nil, m.invitationErr
	}

	project, exists := m.projects[projectID]
	if !exists || project.OwnerID != ownerID {
		return nil, ErrProjectNotFound
	}

	if invitedUserID == project.OwnerID {
		return nil, ErrCannotInviteSelf
	}

	if m.members[projectID][invitedUserID] {
		return nil, ErrInviteeAlreadyMember
	}

	now := time.Now()

	for _, existing := range m.invitations {
		if existing.ProjectID != projectID ||
			existing.InvitedUserID != invitedUserID ||
			existing.Status != InvitationStatusPending {
			continue
		}

		if existing.ExpiresAt.After(now) {
			return nil, ErrInvitationAlreadyPending
		}

		// Keep expired invitation history as revoked.
		existing.Status = InvitationStatusRevoked
		respondedAt := now
		existing.RespondedAt = &respondedAt
	}

	invitation := &Invitation{
		ID:            m.nextInvitationID,
		ProjectID:     projectID,
		InvitedUserID: invitedUserID,
		InvitedBy:     ownerID,
		Status:        InvitationStatusPending,
		ExpiresAt:     now.Add(invitationTTL),
		CreatedAt:     now,
	}
	m.nextInvitationID++
	m.invitations[invitation.ID] = invitation

	return cloneInvitation(invitation), nil
}

func (m *mockProjectRepository) ListInvitationsByProject(
	_ context.Context,
	projectID int64,
	ownerID int64,
) ([]Invitation, error) {
	if m.invitationErr != nil {
		return nil, m.invitationErr
	}

	project, exists := m.projects[projectID]
	if !exists || project.OwnerID != ownerID {
		return nil, ErrProjectNotFound
	}

	result := make([]Invitation, 0)

	for _, invitation := range m.invitations {
		if invitation.ProjectID != projectID {
			continue
		}

		result = append(result, *cloneInvitation(invitation))
	}

	sortInvitations(result)

	return result, nil
}

func (m *mockProjectRepository) ListInvitationsForUser(
	_ context.Context,
	userID int64,
) ([]Invitation, error) {
	if m.invitationErr != nil {
		return nil, m.invitationErr
	}

	result := make([]Invitation, 0)

	for _, invitation := range m.invitations {
		if invitation.InvitedUserID != userID {
			continue
		}

		result = append(result, *cloneInvitation(invitation))
	}

	sortInvitations(result)

	return result, nil
}

func (m *mockProjectRepository) RevokeInvitation(
	_ context.Context,
	invitationID int64,
	projectID int64,
	ownerID int64,
) (*Invitation, error) {
	if m.invitationErr != nil {
		return nil, m.invitationErr
	}

	project, exists := m.projects[projectID]
	if !exists || project.OwnerID != ownerID {
		return nil, ErrProjectNotFound
	}

	invitation, exists := m.invitations[invitationID]
	if !exists || invitation.ProjectID != projectID {
		return nil, ErrInvitationNotFound
	}

	if invitation.Status != InvitationStatusPending {
		return nil, ErrInvitationNotPending
	}

	now := time.Now()
	invitation.Status = InvitationStatusRevoked
	invitation.RespondedAt = &now

	return cloneInvitation(invitation), nil
}

func (m *mockProjectRepository) AcceptInvitation(
	ctx context.Context,
	invitationID int64,
	userID int64,
) (*Invitation, error) {
	return m.respondToInvitation(ctx, invitationID, userID, true)
}

func (m *mockProjectRepository) DeclineInvitation(
	ctx context.Context,
	invitationID int64,
	userID int64,
) (*Invitation, error) {
	return m.respondToInvitation(ctx, invitationID, userID, false)
}

func (m *mockProjectRepository) respondToInvitation(
	_ context.Context,
	invitationID int64,
	userID int64,
	accept bool,
) (*Invitation, error) {
	if m.invitationErr != nil {
		return nil, m.invitationErr
	}

	invitation, exists := m.invitations[invitationID]
	if !exists || invitation.InvitedUserID != userID {
		return nil, ErrInvitationNotFound
	}

	if invitation.Status != InvitationStatusPending {
		return nil, ErrInvitationNotPending
	}

	now := time.Now()
	if !invitation.ExpiresAt.After(now) {
		return nil, ErrInvitationExpired
	}

	if accept {
		m.addMember(invitation.ProjectID, userID)
		invitation.Status = InvitationStatusAccepted
	} else {
		invitation.Status = InvitationStatusDeclined
	}

	invitation.RespondedAt = &now

	return cloneInvitation(invitation), nil
}

// sortInvitations orders invitations by CreatedAt descending, then ID
// descending. This matches the repository query order.
func sortInvitations(invitations []Invitation) {
	sort.Slice(invitations, func(i, j int) bool {
		if !invitations[i].CreatedAt.Equal(invitations[j].CreatedAt) {
			return invitations[i].CreatedAt.After(invitations[j].CreatedAt)
		}

		return invitations[i].ID > invitations[j].ID
	})
}

func cloneInvitation(invitation *Invitation) *Invitation {
	if invitation == nil {
		return nil
	}

	cloned := *invitation

	if invitation.RespondedAt != nil {
		respondedAt := *invitation.RespondedAt
		cloned.RespondedAt = &respondedAt
	}

	return &cloned
}

func TestServiceCreateInvitation(t *testing.T) {
	repo := newMockProjectRepository()
	service := NewService(repo)

	project, err := service.Create(context.Background(), 1, "Shared", nil)
	if err != nil {
		t.Fatal(err)
	}

	before := time.Now()

	invitation, err := service.CreateInvitation(
		context.Background(),
		project.ID,
		1,
		2,
	)
	if err != nil {
		t.Fatalf("create invitation: %v", err)
	}

	if invitation.ID <= 0 {
		t.Errorf("invitation ID = %d, want positive", invitation.ID)
	}

	if invitation.ProjectID != project.ID ||
		invitation.InvitedUserID != 2 ||
		invitation.InvitedBy != 1 {
		t.Errorf("unexpected invitation identity: %+v", invitation)
	}

	if invitation.Status != InvitationStatusPending {
		t.Errorf("status = %q, want %q", invitation.Status, InvitationStatusPending)
	}

	if invitation.RespondedAt != nil {
		t.Errorf("responded_at = %v, want nil", invitation.RespondedAt)
	}

	wantExpiryMin := before.Add(invitationTTL - time.Minute)
	wantExpiryMax := time.Now().Add(invitationTTL + time.Minute)
	if invitation.ExpiresAt.Before(wantExpiryMin) || invitation.ExpiresAt.After(wantExpiryMax) {
		t.Errorf("expires_at = %v, want about 7 days from now", invitation.ExpiresAt)
	}
}

func TestServiceCreateInvitationValidation(t *testing.T) {
	tests := []struct {
		name          string
		projectID     int64
		ownerID       int64
		invitedUserID int64
	}{
		{name: "invalid project", projectID: 0, ownerID: 1, invitedUserID: 2},
		{name: "invalid owner", projectID: 1, ownerID: -1, invitedUserID: 2},
		{name: "invalid invitee", projectID: 1, ownerID: 1, invitedUserID: 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := NewService(newMockProjectRepository())

			_, err := service.CreateInvitation(
				context.Background(),
				tt.projectID,
				tt.ownerID,
				tt.invitedUserID,
			)

			if !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("expected ErrInvalidInput, got %v", err)
			}
		})
	}
}

func TestServiceCreateInvitationRepositoryOutcomes(t *testing.T) {
	repo := newMockProjectRepository()
	service := NewService(repo)

	project, err := service.Create(context.Background(), 1, "Private", nil)
	if err != nil {
		t.Fatal(err)
	}

	// Non-owner gets project not found.
	if _, err := service.CreateInvitation(context.Background(), project.ID, 2, 3); !errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("non-owner create error = %v, want ErrProjectNotFound", err)
	}

	if _, err := service.CreateInvitation(context.Background(), project.ID, 1, 3); err != nil {
		t.Fatalf("first invitation: %v", err)
	}

	// Duplicate pending invitation keeps its sentinel error.
	if _, err := service.CreateInvitation(context.Background(), project.ID, 1, 3); !errors.Is(err, ErrInvitationAlreadyPending) {
		t.Fatalf("duplicate create error = %v, want ErrInvitationAlreadyPending", err)
	}

	// Ineligible invitee keeps its sentinel error.
	repo.invitationErr = ErrInviteeNotEligible
	if _, err := service.CreateInvitation(context.Background(), project.ID, 1, 4); !errors.Is(err, ErrInviteeNotEligible) {
		t.Fatalf("ineligible invitee error = %v, want ErrInviteeNotEligible", err)
	}

	repo.invitationErr = ErrCannotInviteSelf
	if _, err := service.CreateInvitation(context.Background(), project.ID, 1, 1); !errors.Is(err, ErrCannotInviteSelf) {
		t.Fatalf("self invite error = %v, want ErrCannotInviteSelf", err)
	}

	repositoryError := errors.New("database unavailable")
	repo.invitationErr = repositoryError
	if _, err := service.CreateInvitation(context.Background(), project.ID, 1, 5); !errors.Is(err, repositoryError) {
		t.Fatalf("expected repository error, got %v", err)
	}
}

func TestServiceListInvitationsByProject(t *testing.T) {
	repo := newMockProjectRepository()
	service := NewService(repo)

	project, err := service.Create(context.Background(), 1, "Shared", nil)
	if err != nil {
		t.Fatal(err)
	}

	empty, err := service.ListInvitationsByProject(context.Background(), project.ID, 1)
	if err != nil {
		t.Fatalf("list empty invitations: %v", err)
	}
	if empty == nil || len(empty) != 0 {
		t.Fatalf("empty project invitations = %v, want empty non-nil slice", empty)
	}

	first, err := service.CreateInvitation(context.Background(), project.ID, 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.CreateInvitation(context.Background(), project.ID, 1, 3); err != nil {
		t.Fatal(err)
	}

	got, err := service.ListInvitationsByProject(context.Background(), project.ID, 1)
	if err != nil {
		t.Fatalf("list project invitations: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("project invitation count = %d, want 2", len(got))
	}

	found := false
	for _, invitation := range got {
		if invitation.ID == first.ID {
			found = true
			if invitation.Status != InvitationStatusPending {
				t.Errorf("status = %q, want %q", invitation.Status, InvitationStatusPending)
			}
		}
	}
	if !found {
		t.Errorf("first invitation %d not in project list", first.ID)
	}

	// Non-owner gets project not found.
	if _, err := service.ListInvitationsByProject(context.Background(), project.ID, 2); !errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("non-owner list error = %v, want ErrProjectNotFound", err)
	}

	// Invalid IDs are rejected before the repository call.
	if _, err := service.ListInvitationsByProject(context.Background(), 0, 1); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("invalid project ID error = %v, want ErrInvalidInput", err)
	}
	if _, err := service.ListInvitationsByProject(context.Background(), project.ID, 0); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("invalid owner ID error = %v, want ErrInvalidInput", err)
	}

	repositoryError := errors.New("database unavailable")
	repo.invitationErr = repositoryError
	if _, err := service.ListInvitationsByProject(context.Background(), project.ID, 1); !errors.Is(err, repositoryError) {
		t.Fatalf("expected repository error, got %v", err)
	}
}

func TestServiceListInvitationsForUser(t *testing.T) {
	repo := newMockProjectRepository()
	service := NewService(repo)

	project, err := service.Create(context.Background(), 1, "Shared", nil)
	if err != nil {
		t.Fatal(err)
	}

	invitation, err := service.CreateInvitation(context.Background(), project.ID, 1, 2)
	if err != nil {
		t.Fatal(err)
	}

	got, err := service.ListInvitationsForUser(context.Background(), 2)
	if err != nil {
		t.Fatalf("list received invitations: %v", err)
	}
	if len(got) != 1 || got[0].ID != invitation.ID {
		t.Fatalf("received invitations = %+v, want invitation %d", got, invitation.ID)
	}

	other, err := service.ListInvitationsForUser(context.Background(), 99)
	if err != nil {
		t.Fatalf("list other user invitations: %v", err)
	}
	if other == nil || len(other) != 0 {
		t.Fatalf("other user invitations = %v, want empty non-nil slice", other)
	}

	if _, err := service.ListInvitationsForUser(context.Background(), 0); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("invalid user ID error = %v, want ErrInvalidInput", err)
	}

	repositoryError := errors.New("database unavailable")
	repo.invitationErr = repositoryError
	if _, err := service.ListInvitationsForUser(context.Background(), 2); !errors.Is(err, repositoryError) {
		t.Fatalf("expected repository error, got %v", err)
	}
}

func TestServiceRevokeInvitation(t *testing.T) {
	repo := newMockProjectRepository()
	service := NewService(repo)

	project, err := service.Create(context.Background(), 1, "Shared", nil)
	if err != nil {
		t.Fatal(err)
	}

	invitation, err := service.CreateInvitation(context.Background(), project.ID, 1, 2)
	if err != nil {
		t.Fatal(err)
	}

	// Non-owner gets project not found.
	if _, err := service.RevokeInvitation(context.Background(), invitation.ID, project.ID, 2); !errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("non-owner revoke error = %v, want ErrProjectNotFound", err)
	}

	// Missing invitation keeps not found.
	if _, err := service.RevokeInvitation(context.Background(), 999, project.ID, 1); !errors.Is(err, ErrInvitationNotFound) {
		t.Fatalf("missing invitation error = %v, want ErrInvitationNotFound", err)
	}

	revoked, err := service.RevokeInvitation(context.Background(), invitation.ID, project.ID, 1)
	if err != nil {
		t.Fatalf("revoke invitation: %v", err)
	}
	if revoked.Status != InvitationStatusRevoked {
		t.Errorf("status = %q, want %q", revoked.Status, InvitationStatusRevoked)
	}
	if revoked.RespondedAt == nil {
		t.Error("responded_at is nil, want a timestamp")
	}

	// A revoked invitation cannot be revoked twice.
	if _, err := service.RevokeInvitation(context.Background(), invitation.ID, project.ID, 1); !errors.Is(err, ErrInvitationNotPending) {
		t.Fatalf("second revoke error = %v, want ErrInvitationNotPending", err)
	}

	tests := []struct {
		name         string
		invitationID int64
		projectID    int64
		ownerID      int64
	}{
		{name: "invalid invitation", invitationID: 0, projectID: project.ID, ownerID: 1},
		{name: "invalid project", invitationID: invitation.ID, projectID: 0, ownerID: 1},
		{name: "invalid owner", invitationID: invitation.ID, projectID: project.ID, ownerID: 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := service.RevokeInvitation(
				context.Background(),
				tt.invitationID,
				tt.projectID,
				tt.ownerID,
			)
			if !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("expected ErrInvalidInput, got %v", err)
			}
		})
	}

	repositoryError := errors.New("database unavailable")
	repo.invitationErr = repositoryError
	if _, err := service.RevokeInvitation(context.Background(), invitation.ID, project.ID, 1); !errors.Is(err, repositoryError) {
		t.Fatalf("expected repository error, got %v", err)
	}
}

func TestServiceAcceptInvitation(t *testing.T) {
	repo := newMockProjectRepository()
	service := NewService(repo)

	project, err := service.Create(context.Background(), 1, "Shared", nil)
	if err != nil {
		t.Fatal(err)
	}

	invitation, err := service.CreateInvitation(context.Background(), project.ID, 1, 2)
	if err != nil {
		t.Fatal(err)
	}

	// Another user cannot accept.
	if _, err := service.AcceptInvitation(context.Background(), invitation.ID, 3); !errors.Is(err, ErrInvitationNotFound) {
		t.Fatalf("other user accept error = %v, want ErrInvitationNotFound", err)
	}

	accepted, err := service.AcceptInvitation(context.Background(), invitation.ID, 2)
	if err != nil {
		t.Fatalf("accept invitation: %v", err)
	}
	if accepted.Status != InvitationStatusAccepted {
		t.Errorf("status = %q, want %q", accepted.Status, InvitationStatusAccepted)
	}
	if accepted.RespondedAt == nil {
		t.Error("responded_at is nil, want a timestamp")
	}

	got, err := service.GetByID(context.Background(), project.ID, 2)
	if err != nil {
		t.Fatalf("get project as accepted member: %v", err)
	}
	if got.Role != RoleMember || got.MemberCount != 2 {
		t.Errorf("project after accept = role %q count %d, want member 2",
			got.Role, got.MemberCount)
	}

	// Duplicate acceptance is rejected.
	if _, err := service.AcceptInvitation(context.Background(), invitation.ID, 2); !errors.Is(err, ErrInvitationNotPending) {
		t.Fatalf("duplicate accept error = %v, want ErrInvitationNotPending", err)
	}

	if _, err := service.AcceptInvitation(context.Background(), 0, 2); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("invalid invitation ID error = %v, want ErrInvalidInput", err)
	}
	if _, err := service.AcceptInvitation(context.Background(), invitation.ID, 0); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("invalid user ID error = %v, want ErrInvalidInput", err)
	}

	repositoryError := errors.New("database unavailable")
	repo.invitationErr = repositoryError
	if _, err := service.AcceptInvitation(context.Background(), invitation.ID, 2); !errors.Is(err, repositoryError) {
		t.Fatalf("expected repository error, got %v", err)
	}
}

func TestServiceDeclineInvitation(t *testing.T) {
	repo := newMockProjectRepository()
	service := NewService(repo)

	project, err := service.Create(context.Background(), 1, "Shared", nil)
	if err != nil {
		t.Fatal(err)
	}

	invitation, err := service.CreateInvitation(context.Background(), project.ID, 1, 2)
	if err != nil {
		t.Fatal(err)
	}

	// Another user cannot decline.
	if _, err := service.DeclineInvitation(context.Background(), invitation.ID, 3); !errors.Is(err, ErrInvitationNotFound) {
		t.Fatalf("other user decline error = %v, want ErrInvitationNotFound", err)
	}

	declined, err := service.DeclineInvitation(context.Background(), invitation.ID, 2)
	if err != nil {
		t.Fatalf("decline invitation: %v", err)
	}
	if declined.Status != InvitationStatusDeclined {
		t.Errorf("status = %q, want %q", declined.Status, InvitationStatusDeclined)
	}
	if declined.RespondedAt == nil {
		t.Error("responded_at is nil, want a timestamp")
	}

	// The declined user is not a member.
	if _, err := service.GetByID(context.Background(), project.ID, 2); !errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("declined user get error = %v, want ErrProjectNotFound", err)
	}

	// Duplicate decline is rejected.
	if _, err := service.DeclineInvitation(context.Background(), invitation.ID, 2); !errors.Is(err, ErrInvitationNotPending) {
		t.Fatalf("duplicate decline error = %v, want ErrInvitationNotPending", err)
	}

	if _, err := service.DeclineInvitation(context.Background(), 0, 2); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("invalid invitation ID error = %v, want ErrInvalidInput", err)
	}
	if _, err := service.DeclineInvitation(context.Background(), invitation.ID, 0); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("invalid user ID error = %v, want ErrInvalidInput", err)
	}

	repositoryError := errors.New("database unavailable")
	repo.invitationErr = repositoryError
	if _, err := service.DeclineInvitation(context.Background(), invitation.ID, 2); !errors.Is(err, repositoryError) {
		t.Fatalf("expected repository error, got %v", err)
	}
}

// nilInvitationRepository returns (nil, nil) from the invitation methods. It
// checks the service nil-result guards.
type nilInvitationRepository struct {
	ProjectRepository
}

func (nilInvitationRepository) CreateInvitation(
	context.Context,
	int64,
	int64,
	int64,
) (*Invitation, error) {
	return nil, nil
}

func (nilInvitationRepository) RevokeInvitation(
	context.Context,
	int64,
	int64,
	int64,
) (*Invitation, error) {
	return nil, nil
}

func (nilInvitationRepository) AcceptInvitation(
	context.Context,
	int64,
	int64,
) (*Invitation, error) {
	return nil, nil
}

func (nilInvitationRepository) DeclineInvitation(
	context.Context,
	int64,
	int64,
) (*Invitation, error) {
	return nil, nil
}

func TestServiceInvitationNilResultGuard(t *testing.T) {
	service := NewService(nilInvitationRepository{})

	tests := []struct {
		name string
		call func() error
	}{
		{
			name: "create",
			call: func() error {
				_, err := service.CreateInvitation(context.Background(), 1, 1, 2)
				return err
			},
		},
		{
			name: "revoke",
			call: func() error {
				_, err := service.RevokeInvitation(context.Background(), 1, 1, 1)
				return err
			},
		},
		{
			name: "accept",
			call: func() error {
				_, err := service.AcceptInvitation(context.Background(), 1, 1)
				return err
			},
		},
		{
			name: "decline",
			call: func() error {
				_, err := service.DeclineInvitation(context.Background(), 1, 1)
				return err
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.call()
			if err == nil {
				t.Fatal("expected an error for nil invitation result, got nil")
			}
			if !strings.Contains(err.Error(), "nil invitation") {
				t.Fatalf("error = %v, want a nil invitation message", err)
			}
		})
	}
}

func TestServiceInvitationSentinelPropagation(t *testing.T) {
	repo := newMockProjectRepository()
	service := NewService(repo)

	project, err := service.Create(context.Background(), 1, "Shared", nil)
	if err != nil {
		t.Fatal(err)
	}

	repo.invitationErr = ErrInvitationExpired
	if _, err := service.AcceptInvitation(context.Background(), 1, 2); !errors.Is(err, ErrInvitationExpired) {
		t.Fatalf("accept error = %v, want ErrInvitationExpired", err)
	}
	if _, err := service.DeclineInvitation(context.Background(), 1, 2); !errors.Is(err, ErrInvitationExpired) {
		t.Fatalf("decline error = %v, want ErrInvitationExpired", err)
	}

	repo.invitationErr = ErrInviteeAlreadyMember
	if _, err := service.CreateInvitation(context.Background(), project.ID, 1, 2); !errors.Is(err, ErrInviteeAlreadyMember) {
		t.Fatalf("create error = %v, want ErrInviteeAlreadyMember", err)
	}
}

func TestServiceInvitationMockFidelity(t *testing.T) {
	repo := newMockProjectRepository()
	service := NewService(repo)

	project, err := service.Create(context.Background(), 1, "Shared", nil)
	if err != nil {
		t.Fatal(err)
	}

	// Self-invitation is rejected.
	if _, err := service.CreateInvitation(context.Background(), project.ID, 1, 1); !errors.Is(err, ErrCannotInviteSelf) {
		t.Fatalf("self invite error = %v, want ErrCannotInviteSelf", err)
	}

	// An expired pending invitation becomes revoked history, then a new
	// pending invitation is created.
	expired, err := service.CreateInvitation(context.Background(), project.ID, 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	repo.invitations[expired.ID].ExpiresAt = time.Now().Add(-time.Minute)

	fresh, err := service.CreateInvitation(context.Background(), project.ID, 1, 2)
	if err != nil {
		t.Fatalf("re-invite after expiry: %v", err)
	}
	if fresh.ID == expired.ID {
		t.Fatalf("new invitation ID = %d, want a new ID", fresh.ID)
	}

	old := repo.invitations[expired.ID]
	if old.Status != InvitationStatusRevoked {
		t.Errorf("old invitation status = %q, want %q", old.Status, InvitationStatusRevoked)
	}
	if old.RespondedAt == nil {
		t.Error("old invitation responded_at is nil, want a timestamp")
	}

	// An expired pending invitation cannot be accepted or declined.
	repo.invitations[fresh.ID].ExpiresAt = time.Now().Add(-time.Minute)
	if _, err := service.AcceptInvitation(context.Background(), fresh.ID, 2); !errors.Is(err, ErrInvitationExpired) {
		t.Fatalf("expired accept error = %v, want ErrInvitationExpired", err)
	}
	if _, err := service.DeclineInvitation(context.Background(), fresh.ID, 2); !errors.Is(err, ErrInvitationExpired) {
		t.Fatalf("expired decline error = %v, want ErrInvitationExpired", err)
	}

	// An existing member cannot be invited.
	active, err := service.CreateInvitation(context.Background(), project.ID, 1, 3)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.AcceptInvitation(context.Background(), active.ID, 3); err != nil {
		t.Fatal(err)
	}
	if _, err := service.CreateInvitation(context.Background(), project.ID, 1, 3); !errors.Is(err, ErrInviteeAlreadyMember) {
		t.Fatalf("member invite error = %v, want ErrInviteeAlreadyMember", err)
	}
}

func TestServiceInvitationMockListOrder(t *testing.T) {
	repo := newMockProjectRepository()
	service := NewService(repo)

	project, err := service.Create(context.Background(), 1, "Shared", nil)
	if err != nil {
		t.Fatal(err)
	}

	base := time.Now()
	older := base.Add(-time.Hour)

	repo.invitations[1] = &Invitation{
		ID: 1, ProjectID: project.ID, InvitedUserID: 2,
		InvitedBy: 1, Status: InvitationStatusPending,
		CreatedAt: older, ExpiresAt: base.Add(invitationTTL),
	}
	repo.invitations[2] = &Invitation{
		ID: 2, ProjectID: project.ID, InvitedUserID: 2,
		InvitedBy: 1, Status: InvitationStatusDeclined,
		CreatedAt: base, ExpiresAt: base.Add(invitationTTL),
	}
	repo.invitations[3] = &Invitation{
		ID: 3, ProjectID: project.ID, InvitedUserID: 3,
		InvitedBy: 1, Status: InvitationStatusPending,
		CreatedAt: base, ExpiresAt: base.Add(invitationTTL),
	}
	repo.nextInvitationID = 4

	byProject, err := service.ListInvitationsByProject(context.Background(), project.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(byProject) != 3 {
		t.Fatalf("project invitation count = %d, want 3", len(byProject))
	}
	wantProjectOrder := []int64{3, 2, 1}
	for i, wantID := range wantProjectOrder {
		if byProject[i].ID != wantID {
			t.Errorf("project list index %d = ID %d, want %d", i, byProject[i].ID, wantID)
		}
	}

	forUser, err := service.ListInvitationsForUser(context.Background(), 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(forUser) != 2 {
		t.Fatalf("user invitation count = %d, want 2", len(forUser))
	}
	if forUser[0].ID != 2 || forUser[1].ID != 1 {
		t.Errorf("user list IDs = %d, %d, want 2, 1", forUser[0].ID, forUser[1].ID)
	}
}
