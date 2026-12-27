package projects

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func addProjectTestMember(t *testing.T, pool *pgxpool.Pool, projectID, userID int64) {
	t.Helper()

	_, err := pool.Exec(
		context.Background(),
		`INSERT INTO project_members (project_id, user_id) VALUES ($1, $2)`,
		projectID,
		userID,
	)
	if err != nil {
		t.Fatalf("add project member: %v", err)
	}
}

func removeProjectTestMember(t *testing.T, pool *pgxpool.Pool, projectID, userID int64) {
	t.Helper()

	_, err := pool.Exec(
		context.Background(),
		`DELETE FROM project_members WHERE project_id = $1 AND user_id = $2`,
		projectID,
		userID,
	)
	if err != nil {
		t.Fatalf("remove project member: %v", err)
	}
}

func TestRepositoryListAndGetForOwnerMemberAndUnrelatedUser(t *testing.T) {
	pool := newProjectIntegrationPool(t)
	repo := NewRepository(pool)

	ctx := context.Background()
	ownerID := createProjectTestUser(t, pool)
	memberID := createProjectTestUser(t, pool)
	unrelatedID := createProjectTestUser(t, pool)

	ownerOnly := &Project{OwnerID: ownerID, Name: "Owner Only"}
	shared := &Project{OwnerID: ownerID, Name: "Shared Project"}

	if err := repo.Create(ctx, ownerOnly); err != nil {
		t.Fatalf("create owner-only project: %v", err)
	}
	if err := repo.Create(ctx, shared); err != nil {
		t.Fatalf("create shared project: %v", err)
	}

	if ownerOnly.Role != RoleOwner || ownerOnly.MemberCount != 1 {
		t.Fatalf("created project = role %q count %d, want owner 1",
			ownerOnly.Role, ownerOnly.MemberCount)
	}

	addProjectTestMember(t, pool, shared.ID, memberID)

	// Owner list: both projects, both with the owner role.
	ownerProjects, err := repo.ListForUser(ctx, ownerID)
	if err != nil {
		t.Fatalf("list for owner: %v", err)
	}
	if len(ownerProjects) != 2 {
		t.Fatalf("owner list length = %d, want 2", len(ownerProjects))
	}

	byID := make(map[int64]Project, len(ownerProjects))
	for _, project := range ownerProjects {
		byID[project.ID] = project
	}

	if got := byID[ownerOnly.ID]; got.Role != RoleOwner || got.MemberCount != 1 {
		t.Errorf("owner-only project = role %q count %d, want owner 1",
			got.Role, got.MemberCount)
	}
	if got := byID[shared.ID]; got.Role != RoleOwner || got.MemberCount != 2 {
		t.Errorf("shared project for owner = role %q count %d, want owner 2",
			got.Role, got.MemberCount)
	}

	// Member list: only the shared project, with the member role.
	memberProjects, err := repo.ListForUser(ctx, memberID)
	if err != nil {
		t.Fatalf("list for member: %v", err)
	}
	if len(memberProjects) != 1 {
		t.Fatalf("member list length = %d, want 1", len(memberProjects))
	}
	if memberProjects[0].ID != shared.ID ||
		memberProjects[0].Role != RoleMember ||
		memberProjects[0].MemberCount != 2 {
		t.Errorf("unexpected member list item: %+v", memberProjects[0])
	}

	// Unrelated user list: empty.
	unrelatedProjects, err := repo.ListForUser(ctx, unrelatedID)
	if err != nil {
		t.Fatalf("list for unrelated user: %v", err)
	}
	if unrelatedProjects == nil || len(unrelatedProjects) != 0 {
		t.Errorf("unrelated list = %v, want empty non-nil slice", unrelatedProjects)
	}

	// Owner get.
	ownerGot, err := repo.GetByIDForUser(ctx, shared.ID, ownerID)
	if err != nil {
		t.Fatalf("owner get: %v", err)
	}
	if ownerGot.OwnerID != ownerID || ownerGot.Role != RoleOwner || ownerGot.MemberCount != 2 {
		t.Errorf("unexpected owner get: %+v", ownerGot)
	}

	// Member get.
	memberGot, err := repo.GetByIDForUser(ctx, shared.ID, memberID)
	if err != nil {
		t.Fatalf("member get: %v", err)
	}
	if memberGot.OwnerID != ownerID || memberGot.Role != RoleMember || memberGot.MemberCount != 2 {
		t.Errorf("unexpected member get: %+v", memberGot)
	}

	// Unrelated user get.
	if _, err := repo.GetByIDForUser(ctx, shared.ID, unrelatedID); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("unrelated get error = %v, want pgx.ErrNoRows", err)
	}
	if _, err := repo.GetByIDForUser(ctx, ownerOnly.ID, memberID); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("non-member get error = %v, want pgx.ErrNoRows", err)
	}
}

