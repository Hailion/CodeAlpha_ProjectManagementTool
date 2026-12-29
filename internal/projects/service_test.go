package projects

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
)

type mockProjectRepository struct {
	projects         map[int64]*Project
	members          map[int64]map[int64]bool
	nextID           int64
	err              error
	invitations      map[int64]*Invitation
	nextInvitationID int64
	invitationErr    error
}

func newMockProjectRepository() *mockProjectRepository {
	return &mockProjectRepository{
		projects:         make(map[int64]*Project),
		members:          make(map[int64]map[int64]bool),
		nextID:           1,
		invitations:      make(map[int64]*Invitation),
		nextInvitationID: 1,
	}
}

func (m *mockProjectRepository) addMember(projectID, userID int64) {
	if m.members[projectID] == nil {
		m.members[projectID] = make(map[int64]bool)
	}
	m.members[projectID][userID] = true
}

func (m *mockProjectRepository) memberCount(projectID int64) int64 {
	return int64(len(m.members[projectID])) + 1
}

func (m *mockProjectRepository) Create(
	_ context.Context,
	project *Project,
) error {
	if m.err != nil {
		return m.err
	}

	project.ID = m.nextID
	m.nextID++
	project.Role = RoleOwner
	project.MemberCount = 1
	m.projects[project.ID] = cloneProject(project)
	return nil
}

func (m *mockProjectRepository) ListForUser(
	_ context.Context,
	userID int64,
) ([]Project, error) {
	if m.err != nil {
		return nil, m.err
	}

	result := make([]Project, 0)

	for _, project := range m.projects {
		if project.OwnerID == userID {
			cloned := cloneProject(project)
			cloned.Role = RoleOwner
			cloned.MemberCount = m.memberCount(project.ID)
			result = append(result, *cloned)
			continue
		}

		if m.members[project.ID][userID] {
			cloned := cloneProject(project)
			cloned.Role = RoleMember
			cloned.MemberCount = m.memberCount(project.ID)
			result = append(result, *cloned)
		}
	}

	return result, nil
}

func (m *mockProjectRepository) GetByIDForUser(
	_ context.Context,
	projectID int64,
	userID int64,
) (*Project, error) {
	if m.err != nil {
		return nil, m.err
	}

	project, exists := m.projects[projectID]
	if !exists {
		return nil, pgx.ErrNoRows
	}

	cloned := cloneProject(project)
	cloned.MemberCount = m.memberCount(projectID)

	switch {
	case project.OwnerID == userID:
		cloned.Role = RoleOwner
	case m.members[projectID][userID]:
		cloned.Role = RoleMember
	default:
		return nil, pgx.ErrNoRows
	}

	return cloned, nil
}

func (m *mockProjectRepository) Update(
	_ context.Context,
	project *Project,
) error {
	if m.err != nil {
		return m.err
	}

	existing, exists := m.projects[project.ID]
	if !exists || existing.OwnerID != project.OwnerID {
		return pgx.ErrNoRows
	}

	project.CreatedAt = existing.CreatedAt
	project.Role = RoleOwner
	project.MemberCount = m.memberCount(project.ID)
	m.projects[project.ID] = cloneProject(project)
	return nil
}

func (m *mockProjectRepository) Delete(
	_ context.Context,
	projectID int64,
	ownerID int64,
) (bool, error) {
	if m.err != nil {
		return false, m.err
	}

	project, exists := m.projects[projectID]
	if !exists || project.OwnerID != ownerID {
		return false, nil
	}

	delete(m.projects, projectID)
	delete(m.members, projectID)
	return true, nil
}

func cloneProject(project *Project) *Project {
	if project == nil {
		return nil
	}

	cloned := *project

	if project.Description != nil {
		description := *project.Description
		cloned.Description = &description
	}

	return &cloned
}

func TestServiceCreate(t *testing.T) {
	repo := newMockProjectRepository()
	service := NewService(repo)

	description := "Project description"

	project, err := service.Create(
		context.Background(),
		1,
		"  Test Project  ",
		&description,
	)
	if err != nil {
		t.Fatalf("create project: %v", err)
	}

	if project.Name != "Test Project" {
		t.Errorf("name = %q, want %q", project.Name, "Test Project")
	}

	if project.OwnerID != 1 || project.ID <= 0 {
		t.Errorf("unexpected project identity: %+v", project)
	}

	if project.Role != RoleOwner {
		t.Errorf("role = %q, want %q", project.Role, RoleOwner)
	}

	if project.MemberCount != 1 {
		t.Errorf("member_count = %d, want 1", project.MemberCount)
	}
}

