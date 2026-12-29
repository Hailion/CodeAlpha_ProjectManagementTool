package projects

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func createProjectTestVerifiedUser(t *testing.T, pool *pgxpool.Pool) int64 {
	t.Helper()

	userID := createProjectTestUser(t, pool)

	_, err := pool.Exec(
		context.Background(),
		`UPDATE users SET email_verified_at = NOW() WHERE id = $1`,
		userID,
	)
	if err != nil {
		t.Fatalf("verify project test user: %v", err)
	}

	return userID
}

func createInvitationTestProject(
	t *testing.T,
	repo *Repository,
	ownerID int64,
) *Project {
	t.Helper()

	project := &Project{OwnerID: ownerID, Name: "Invitation Test Project"}
	if err := repo.Create(context.Background(), project); err != nil {
		t.Fatalf("create project: %v", err)
	}

	return project
}

func expireProjectTestInvitation(
	t *testing.T,
	pool *pgxpool.Pool,
	invitationID int64,
) {
	t.Helper()

	_, err := pool.Exec(
		context.Background(),
		`
			UPDATE project_invitations
			SET created_at = NOW() - INTERVAL '8 days',
			    expires_at = NOW() - INTERVAL '1 day'
			WHERE id = $1
		`,
		invitationID,
	)
	if err != nil {
		t.Fatalf("expire project test invitation: %v", err)
	}
}

func countProjectTestInvitations(
	t *testing.T,
	pool *pgxpool.Pool,
	query string,
	args ...any,
) int {
	t.Helper()

	var count int
	if err := pool.QueryRow(context.Background(), query, args...).Scan(&count); err != nil {
		t.Fatalf("count project test invitations: %v", err)
	}

	return count
}

func TestInvitationRepositoryCreateAuthorizationAndEligibility(t *testing.T) {
	pool := newProjectIntegrationPool(t)
	repo := NewRepository(pool)

	ctx := context.Background()
	ownerID := createProjectTestVerifiedUser(t, pool)
	memberID := createProjectTestVerifiedUser(t, pool)
	inviteeID := createProjectTestVerifiedUser(t, pool)
	unrelatedID := createProjectTestVerifiedUser(t, pool)
	unverifiedID := createProjectTestUser(t, pool)

	project := createInvitationTestProject(t, repo, ownerID)
	addProjectTestMember(t, pool, project.ID, memberID)

	// Owner invites a verified user.
	before := time.Now()
	invitation, err := repo.CreateInvitation(ctx, project.ID, ownerID, inviteeID)
	if err != nil {
		t.Fatalf("owner create invitation: %v", err)
	}
	after := time.Now()

	if invitation.ID <= 0 {
		t.Fatalf("expected positive invitation ID, got %d", invitation.ID)
	}
	if invitation.ProjectID != project.ID ||
		invitation.InvitedUserID != inviteeID ||
		invitation.InvitedBy != ownerID {
		t.Errorf("unexpected invitation identity: %+v", invitation)
	}
	if invitation.Status != InvitationStatusPending {
		t.Errorf("status = %q, want %q", invitation.Status, InvitationStatusPending)
	}
	if invitation.RespondedAt != nil {
		t.Errorf("responded_at = %v, want nil", invitation.RespondedAt)
	}

	wantExpiryMin := before.Add(invitationTTL - time.Minute)
	wantExpiryMax := after.Add(invitationTTL + time.Minute)
	if invitation.ExpiresAt.Before(wantExpiryMin) || invitation.ExpiresAt.After(wantExpiryMax) {
		t.Errorf("expires_at = %v, want about 7 days from now", invitation.ExpiresAt)
	}

	// Non-owners cannot invite: a member and an unrelated user.
	for name, callerID := range map[string]int64{
		"member":    memberID,
		"unrelated": unrelatedID,
	} {
		_, err := repo.CreateInvitation(ctx, project.ID, callerID, inviteeID)
		if !errors.Is(err, ErrProjectNotFound) {
			t.Errorf("%s create invitation error = %v, want ErrProjectNotFound", name, err)
		}
	}

	// Missing project is reported the same way.
	if _, err := repo.CreateInvitation(ctx, 999999, ownerID, inviteeID); !errors.Is(err, ErrProjectNotFound) {
		t.Errorf("missing project error = %v, want ErrProjectNotFound", err)
	}

	// Owner cannot invite themselves.
	if _, err := repo.CreateInvitation(ctx, project.ID, ownerID, ownerID); !errors.Is(err, ErrCannotInviteSelf) {
		t.Errorf("self invitation error = %v, want ErrCannotInviteSelf", err)
	}

	// Unverified and nonexistent invitees are rejected.
	if _, err := repo.CreateInvitation(ctx, project.ID, ownerID, unverifiedID); !errors.Is(err, ErrInviteeNotEligible) {
		t.Errorf("unverified invitee error = %v, want ErrInviteeNotEligible", err)
	}
	if _, err := repo.CreateInvitation(ctx, project.ID, ownerID, 999999); !errors.Is(err, ErrInviteeNotEligible) {
		t.Errorf("nonexistent invitee error = %v, want ErrInviteeNotEligible", err)
	}

	// Existing members cannot be invited.
	if _, err := repo.CreateInvitation(ctx, project.ID, ownerID, memberID); !errors.Is(err, ErrInviteeAlreadyMember) {
		t.Errorf("member invitation error = %v, want ErrInviteeAlreadyMember", err)
	}

	// No extra invitations were created by the rejected attempts.
	count := countProjectTestInvitations(
		t,
		pool,
		`SELECT COUNT(*) FROM project_invitations WHERE project_id = $1`,
		project.ID,
	)
	if count != 1 {
		t.Errorf("invitation count = %d, want 1", count)
	}
}