func TestRepositoryMemberCannotUpdateOrDeleteProject(t *testing.T) {
	pool := newProjectIntegrationPool(t)
	repo := NewRepository(pool)

	ctx := context.Background()
	ownerID := createProjectTestUser(t, pool)
	memberID := createProjectTestUser(t, pool)

	project := &Project{OwnerID: ownerID, Name: "Original Project"}
	if err := repo.Create(ctx, project); err != nil {
		t.Fatalf("create project: %v", err)
	}

	addProjectTestMember(t, pool, project.ID, memberID)

	unauthorizedUpdate := &Project{
		ID:      project.ID,
		OwnerID: memberID,
		Name:    "Member Update",
	}
	if err := repo.Update(ctx, unauthorizedUpdate); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("member update error = %v, want pgx.ErrNoRows", err)
	}

	deleted, err := repo.Delete(ctx, project.ID, memberID)
	if err != nil {
		t.Fatalf("member delete attempt: %v", err)
	}
	if deleted {
		t.Fatal("member delete unexpectedly removed the project")
	}

	got, err := repo.GetByIDForUser(ctx, project.ID, ownerID)
	if err != nil {
		t.Fatalf("owner get after member attempts: %v", err)
	}
	if got.Name != "Original Project" {
		t.Errorf("project name = %q, want %q", got.Name, "Original Project")
	}
	if got.Role != RoleOwner || got.MemberCount != 2 {
		t.Errorf("project = role %q count %d, want owner 2", got.Role, got.MemberCount)
	}
}

func TestRepositoryOwnerUpdateReturnsMemberCount(t *testing.T) {
	pool := newProjectIntegrationPool(t)
	repo := NewRepository(pool)

	ctx := context.Background()
	ownerID := createProjectTestUser(t, pool)
	memberOneID := createProjectTestUser(t, pool)
	memberTwoID := createProjectTestUser(t, pool)

	project := &Project{OwnerID: ownerID, Name: "Original"}
	if err := repo.Create(ctx, project); err != nil {
		t.Fatalf("create project: %v", err)
	}

	addProjectTestMember(t, pool, project.ID, memberOneID)
	addProjectTestMember(t, pool, project.ID, memberTwoID)

	project.Name = "Updated"
	if err := repo.Update(ctx, project); err != nil {
		t.Fatalf("owner update: %v", err)
	}

	if project.Role != RoleOwner {
		t.Errorf("role = %q, want %q", project.Role, RoleOwner)
	}
	if project.MemberCount != 3 {
		t.Errorf("member_count = %d, want 3", project.MemberCount)
	}
}

func TestRepositoryRemovingMemberRevokesReadAccess(t *testing.T) {
	pool := newProjectIntegrationPool(t)
	repo := NewRepository(pool)

	ctx := context.Background()
	ownerID := createProjectTestUser(t, pool)
	memberID := createProjectTestUser(t, pool)

	project := &Project{OwnerID: ownerID, Name: "Shared Project"}
	if err := repo.Create(ctx, project); err != nil {
		t.Fatalf("create project: %v", err)
	}

	addProjectTestMember(t, pool, project.ID, memberID)

	if _, err := repo.GetByIDForUser(ctx, project.ID, memberID); err != nil {
		t.Fatalf("member get before removal: %v", err)
	}

	removeProjectTestMember(t, pool, project.ID, memberID)

	if _, err := repo.GetByIDForUser(ctx, project.ID, memberID); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("member get after removal error = %v, want pgx.ErrNoRows", err)
	}

	projects, err := repo.ListForUser(ctx, memberID)
	if err != nil {
		t.Fatalf("member list after removal: %v", err)
	}
	if len(projects) != 0 {
		t.Errorf("member list after removal = %d projects, want 0", len(projects))
	}

	got, err := repo.GetByIDForUser(ctx, project.ID, ownerID)
	if err != nil {
		t.Fatalf("owner get after removal: %v", err)
	}
	if got.Role != RoleOwner || got.MemberCount != 1 {
		t.Errorf("project after removal = role %q count %d, want owner 1",
			got.Role, got.MemberCount)
	}
}
