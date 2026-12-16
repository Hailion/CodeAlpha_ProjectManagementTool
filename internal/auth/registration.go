package auth

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/hailion/codealpha-project-management-tool/internal/users"
)

type registrationUserService interface {
	PrepareRegistration(
		ctx context.Context,
		firstName, lastName, email, password string,
	) (*users.User, error)

	FindUnverifiedByEmail(
		ctx context.Context,
		email string,
	) (*users.User, error)
}

type transactionalUserRepository interface {
	CreateTx(ctx context.Context, tx pgx.Tx, user *users.User) error
}

type transactionalVerificationService interface {
	IssueTx(
		ctx context.Context,
		tx pgx.Tx,
		userID int64,
		recipient string,
		firstName string,
		appBaseURL string,
	) error
}

type registrationCoordinator struct {
	db             *pgxpool.Pool
	users          registrationUserService
	userRepository transactionalUserRepository
	verification   transactionalVerificationService
	appBaseURL     string
}

func NewRegistrationService(
	db *pgxpool.Pool,
	userService registrationUserService,
	userRepository transactionalUserRepository,
	verificationService transactionalVerificationService,
	appBaseURL string,
) RegistrationService {
	return &registrationCoordinator{
		db:             db,
		users:          userService,
		userRepository: userRepository,
		verification:   verificationService,
		appBaseURL:     appBaseURL,
	}
}

func (s *registrationCoordinator) Register(
	ctx context.Context,
	firstName, lastName, email, password string,
) (*users.User, error) {
	user, err := s.users.PrepareRegistration(
		ctx,
		firstName,
		lastName,
		email,
		password,
	)
	if err != nil {
		return nil, err
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin registration transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	if err := s.userRepository.CreateTx(ctx, tx, user); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) &&
			pgErr.Code == "23505" &&
			pgErr.ConstraintName == "users_email_lower_unique" {
			return nil, users.ErrEmailAlreadyExists
		}

		return nil, fmt.Errorf("create user: %w", err)
	}

	if err := s.verification.IssueTx(
		ctx,
		tx,
		user.ID,
		user.Email,
		user.FirstName,
		s.appBaseURL,
	); err != nil {
		return nil, fmt.Errorf("create verification token and email job: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit registration transaction: %w", err)
	}

	return user, nil
}

func (s *registrationCoordinator) FindUnverifiedByEmail(
	ctx context.Context,
	email string,
) (*users.User, error) {
	return s.users.FindUnverifiedByEmail(ctx, email)
}
