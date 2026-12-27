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

	created.Role = RoleOwner
	created.MemberCount = 1

	*project = *created

	return nil
}

func (r *Repository) ListForUser(
	ctx context.Context,
	userID int64,
) ([]Project, error) {
	query := `
        SELECT p.id, p.owner_id, p.name, p.description,
               p.created_at, p.updated_at,
               CASE WHEN p.owner_id = $1 THEN 'owner' ELSE 'member' END AS role,
               (SELECT COUNT(*)
                FROM project_members pm_count
                WHERE pm_count.project_id = p.id) + 1 AS member_count
        FROM projects p
        WHERE p.owner_id = $1
           OR EXISTS (
               SELECT 1
               FROM project_members pm
               WHERE pm.project_id = p.id
                 AND pm.user_id = $1
           )
        ORDER BY p.created_at DESC, p.id DESC
    `

	rows, err := r.db.Query(ctx, query, userID)
	if err != nil {
		return nil, fmt.Errorf("list projects: %w", err)
	}
	defer rows.Close()

	projects := make([]Project, 0)

	for rows.Next() {
		project, err := scanProjectWithAccess(rows)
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

func (r *Repository) GetByIDForUser(
	ctx context.Context,
	projectID int64,
	userID int64,
) (*Project, error) {
	query := `
        SELECT p.id, p.owner_id, p.name, p.description,
               p.created_at, p.updated_at,
               CASE WHEN p.owner_id = $2 THEN 'owner' ELSE 'member' END AS role,
               (SELECT COUNT(*)
                FROM project_members pm_count
                WHERE pm_count.project_id = p.id) + 1 AS member_count
        FROM projects p
        WHERE p.id = $1
          AND (
              p.owner_id = $2
              OR EXISTS (
                  SELECT 1
                  FROM project_members pm
                  WHERE pm.project_id = p.id
                    AND pm.user_id = $2
              )
          )
    `

	project, err := scanProjectWithAccess(
		r.db.QueryRow(ctx, query, projectID, userID),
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
        RETURNING updated_at,
                  (SELECT COUNT(*)
                   FROM project_members pm
                   WHERE pm.project_id = projects.id) + 1
    `

	err := r.db.QueryRow(
		ctx,
		query,
		project.ID,
		project.OwnerID,
		project.Name,
		project.Description,
	).Scan(&project.UpdatedAt, &project.MemberCount)

	if err != nil {
		return fmt.Errorf("update project: %w", err)
	}

	project.Role = RoleOwner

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

func scanProjectWithAccess(row pgx.Row) (*Project, error) {
	project := &Project{}
	var description pgtype.Text

	err := row.Scan(
		&project.ID,
		&project.OwnerID,
		&project.Name,
		&description,
		&project.CreatedAt,
		&project.UpdatedAt,
		&project.Role,
		&project.MemberCount,
	)
	if err != nil {
		return nil, err
	}

	if description.Valid {
		project.Description = &description.String
	}

	return project, nil
}