func TestInvitationRepositoryDuplicateAndExpiredReplacement(t *testing.T) {
	pool := newProjectIntegrationPool(t)
	repo := NewRepository(pool)

	ctx := context.Background()
	ownerID := createProjectTestVerifiedUser(t, pool)
	inviteeID := createProjectTestVerifiedUser(t, pool)

	project := createInvitationTestProject(t, repo, ownerID)

	first, err := repo.CreateInvitation(ctx, project.ID, ownerID, inviteeID)
	if err != nil {
		t.Fatalf("first invitation: %v", err)
	}

	// Duplicate pending invitation is rejected.
	if _, err := repo.CreateInvitation(ctx, project.ID, ownerID, inviteeID); !errors.Is(err, ErrInvitationAlreadyPending) {
		t.Fatalf("duplicate invitation error = %v, want ErrInvitationAlreadyPending", err)
	}

	// Expire the first invitation and invite again.
	expireProjectTestInvitation(t, pool, first.ID)

	second, err := repo.CreateInvitation(ctx, project.ID, ownerID, inviteeID)
	if err != nil {
		t.Fatalf("re-invitation after expiry: %v", err)
	}
	if second.ID == first.ID {
		t.Errorf("re-invitation reused old invitation ID %d", first.ID)
	}
	if second.Status != InvitationStatusPending {
		t.Errorf("new invitation status = %q, want %q", second.Status, InvitationStatusPending)
	}
	if !second.ExpiresAt.After(time.Now()) {
		t.Errorf("new invitation expires_at = %v, want after now", second.ExpiresAt)
	}

	// The old row is kept as history and marked revoked.
	var oldStatus string
	var oldRespondedAt *time.Time
	err = pool.QueryRow(ctx, `
		SELECT status, responded_at
		FROM project_invitations
		WHERE id = $1
	`, first.ID).Scan(&oldStatus, &oldRespondedAt)
	if err != nil {
		t.Fatalf("read old invitation: %v", err)
	}
	if oldStatus != InvitationStatusRevoked {
		t.Errorf("old invitation status = %q, want %q", oldStatus, InvitationStatusRevoked)
	}
	if oldRespondedAt == nil {
		t.Error("old invitation responded_at is nil, want a timestamp")
	}

	total := countProjectTestInvitations(
		t,
		pool,
		`SELECT COUNT(*) FROM project_invitations WHERE project_id = $1 AND invited_user_id = $2`,
		project.ID,
		inviteeID,
	)
	pending := countProjectTestInvitations(
		t,
		pool,
		`SELECT COUNT(*) FROM project_invitations
		 WHERE project_id = $1 AND invited_user_id = $2 AND status = 'pending'`,
		project.ID,
		inviteeID,
	)
	if total != 2 || pending != 1 {
		t.Errorf("invitation rows = %d total, %d pending; want 2 and 1", total, pending)
	}
}