func TestServiceCreateValidation(t *testing.T) {
	tests := []struct {
		name        string
		ownerID     int64
		projectName string
		description *string
	}{
		{
			name:        "invalid owner",
			ownerID:     0,
			projectName: "Valid",
		},
		{
			name:        "empty name",
			ownerID:     1,
			projectName: "   ",
		},
		{
			name:        "oversized name",
			ownerID:     1,
			projectName: string(make([]rune, maxProjectNameRunes+1)),
		},
		{
			name:        "oversized description",
			ownerID:     1,
			projectName: "Valid",
			description: oversizedDescription(),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := NewService(newMockProjectRepository())

			_, err := service.Create(
				context.Background(),
				tt.ownerID,
				tt.projectName,
				tt.description,
			)

			if !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("expected ErrInvalidInput, got %v", err)
			}
		})
	}
}

func TestServiceListForUserIncludesOwnedAndMemberProjects(t *testing.T) {
	repo := newMockProjectRepository()
	service := NewService(repo)

	owned, err := service.Create(context.Background(), 1, "First", nil)
	if err != nil {
		t.Fatal(err)
	}

	ownedWithMembers, err := service.Create(context.Background(), 1, "Second", nil)
	if err != nil {
		t.Fatal(err)
	}

	other, err := service.Create(context.Background(), 2, "Other", nil)
	if err != nil {
		t.Fatal(err)
	}

	unrelated, err := service.Create(context.Background(), 3, "Unrelated", nil)
	if err != nil {
		t.Fatal(err)
	}

	repo.addMember(other.ID, 1)
	repo.addMember(other.ID, 4)
	repo.addMember(ownedWithMembers.ID, 5)

	projects, err := service.ListForUser(context.Background(), 1)
	if err != nil {
		t.Fatalf("list projects: %v", err)
	}

	if len(projects) != 3 {
		t.Fatalf("got %d projects, want 3", len(projects))
	}

	byID := make(map[int64]Project, len(projects))
	for _, project := range projects {
		byID[project.ID] = project
	}

	if got := byID[owned.ID]; got.Role != RoleOwner || got.MemberCount != 1 {
		t.Errorf("owned project = role %q count %d, want owner 1", got.Role, got.MemberCount)
	}

	if got := byID[ownedWithMembers.ID]; got.Role != RoleOwner || got.MemberCount != 2 {
		t.Errorf("owned project with member = role %q count %d, want owner 2", got.Role, got.MemberCount)
	}

	if got := byID[other.ID]; got.Role != RoleMember || got.MemberCount != 3 {
		t.Errorf("shared project = role %q count %d, want member 3", got.Role, got.MemberCount)
	}

	if _, exists := byID[unrelated.ID]; exists {
		t.Error("list returned a project the user is not part of")
	}
}

func TestServiceListForUserUnrelatedUser(t *testing.T) {
	repo := newMockProjectRepository()
	service := NewService(repo)

	if _, err := service.Create(context.Background(), 1, "Private", nil); err != nil {
		t.Fatal(err)
	}

	projects, err := service.ListForUser(context.Background(), 99)
	if err != nil {
		t.Fatalf("list projects: %v", err)
	}

	if projects == nil || len(projects) != 0 {
		t.Fatalf("got %v, want empty non-nil slice", projects)
	}
}

func TestServiceListForUserInvalidUser(t *testing.T) {
	service := NewService(newMockProjectRepository())

	_, err := service.ListForUser(context.Background(), 0)

	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput, got %v", err)
	}
}

func TestServiceGetByID(t *testing.T) {
	repo := newMockProjectRepository()
	service := NewService(repo)

	created, err := service.Create(
		context.Background(),
		1,
		"Test Project",
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}

	got, err := service.GetByID(
		context.Background(),
		created.ID,
		1,
	)
	if err != nil {
		t.Fatalf("get project: %v", err)
	}

	if got.Name != created.Name {
		t.Errorf("name = %q, want %q", got.Name, created.Name)
	}

	if got.Role != RoleOwner || got.MemberCount != 1 {
		t.Errorf("role = %q, member_count = %d, want owner 1", got.Role, got.MemberCount)
	}
}

func TestServiceGetByIDForMember(t *testing.T) {
	repo := newMockProjectRepository()
	service := NewService(repo)

	created, err := service.Create(context.Background(), 1, "Shared", nil)
	if err != nil {
		t.Fatal(err)
	}

	repo.addMember(created.ID, 2)
	repo.addMember(created.ID, 3)

	got, err := service.GetByID(context.Background(), created.ID, 2)
	if err != nil {
		t.Fatalf("get project as member: %v", err)
	}

	if got.ID != created.ID {
		t.Errorf("id = %d, want %d", got.ID, created.ID)
	}

	if got.OwnerID != 1 {
		t.Errorf("owner_id = %d, want 1", got.OwnerID)
	}

	if got.Role != RoleMember {
		t.Errorf("role = %q, want %q", got.Role, RoleMember)
	}

	if got.MemberCount != 3 {
		t.Errorf("member_count = %d, want 3", got.MemberCount)
	}
}

