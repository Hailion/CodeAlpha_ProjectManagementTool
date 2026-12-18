package projects

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Repository struct {
	db *pgxpool.Pool
}

func NewRepository(db *pgxpool.Pool) *Repository {
	return &Repository{db: db}
}

func (r *Repository) Create(
	ctx context.Context,
	project *Project,
) error {
	query := `
        INSERT INTO projects (
            owner_id,
            name,
            description
        )
        VALUES ($1, $2, $3)
        RETURNING id, owner_id, name, description,
                  created_at, updated_at
    `

	created, err := scanProject(r.db.QueryRow(
		ctx,
		query,
		project.OwnerID,
		project.Name,
		project.Description,
	))
	if err != nil {
		return fmt.Errorf("create project: %w", err)
	}

	*project = *created

	return nil
}

func (r *Repository) ListByOwner(
	ctx context.Context,
	ownerID int64,
) ([]Project, error) {
	query := `
        SELECT id, owner_id, name, description,
               created_at, updated_at
        FROM projects
        WHERE owner_id = $1
        ORDER BY created_at DESC, id DESC
    `

	rows, err := r.db.Query(ctx, query, ownerID)
	if err != nil {
		return nil, fmt.Errorf("list projects: %w", err)
	}
	defer rows.Close()

	projects := make([]Project, 0)

	for rows.Next() {
		project, err := scanProject(rows)
		if err != nil {
			return nil, fmt.Errorf("scan project: %w", err)
		}

		projects = append(projects, *project)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate projects: %w", err)
	}

	return projects, nil
}

func (r *Repository) GetByIDAndOwner(
	ctx context.Context,
	projectID int64,
	ownerID int64,
) (*Project, error) {
	query := `
        SELECT id, owner_id, name, description,
               created_at, updated_at
        FROM projects
        WHERE id = $1
          AND owner_id = $2
    `

	project, err := scanProject(
		r.db.QueryRow(ctx, query, projectID, ownerID),
	)
	if err != nil {
		return nil, fmt.Errorf("get project: %w", err)
	}

	return project, nil
}

func (r *Repository) Update(
	ctx context.Context,
	project *Project,
) error {
	query := `
        UPDATE projects
        SET name = $3,
            description = $4,
            updated_at = NOW()
        WHERE id = $1
          AND owner_id = $2
        RETURNING updated_at
    `

	err := r.db.QueryRow(
		ctx,
		query,
		project.ID,
		project.OwnerID,
		project.Name,
		project.Description,
	).Scan(&project.UpdatedAt)

	if err != nil {
		return fmt.Errorf("update project: %w", err)
	}

	return nil
}

func (r *Repository) Delete(
	ctx context.Context,
	projectID int64,
	ownerID int64,
) (bool, error) {
	query := `
        DELETE FROM projects
        WHERE id = $1
          AND owner_id = $2
    `

	result, err := r.db.Exec(ctx, query, projectID, ownerID)
	if err != nil {
		return false, fmt.Errorf("delete project: %w", err)
	}

	return result.RowsAffected() == 1, nil
}

func scanProject(row pgx.Row) (*Project, error) {
	project := &Project{}
	var description pgtype.Text

	err := row.Scan(
		&project.ID,
		&project.OwnerID,
		&project.Name,
		&description,
		&project.CreatedAt,
		&project.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}

	if description.Valid {
		project.Description = &description.String
	}

	return project, nil
}