func TestInvitationRepositoryListByProject(t *testing.T) {
	pool := newProjectIntegrationPool(t)
	repo := NewRepository(pool)

	ctx := context.Background()
	ownerID := createProjectTestVerifiedUser(t, pool)
	memberID := createProjectTestVerifiedUser(t, pool)
	unrelatedID := createProjectTestVerifiedUser(t, pool)
	inviteeOneID := createProjectTestVerifiedUser(t, pool)
	inviteeTwoID := createProjectTestVerifiedUser(t, pool)

	project := createInvitationTestProject(t, repo, ownerID)
	otherProject := createInvitationTestProject(t, repo, ownerID)
	addProjectTestMember(t, pool, project.ID, memberID)

	first, err := repo.CreateInvitation(ctx, project.ID, ownerID, inviteeOneID)
	if err != nil {
		t.Fatalf("create first invitation: %v", err)
	}
	second, err := repo.CreateInvitation(ctx, project.ID, ownerID, inviteeTwoID)
	if err != nil {
		t.Fatalf("create second invitation: %v", err)
	}
	if _, err := repo.CreateInvitation(ctx, otherProject.ID, ownerID, inviteeTwoID); err != nil {
		t.Fatalf("create other project invitation: %v", err)
	}

	// Decline the first invitation so the list shows more than one status.
	if _, err := repo.DeclineInvitation(ctx, first.ID, inviteeOneID); err != nil {
		t.Fatalf("decline first invitation: %v", err)
	}

	got, err := repo.ListInvitationsByProject(ctx, project.ID, ownerID)
	if err != nil {
		t.Fatalf("owner list project invitations: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("project invitation count = %d, want 2", len(got))
	}

	byID := make(map[int64]Invitation, len(got))
	for _, invitation := range got {
		byID[invitation.ID] = invitation
	}
	if got := byID[first.ID]; got.Status != InvitationStatusDeclined || got.RespondedAt == nil {
		t.Errorf("declined invitation = %+v, want declined with responded_at", got)
	}
	if got := byID[second.ID]; got.Status != InvitationStatusPending {
		t.Errorf("pending invitation = %+v, want pending", got)
	}

	// An existing project with no invitations returns an empty non-nil slice.
	emptyProject := createInvitationTestProject(t, repo, ownerID)
	empty, err := repo.ListInvitationsByProject(ctx, emptyProject.ID, ownerID)
	if err != nil {
		t.Fatalf("owner list empty project invitations: %v", err)
	}
	if empty == nil || len(empty) != 0 {
		t.Errorf("empty project invitations = %v, want empty non-nil slice", empty)
	}

	// Non-owners and missing projects get ErrProjectNotFound.
	if _, err := repo.ListInvitationsByProject(ctx, project.ID, memberID); !errors.Is(err, ErrProjectNotFound) {
		t.Errorf("member list error = %v, want ErrProjectNotFound", err)
	}
	if _, err := repo.ListInvitationsByProject(ctx, project.ID, unrelatedID); !errors.Is(err, ErrProjectNotFound) {
		t.Errorf("unrelated list error = %v, want ErrProjectNotFound", err)
	}
	if _, err := repo.ListInvitationsByProject(ctx, 999999, ownerID); !errors.Is(err, ErrProjectNotFound) {
		t.Errorf("missing project list error = %v, want ErrProjectNotFound", err)
	}
}

func TestInvitationRepositoryListForUser(t *testing.T) {
	pool := newProjectIntegrationPool(t)
	repo := NewRepository(pool)

	ctx := context.Background()
	ownerID := createProjectTestVerifiedUser(t, pool)
	inviteeID := createProjectTestVerifiedUser(t, pool)
	otherUserID := createProjectTestVerifiedUser(t, pool)

	projectOne := createInvitationTestProject(t, repo, ownerID)
	projectTwo := createInvitationTestProject(t, repo, ownerID)

	if _, err := repo.CreateInvitation(ctx, projectOne.ID, ownerID, inviteeID); err != nil {
		t.Fatalf("create first invitation: %v", err)
	}
	if _, err := repo.CreateInvitation(ctx, projectTwo.ID, ownerID, inviteeID); err != nil {
		t.Fatalf("create second invitation: %v", err)
	}

	got, err := repo.ListInvitationsForUser(ctx, inviteeID)
	if err != nil {
		t.Fatalf("list received invitations: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("received invitation count = %d, want 2", len(got))
	}
	for _, invitation := range got {
		if invitation.InvitedUserID != inviteeID {
			t.Errorf("received invitation for user %d, want %d", invitation.InvitedUserID, inviteeID)
		}
	}

	other, err := repo.ListInvitationsForUser(ctx, otherUserID)
	if err != nil {
		t.Fatalf("list other user invitations: %v", err)
	}
	if other == nil || len(other) != 0 {
		t.Errorf("other user invitations = %v, want empty non-nil slice", other)
	}
}

func TestInvitationRepositoryAccept(t *testing.T) {
	pool := newProjectIntegrationPool(t)
	repo := NewRepository(pool)

	ctx := context.Background()
	ownerID := createProjectTestVerifiedUser(t, pool)
	inviteeID := createProjectTestVerifiedUser(t, pool)
	otherUserID := createProjectTestVerifiedUser(t, pool)

	project := createInvitationTestProject(t, repo, ownerID)

	invitation, err := repo.CreateInvitation(ctx, project.ID, ownerID, inviteeID)
	if err != nil {
		t.Fatalf("create invitation: %v", err)
	}

	// Another user cannot accept and cannot see the invitation.
	if _, err := repo.AcceptInvitation(ctx, invitation.ID, otherUserID); !errors.Is(err, ErrInvitationNotFound) {
		t.Fatalf("other user accept error = %v, want ErrInvitationNotFound", err)
	}

	memberCount := countProjectTestInvitations(
		t,
		pool,
		`SELECT COUNT(*) FROM project_members WHERE project_id = $1 AND user_id = $2`,
		project.ID,
		inviteeID,
	)
	if memberCount != 0 {
		t.Fatalf("membership created by other user accept: count %d", memberCount)
	}

	// The invited user accepts.
	accepted, err := repo.AcceptInvitation(ctx, invitation.ID, inviteeID)
	if err != nil {
		t.Fatalf("accept invitation: %v", err)
	}
	if accepted.Status != InvitationStatusAccepted {
		t.Errorf("status = %q, want %q", accepted.Status, InvitationStatusAccepted)
	}
	if accepted.RespondedAt == nil {
		t.Error("responded_at is nil, want a timestamp")
	}

	gotProject, err := repo.GetByIDForUser(ctx, project.ID, inviteeID)
	if err != nil {
		t.Fatalf("member get project after accept: %v", err)
	}
	if gotProject.Role != RoleMember || gotProject.MemberCount != 2 {
		t.Errorf("project after accept = role %q count %d, want member 2",
			gotProject.Role, gotProject.MemberCount)
	}

	// Duplicate acceptance is rejected and does not create a second membership.
	if _, err := repo.AcceptInvitation(ctx, invitation.ID, inviteeID); !errors.Is(err, ErrInvitationNotPending) {
		t.Fatalf("duplicate accept error = %v, want ErrInvitationNotPending", err)
	}

	memberCount = countProjectTestInvitations(
		t,
		pool,
		`SELECT COUNT(*) FROM project_members WHERE project_id = $1 AND user_id = $2`,
		project.ID,
		inviteeID,
	)
	if memberCount != 1 {
		t.Errorf("membership count after duplicate accept = %d, want 1", memberCount)
	}

	// Accepted invitation cannot be revoked or declined.
	if _, err := repo.RevokeInvitation(ctx, invitation.ID, project.ID, ownerID); !errors.Is(err, ErrInvitationNotPending) {
		t.Errorf("revoke accepted invitation error = %v, want ErrInvitationNotPending", err)
	}
	if _, err := repo.DeclineInvitation(ctx, invitation.ID, inviteeID); !errors.Is(err, ErrInvitationNotPending) {
		t.Errorf("decline accepted invitation error = %v, want ErrInvitationNotPending", err)
	}
}

func TestInvitationRepositoryDecline(t *testing.T) {
	pool := newProjectIntegrationPool(t)
	repo := NewRepository(pool)

	ctx := context.Background()
	ownerID := createProjectTestVerifiedUser(t, pool)
	inviteeID := createProjectTestVerifiedUser(t, pool)
	otherUserID := createProjectTestVerifiedUser(t, pool)

	project := createInvitationTestProject(t, repo, ownerID)

	invitation, err := repo.CreateInvitation(ctx, project.ID, ownerID, inviteeID)
	if err != nil {
		t.Fatalf("create invitation: %v", err)
	}

	if _, err := repo.DeclineInvitation(ctx, invitation.ID, otherUserID); !errors.Is(err, ErrInvitationNotFound) {
		t.Fatalf("other user decline error = %v, want ErrInvitationNotFound", err)
	}

	declined, err := repo.DeclineInvitation(ctx, invitation.ID, inviteeID)
	if err != nil {
		t.Fatalf("decline invitation: %v", err)
	}
	if declined.Status != InvitationStatusDeclined {
		t.Errorf("status = %q, want %q", declined.Status, InvitationStatusDeclined)
	}
	if declined.RespondedAt == nil {
		t.Error("responded_at is nil, want a timestamp")
	}

	memberCount := countProjectTestInvitations(
		t,
		pool,
		`SELECT COUNT(*) FROM project_members WHERE project_id = $1 AND user_id = $2`,
		project.ID,
		inviteeID,
	)
	if memberCount != 0 {
		t.Errorf("membership count after decline = %d, want 0", memberCount)
	}

	if _, err := repo.DeclineInvitation(ctx, invitation.ID, inviteeID); !errors.Is(err, ErrInvitationNotPending) {
		t.Errorf("duplicate decline error = %v, want ErrInvitationNotPending", err)
	}
	if _, err := repo.AcceptInvitation(ctx, invitation.ID, inviteeID); !errors.Is(err, ErrInvitationNotPending) {
		t.Errorf("accept declined invitation error = %v, want ErrInvitationNotPending", err)
	}
	if _, err := repo.RevokeInvitation(ctx, invitation.ID, project.ID, ownerID); !errors.Is(err, ErrInvitationNotPending) {
		t.Errorf("revoke declined invitation error = %v, want ErrInvitationNotPending", err)
	}
}

func TestInvitationRepositoryExpiredCannotBeAcceptedOrDeclined(t *testing.T) {
	pool := newProjectIntegrationPool(t)
	repo := NewRepository(pool)

	ctx := context.Background()
	ownerID := createProjectTestVerifiedUser(t, pool)
	inviteeOneID := createProjectTestVerifiedUser(t, pool)
	inviteeTwoID := createProjectTestVerifiedUser(t, pool)

	project := createInvitationTestProject(t, repo, ownerID)

	first, err := repo.CreateInvitation(ctx, project.ID, ownerID, inviteeOneID)
	if err != nil {
		t.Fatalf("create first invitation: %v", err)
	}
	second, err := repo.CreateInvitation(ctx, project.ID, ownerID, inviteeTwoID)
	if err != nil {
		t.Fatalf("create second invitation: %v", err)
	}

	expireProjectTestInvitation(t, pool, first.ID)
	expireProjectTestInvitation(t, pool, second.ID)

	if _, err := repo.AcceptInvitation(ctx, first.ID, inviteeOneID); !errors.Is(err, ErrInvitationExpired) {
		t.Errorf("expired accept error = %v, want ErrInvitationExpired", err)
	}
	if _, err := repo.DeclineInvitation(ctx, second.ID, inviteeTwoID); !errors.Is(err, ErrInvitationExpired) {
		t.Errorf("expired decline error = %v, want ErrInvitationExpired", err)
	}

	// The expired rows stay pending with no response timestamp.
	for id, inviteeID := range map[int64]int64{first.ID: inviteeOneID, second.ID: inviteeTwoID} {
		var status string
		var respondedAt *time.Time
		err := pool.QueryRow(ctx, `
			SELECT status, responded_at
			FROM project_invitations
			WHERE id = $1
		`, id).Scan(&status, &respondedAt)
		if err != nil {
			t.Fatalf("read expired invitation %d: %v", id, err)
		}
		if status != InvitationStatusPending || respondedAt != nil {
			t.Errorf("expired invitation %d = status %q responded_at %v, want pending nil",
				id, status, respondedAt)
		}

		memberCount := countProjectTestInvitations(
			t,
			pool,
			`SELECT COUNT(*) FROM project_members WHERE project_id = $1 AND user_id = $2`,
			project.ID,
			inviteeID,
		)
		if memberCount != 0 {
			t.Errorf("expired invitation %d created membership", id)
		}
	}
}

func TestInvitationRepositoryRevokeAuthorization(t *testing.T) {
	pool := newProjectIntegrationPool(t)
	repo := NewRepository(pool)

	ctx := context.Background()
	ownerID := createProjectTestVerifiedUser(t, pool)
	memberID := createProjectTestVerifiedUser(t, pool)
	inviteeID := createProjectTestVerifiedUser(t, pool)

	project := createInvitationTestProject(t, repo, ownerID)
	otherProject := createInvitationTestProject(t, repo, ownerID)
	addProjectTestMember(t, pool, project.ID, memberID)

	invitation, err := repo.CreateInvitation(ctx, project.ID, ownerID, inviteeID)
	if err != nil {
		t.Fatalf("create invitation: %v", err)
	}

	// Member cannot revoke.
	if _, err := repo.RevokeInvitation(ctx, invitation.ID, project.ID, memberID); !errors.Is(err, ErrProjectNotFound) {
		t.Errorf("member revoke error = %v, want ErrProjectNotFound", err)
	}

	// Wrong project ID hides the invitation.
	if _, err := repo.RevokeInvitation(ctx, invitation.ID, otherProject.ID, ownerID); !errors.Is(err, ErrInvitationNotFound) {
		t.Errorf("wrong project revoke error = %v, want ErrInvitationNotFound", err)
	}

	// Missing invitation is not found.
	if _, err := repo.RevokeInvitation(ctx, 999999, project.ID, ownerID); !errors.Is(err, ErrInvitationNotFound) {
		t.Errorf("missing invitation revoke error = %v, want ErrInvitationNotFound", err)
	}

	// Missing project is project not found.
	if _, err := repo.RevokeInvitation(ctx, invitation.ID, 999999, ownerID); !errors.Is(err, ErrProjectNotFound) {
		t.Errorf("missing project revoke error = %v, want ErrProjectNotFound", err)
	}

	// The invitation is still pending after the failed attempts.
	var status string
	if err := pool.QueryRow(ctx, `SELECT status FROM project_invitations WHERE id = $1`, invitation.ID).Scan(&status); err != nil {
		t.Fatalf("read invitation status: %v", err)
	}
	if status != InvitationStatusPending {
		t.Errorf("status = %q, want %q", status, InvitationStatusPending)
	}

	// Owner revokes.
	revoked, err := repo.RevokeInvitation(ctx, invitation.ID, project.ID, ownerID)
	if err != nil {
		t.Fatalf("owner revoke: %v", err)
	}
	if revoked.Status != InvitationStatusRevoked {
		t.Errorf("status = %q, want %q", revoked.Status, InvitationStatusRevoked)
	}
	if revoked.RespondedAt == nil {
		t.Error("responded_at is nil, want a timestamp")
	}

	// A revoked invitation cannot be revoked, accepted, or declined again.
	if _, err := repo.RevokeInvitation(ctx, invitation.ID, project.ID, ownerID); !errors.Is(err, ErrInvitationNotPending) {
		t.Errorf("second revoke error = %v, want ErrInvitationNotPending", err)
	}
	if _, err := repo.AcceptInvitation(ctx, invitation.ID, inviteeID); !errors.Is(err, ErrInvitationNotPending) {
		t.Errorf("accept revoked error = %v, want ErrInvitationNotPending", err)
	}
	if _, err := repo.DeclineInvitation(ctx, invitation.ID, inviteeID); !errors.Is(err, ErrInvitationNotPending) {
		t.Errorf("decline revoked error = %v, want ErrInvitationNotPending", err)
	}

	// Owner can still revoke an expired pending invitation.
	expiredInviteeID := createProjectTestVerifiedUser(t, pool)
	expired, err := repo.CreateInvitation(ctx, project.ID, ownerID, expiredInviteeID)
	if err != nil {
		t.Fatalf("create invitation to expire: %v", err)
	}
	expireProjectTestInvitation(t, pool, expired.ID)

	revokedExpired, err := repo.RevokeInvitation(ctx, expired.ID, project.ID, ownerID)
	if err != nil {
		t.Fatalf("owner revoke expired invitation: %v", err)
	}
	if revokedExpired.Status != InvitationStatusRevoked {
		t.Errorf("expired revoke status = %q, want %q", revokedExpired.Status, InvitationStatusRevoked)
	}
}

// lockProjectTestRow holds a FOR UPDATE lock on the project row in its own
// transaction on one pool connection. Use Rollback to release the lock.
func lockProjectTestRow(t *testing.T, pool *pgxpool.Pool, projectID int64) pgx.Tx {
	t.Helper()

	ctx := context.Background()

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin project lock transaction: %v", err)
	}

	var lockedID int64
	err = tx.QueryRow(
		ctx,
		`SELECT id FROM projects WHERE id = $1 FOR UPDATE`,
		projectID,
	).Scan(&lockedID)
	if err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("lock project row: %v", err)
	}

	t.Cleanup(func() {
		_ = tx.Rollback(context.Background())
	})

	return tx
}

