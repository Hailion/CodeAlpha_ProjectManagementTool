package projects

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
)

type mockProjectRepository struct {
	projects map[int64]*Project
	nextID   int64
	err      error
}

func newMockProjectRepository() *mockProjectRepository {
	return &mockProjectRepository{
		projects: make(map[int64]*Project),
		nextID:   1,
	}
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
	m.projects[project.ID] = cloneProject(project)
	return nil
}

func (m *mockProjectRepository) ListByOwner(
	_ context.Context,
	ownerID int64,
) ([]Project, error) {
	if m.err != nil {
		return nil, m.err
	}

	result := make([]Project, 0)

	for _, project := range m.projects {
		if project.OwnerID == ownerID {
			result = append(result, *cloneProject(project))
		}
	}

	return result, nil
}

func (m *mockProjectRepository) GetByIDAndOwner(
	_ context.Context,
	projectID int64,
	ownerID int64,
) (*Project, error) {
	if m.err != nil {
		return nil, m.err
	}

	project, exists := m.projects[projectID]
	if !exists || project.OwnerID != ownerID {
		return nil, pgx.ErrNoRows
	}

	return cloneProject(project), nil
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

func TestServiceListByOwner(t *testing.T) {
	repo := newMockProjectRepository()
	service := NewService(repo)

	_, err := service.Create(context.Background(), 1, "First", nil)
	if err != nil {
		t.Fatal(err)
	}

	_, err = service.Create(context.Background(), 1, "Second", nil)
	if err != nil {
		t.Fatal(err)
	}

	_, err = service.Create(context.Background(), 2, "Other", nil)
	if err != nil {
		t.Fatal(err)
	}

	projects, err := service.ListByOwner(context.Background(), 1)
	if err != nil {
		t.Fatalf("list projects: %v", err)
	}

	if len(projects) != 2 {
		t.Fatalf("got %d projects, want 2", len(projects))
	}

	for _, project := range projects {
		if project.OwnerID != 1 {
			t.Errorf("unexpected owner ID: %d", project.OwnerID)
		}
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

	_, err = service.ListByOwner(context.Background(), 1)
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
