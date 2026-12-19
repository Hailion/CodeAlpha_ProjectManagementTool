package projects

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

const (
	maxProjectNameRunes        = 150
	maxProjectDescriptionRunes = 5000
)

var (
	ErrInvalidInput    = errors.New("invalid project input")
	ErrProjectNotFound = errors.New("project not found")
)

type ProjectRepository interface {
	Create(ctx context.Context, project *Project) error
	ListByOwner(ctx context.Context, ownerID int64) ([]Project, error)
	GetByIDAndOwner(ctx context.Context, projectID, ownerID int64) (*Project, error)
	Update(ctx context.Context, project *Project) error
	Delete(ctx context.Context, projectID, ownerID int64) (bool, error)
}

type Service struct {
	repo ProjectRepository
}

func NewService(repo ProjectRepository) *Service {
	return &Service{repo: repo}
}

func (s *Service) Create(
	ctx context.Context,
	ownerID int64,
	name string,
	description *string,
) (*Project, error) {
	if ownerID <= 0 {
		return nil, fmt.Errorf("%w: invalid owner ID", ErrInvalidInput)
	}

	name, description, err := validateProjectInput(name, description)
	if err != nil {
		return nil, err
	}

	project := &Project{
		OwnerID:     ownerID,
		Name:        name,
		Description: description,
	}

	if err := s.repo.Create(ctx, project); err != nil {
		return nil, fmt.Errorf("create project: %w", err)
	}

	return project, nil
}

func (s *Service) ListByOwner(
	ctx context.Context,
	ownerID int64,
) ([]Project, error) {
	if ownerID <= 0 {
		return nil, fmt.Errorf("%w: invalid owner ID", ErrInvalidInput)
	}

	projects, err := s.repo.ListByOwner(ctx, ownerID)
	if err != nil {
		return nil, fmt.Errorf("list projects: %w", err)
	}

	return projects, nil
}

func (s *Service) GetByID(
	ctx context.Context,
	projectID int64,
	ownerID int64,
) (*Project, error) {
	if projectID <= 0 || ownerID <= 0 {
		return nil, fmt.Errorf("%w: invalid project or owner ID", ErrInvalidInput)
	}

	project, err := s.repo.GetByIDAndOwner(ctx, projectID, ownerID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrProjectNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get project: %w", err)
	}

	return project, nil
}

func (s *Service) Update(
	ctx context.Context,
	projectID int64,
	ownerID int64,
	name string,
	description *string,
) (*Project, error) {
	if projectID <= 0 || ownerID <= 0 {
		return nil, fmt.Errorf("%w: invalid project or owner ID", ErrInvalidInput)
	}

	name, description, err := validateProjectInput(name, description)
	if err != nil {
		return nil, err
	}

	project := &Project{
		ID:          projectID,
		OwnerID:     ownerID,
		Name:        name,
		Description: description,
	}

	if err := s.repo.Update(ctx, project); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrProjectNotFound
		}
		return nil, fmt.Errorf("update project: %w", err)
	}

	return project, nil
}

func (s *Service) Delete(
	ctx context.Context,
	projectID int64,
	ownerID int64,
) error {
	if projectID <= 0 || ownerID <= 0 {
		return fmt.Errorf("%w: invalid project or owner ID", ErrInvalidInput)
	}

	deleted, err := s.repo.Delete(ctx, projectID, ownerID)
	if err != nil {
		return fmt.Errorf("delete project: %w", err)
	}

	if !deleted {
		return ErrProjectNotFound
	}

	return nil
}

func validateProjectInput(
	name string,
	description *string,
) (string, *string, error) {
	name = strings.TrimSpace(name)

	if name == "" {
		return "", nil, fmt.Errorf("%w: project name is required", ErrInvalidInput)
	}

	if !utf8.ValidString(name) ||
		utf8.RuneCountInString(name) > maxProjectNameRunes {
		return "", nil, fmt.Errorf(
			"%w: project name must be at most %d characters",
			ErrInvalidInput,
			maxProjectNameRunes,
		)
	}

	if description == nil {
		return name, nil, nil
	}

	normalizedDescription := strings.TrimSpace(*description)

	if !utf8.ValidString(normalizedDescription) ||
		utf8.RuneCountInString(normalizedDescription) > maxProjectDescriptionRunes {
		return "", nil, fmt.Errorf(
			"%w: project description must be at most %d characters",
			ErrInvalidInput,
			maxProjectDescriptionRunes,
		)
	}

	if normalizedDescription == "" {
		return name, nil, nil
	}

	return name, &normalizedDescription, nil
}