// waitForProjectTestLockWaiters waits until PostgreSQL reports at least want
// blocked backends that hold a lock on a table of this test schema and wait
// for another lock. A second waiter for the same row waits on a transaction
// lock, so the count joins both lock rows by backend PID. Polling only
// observes the lock state. The held blocker transaction is the synchronization
// point.
func waitForProjectTestLockWaiters(t *testing.T, pool *pgxpool.Pool, want int) {
	t.Helper()

	ctx := context.Background()
	deadline := time.Now().Add(5 * time.Second)

	for {
		var waiters int
		err := pool.QueryRow(ctx, `
			SELECT COUNT(DISTINCT l.pid)
			FROM pg_locks l
			WHERE NOT l.granted
			  AND l.pid IN (
				SELECT g.pid
				FROM pg_locks g
				JOIN pg_class c ON c.oid = g.relation
				JOIN pg_namespace n ON n.oid = c.relnamespace
				WHERE g.granted
				  AND n.nspname = current_schema()
				  AND c.relname IN ('projects', 'project_invitations')
			  )
		`).Scan(&waiters)
		if err != nil {
			t.Fatalf("read lock waiters: %v", err)
		}

		if waiters >= want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("lock waiters = %d, want at least %d", waiters, want)
		}

		time.Sleep(10 * time.Millisecond)
	}
}