func TestServiceGetByIDUnrelatedUser(t *testing.T) {
	repo := newMockProjectRepository()
	service := NewService(repo)

	created, err := service.Create(context.Background(), 1, "Private", nil)
	if err != nil {
		t.Fatal(err)
	}

	_, err = service.GetByID(context.Background(), created.ID, 99)

	if !errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("expected ErrProjectNotFound, got %v", err)
	}
}

func TestServiceGetByIDNotFound(t *testing.T) {
	service := NewService(newMockProjectRepository())

	_, err := service.GetByID(context.Background(), 999, 1)

	if !errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("expected ErrProjectNotFound, got %v", err)
	}
}

func TestServiceUpdate(t *testing.T) {
	repo := newMockProjectRepository()
	service := NewService(repo)

	created, err := service.Create(
		context.Background(),
		1,
		"Original",
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}

	repo.addMember(created.ID, 2)

	description := "Updated description"

	updated, err := service.Update(
		context.Background(),
		created.ID,
		1,
		"Updated",
		&description,
	)
	if err != nil {
		t.Fatalf("update project: %v", err)
	}

	if updated.Name != "Updated" {
		t.Errorf("name = %q, want Updated", updated.Name)
	}

	if updated.Description == nil || *updated.Description != description {
		t.Errorf("unexpected description: %v", updated.Description)
	}

	if updated.Role != RoleOwner {
		t.Errorf("role = %q, want %q", updated.Role, RoleOwner)
	}

	if updated.MemberCount != 2 {
		t.Errorf("member_count = %d, want 2", updated.MemberCount)
	}
}

func TestServiceUpdateNotFound(t *testing.T) {
	service := NewService(newMockProjectRepository())

	_, err := service.Update(
		context.Background(),
		999,
		1,
		"Updated",
		nil,
	)

	if !errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("expected ErrProjectNotFound, got %v", err)
	}
}

func TestServiceUpdateByMemberStaysOwnerOnly(t *testing.T) {
	repo := newMockProjectRepository()
	service := NewService(repo)

	created, err := service.Create(context.Background(), 1, "Original", nil)
	if err != nil {
		t.Fatal(err)
	}

	repo.addMember(created.ID, 2)

	_, err = service.Update(context.Background(), created.ID, 2, "Changed", nil)

	if !errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("expected ErrProjectNotFound, got %v", err)
	}

	if repo.projects[created.ID].Name != "Original" {
		t.Error("member update changed the project")
	}
}

func TestServiceDelete(t *testing.T) {
	repo := newMockProjectRepository()
	service := NewService(repo)

	created, err := service.Create(
		context.Background(),
		1,
		"Delete Me",
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}

	if err := service.Delete(context.Background(), created.ID, 1); err != nil {
		t.Fatalf("delete project: %v", err)
	}

	_, err = service.GetByID(context.Background(), created.ID, 1)
	if !errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("expected ErrProjectNotFound after deletion, got %v", err)
	}
}

func TestServiceDeleteNotFoundOrWrongOwner(t *testing.T) {
	repo := newMockProjectRepository()
	service := NewService(repo)

	created, err := service.Create(
		context.Background(),
		1,
		"Owner Project",
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}

	repo.addMember(created.ID, 2)

	// A member can read the project but cannot delete it.
	if _, err := service.GetByID(context.Background(), created.ID, 2); err != nil {
		t.Fatalf("member should read project: %v", err)
	}

	err = service.Delete(context.Background(), created.ID, 2)

	if !errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("expected ErrProjectNotFound, got %v", err)
	}

	if _, err := service.GetByID(context.Background(), created.ID, 1); err != nil {
		t.Fatalf("original project should remain: %v", err)
	}
}

func TestServicePropagatesRepositoryErrors(t *testing.T) {
	repositoryError := errors.New("database unavailable")
	repo := newMockProjectRepository()
	repo.err = repositoryError

	service := NewService(repo)

	_, err := service.Create(context.Background(), 1, "Project", nil)
	if !errors.Is(err, repositoryError) {
		t.Fatalf("expected repository error, got %v", err)
	}

	_, err = service.ListForUser(context.Background(), 1)
	if !errors.Is(err, repositoryError) {
		t.Fatalf("expected repository error, got %v", err)
	}

	_, err = service.GetByID(context.Background(), 1, 1)
	if !errors.Is(err, repositoryError) {
		t.Fatalf("expected repository error, got %v", err)
	}

	_, err = service.Update(context.Background(), 1, 1, "Updated", nil)
	if !errors.Is(err, repositoryError) {
		t.Fatalf("expected repository error, got %v", err)
	}

	err = service.Delete(context.Background(), 1, 1)
	if !errors.Is(err, repositoryError) {
		t.Fatalf("expected repository error, got %v", err)
	}
}

func oversizedDescription() *string {
	description := string(make([]rune, maxProjectDescriptionRunes+1))
	return &description
}