func TestInvitationRepositoryConcurrentCreate(t *testing.T) {
	pool := newProjectIntegrationPool(t)
	repo := NewRepository(pool)

	ctx := context.Background()
	ownerID := createProjectTestVerifiedUser(t, pool)
	inviteeID := createProjectTestVerifiedUser(t, pool)

	project := createInvitationTestProject(t, repo, ownerID)

	// Hold the project row lock so both creates must contend in PostgreSQL.
	blocker := lockProjectTestRow(t, pool, project.ID)

	start := make(chan struct{})
	results := make(chan error, 2)

	var ready sync.WaitGroup
	ready.Add(2)

	for i := 0; i < 2; i++ {
		go func() {
			ready.Done()
			<-start
			_, err := repo.CreateInvitation(ctx, project.ID, ownerID, inviteeID)
			results <- err
		}()
	}

	ready.Wait()
	close(start)

	// Both operations must block on the held project row lock.
	waitForProjectTestLockWaiters(t, pool, 2)

	blockedRows := countProjectTestInvitations(
		t,
		pool,
		`SELECT COUNT(*) FROM project_invitations WHERE project_id = $1`,
		project.ID,
	)
	if blockedRows != 0 {
		t.Fatalf("invitation rows while lock held = %d, want 0", blockedRows)
	}

	if err := blocker.Rollback(ctx); err != nil {
		t.Fatalf("release project lock: %v", err)
	}

	var successCount, pendingCount int
	for i := 0; i < 2; i++ {
		err := <-results
		switch {
		case err == nil:
			successCount++
		case errors.Is(err, ErrInvitationAlreadyPending):
			pendingCount++
		default:
			t.Fatalf("unexpected concurrent create error: %v", err)
		}
	}

	if successCount != 1 || pendingCount != 1 {
		t.Errorf("concurrent create = %d success, %d already pending; want 1 and 1",
			successCount, pendingCount)
	}

	pendingRows := countProjectTestInvitations(
		t,
		pool,
		`SELECT COUNT(*) FROM project_invitations
		 WHERE project_id = $1 AND invited_user_id = $2 AND status = 'pending'`,
		project.ID,
		inviteeID,
	)
	totalRows := countProjectTestInvitations(
		t,
		pool,
		`SELECT COUNT(*) FROM project_invitations
		 WHERE project_id = $1 AND invited_user_id = $2`,
		project.ID,
		inviteeID,
	)
	if pendingRows != 1 || totalRows != 1 {
		t.Errorf("invitation rows = %d total, %d pending; want 1 and 1", totalRows, pendingRows)
	}
}

func TestInvitationRepositoryConcurrentAccept(t *testing.T) {
	pool := newProjectIntegrationPool(t)
	repo := NewRepository(pool)

	ctx := context.Background()
	ownerID := createProjectTestVerifiedUser(t, pool)
	inviteeID := createProjectTestVerifiedUser(t, pool)

	project := createInvitationTestProject(t, repo, ownerID)

	invitation, err := repo.CreateInvitation(ctx, project.ID, ownerID, inviteeID)
	if err != nil {
		t.Fatalf("create invitation: %v", err)
	}

	// Hold the project row lock so both accepts must contend in PostgreSQL.
	blocker := lockProjectTestRow(t, pool, project.ID)

	start := make(chan struct{})
	results := make(chan error, 2)

	var ready sync.WaitGroup
	ready.Add(2)

	for i := 0; i < 2; i++ {
		go func() {
			ready.Done()
			<-start
			_, err := repo.AcceptInvitation(ctx, invitation.ID, inviteeID)
			results <- err
		}()
	}

	ready.Wait()
	close(start)

	// Both accepts must block on the held project row lock.
	waitForProjectTestLockWaiters(t, pool, 2)

	assertInvitationPendingWithNoMember(t, pool, project.ID, invitation.ID, inviteeID)

	if err := blocker.Rollback(ctx); err != nil {
		t.Fatalf("release project lock: %v", err)
	}

	var successCount, notPendingCount int
	for i := 0; i < 2; i++ {
		err := <-results
		switch {
		case err == nil:
			successCount++
		case errors.Is(err, ErrInvitationNotPending):
			notPendingCount++
		default:
			t.Fatalf("unexpected concurrent accept error: %v", err)
		}
	}

	if successCount != 1 || notPendingCount != 1 {
		t.Errorf("concurrent accept = %d success, %d not pending; want 1 and 1",
			successCount, notPendingCount)
	}

	assertInvitationRespondedState(t, pool, project.ID, invitation.ID, inviteeID, InvitationStatusAccepted, true)
}

func TestInvitationRepositoryConcurrentAcceptAndRevoke(t *testing.T) {
	pool := newProjectIntegrationPool(t)
	repo := NewRepository(pool)

	ctx := context.Background()
	ownerID := createProjectTestVerifiedUser(t, pool)
	inviteeID := createProjectTestVerifiedUser(t, pool)

	project := createInvitationTestProject(t, repo, ownerID)

	for iteration := 0; iteration < 5; iteration++ {
		invitation, err := repo.CreateInvitation(ctx, project.ID, ownerID, inviteeID)
		if err != nil {
			t.Fatalf("iteration %d: create invitation: %v", iteration, err)
		}

		// Hold the project row lock so accept and revoke contend in PostgreSQL.
		blocker := lockProjectTestRow(t, pool, project.ID)

		start := make(chan struct{})
		acceptResult := make(chan error, 1)
		revokeResult := make(chan error, 1)

		var ready sync.WaitGroup
		ready.Add(2)

		go func() {
			ready.Done()
			<-start
			_, err := repo.AcceptInvitation(ctx, invitation.ID, inviteeID)
			acceptResult <- err
		}()
		go func() {
			ready.Done()
			<-start
			_, err := repo.RevokeInvitation(ctx, invitation.ID, project.ID, ownerID)
			revokeResult <- err
		}()

		ready.Wait()
		close(start)

		// Accept and revoke must both block on the held project row lock.
		waitForProjectTestLockWaiters(t, pool, 2)

		assertInvitationPendingWithNoMember(t, pool, project.ID, invitation.ID, inviteeID)

		if err := blocker.Rollback(ctx); err != nil {
			t.Fatalf("iteration %d: release project lock: %v", iteration, err)
		}

		acceptErr := <-acceptResult
		revokeErr := <-revokeResult

		switch {
		case acceptErr == nil && errors.Is(revokeErr, ErrInvitationNotPending):
			assertInvitationRespondedState(t, pool, project.ID, invitation.ID, inviteeID, InvitationStatusAccepted, true)
		case revokeErr == nil && errors.Is(acceptErr, ErrInvitationNotPending):
			assertInvitationRespondedState(t, pool, project.ID, invitation.ID, inviteeID, InvitationStatusRevoked, false)
		default:
			t.Fatalf("iteration %d: accept error = %v, revoke error = %v", iteration, acceptErr, revokeErr)
		}

		// Remove the member row so the next iteration can invite again.
		removeProjectTestMember(t, pool, project.ID, inviteeID)
	}
}

func assertInvitationPendingWithNoMember(
	t *testing.T,
	pool *pgxpool.Pool,
	projectID int64,
	invitationID int64,
	inviteeID int64,
) {
	t.Helper()

	ctx := context.Background()

	var status string
	var respondedAt *time.Time
	err := pool.QueryRow(ctx, `
		SELECT status, responded_at
		FROM project_invitations
		WHERE id = $1
	`, invitationID).Scan(&status, &respondedAt)
	if err != nil {
		t.Fatalf("read pending invitation state: %v", err)
	}
	if status != InvitationStatusPending || respondedAt != nil {
		t.Fatalf("invitation %d while lock held = status %q responded_at %v, want pending nil",
			invitationID, status, respondedAt)
	}

	memberCount := countProjectTestInvitations(
		t,
		pool,
		`SELECT COUNT(*) FROM project_members WHERE project_id = $1 AND user_id = $2`,
		projectID,
		inviteeID,
	)
	if memberCount != 0 {
		t.Fatalf("membership rows while lock held = %d, want 0", memberCount)
	}
}

func assertInvitationRespondedState(
	t *testing.T,
	pool *pgxpool.Pool,
	projectID int64,
	invitationID int64,
	inviteeID int64,
	wantStatus string,
	wantMember bool,
) {
	t.Helper()

	var status string
	var respondedAt *time.Time

	err := pool.QueryRow(
		context.Background(),
		`SELECT status, responded_at FROM project_invitations WHERE id = $1`,
		invitationID,
	).Scan(&status, &respondedAt)
	if err != nil {
		t.Fatalf("read invitation state: %v", err)
	}

	if status != wantStatus {
		t.Errorf("invitation %d status = %q, want %q", invitationID, status, wantStatus)
	}
	if respondedAt == nil {
		t.Errorf("invitation %d responded_at is nil, want a timestamp", invitationID)
	}

	var memberCount int
	err = pool.QueryRow(
		context.Background(),
		`SELECT COUNT(*) FROM project_members WHERE project_id = $1 AND user_id = $2`,
		projectID,
		inviteeID,
	).Scan(&memberCount)
	if err != nil {
		t.Fatalf("count membership: %v", err)
	}

	wantCount := 0
	if wantMember {
		wantCount = 1
	}
	if memberCount != wantCount {
		t.Errorf("invitation %d membership count = %d, want %d", invitationID, memberCount, wantCount)
	}
}
