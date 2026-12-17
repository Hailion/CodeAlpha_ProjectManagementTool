package users

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"golang.org/x/crypto/bcrypt"
)

const (
	maxNameRunes     = 100
	maxEmailBytes    = 255
	minPasswordRunes = 15
	maxPasswordBytes = 72 // bcrypt silently truncates passwords beyond 72 bytes.
)

var (
	ErrInvalidInput       = errors.New("invalid input")
	ErrEmailAlreadyExists = errors.New("email already exists")
	ErrInvalidCredentials = errors.New("invalid email or password")
	ErrEmailNotVerified   = errors.New("email address is not verified")
)

type UserRepository interface {
	Create(ctx context.Context, user *User) error
	GetByEmail(ctx context.Context, email string) (*User, error)
	GetUnverifiedByEmail(ctx context.Context, email string) (*User, error)
}

type Service struct {
	repo UserRepository
}

func NewService(repo UserRepository) *Service {
	return &Service{repo: repo}
}

func (s *Service) PrepareRegistration(
	ctx context.Context,
	firstName, lastName, email, password string,
) (*User, error) {
	firstName = strings.TrimSpace(firstName)
	lastName = strings.TrimSpace(lastName)
	email = strings.ToLower(strings.TrimSpace(email))

	if firstName == "" || lastName == "" {
		return nil, fmt.Errorf("%w: first and last name are required", ErrInvalidInput)
	}

	if utf8.RuneCountInString(firstName) > maxNameRunes ||
		utf8.RuneCountInString(lastName) > maxNameRunes {
		return nil, fmt.Errorf(
			"%w: each name must be at most %d characters",
			ErrInvalidInput, maxNameRunes,
		)
	}

	if len(email) == 0 || len(email) > maxEmailBytes || !validEmail(email) {
		return nil, fmt.Errorf("%w: invalid email address", ErrInvalidInput)
	}

	if !utf8.ValidString(password) ||
		utf8.RuneCountInString(password) < minPasswordRunes ||
		len(password) > maxPasswordBytes {
		return nil, fmt.Errorf(
			"%w: password must contain at least %d characters and no more than %d bytes",
			ErrInvalidInput, minPasswordRunes, maxPasswordBytes,
		)
	}

	_, err := s.repo.GetByEmail(ctx, email)
	if err == nil {
		return nil, ErrEmailAlreadyExists
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("check existing user: %w", err)
	}

	passwordHash, err := bcrypt.GenerateFromPassword(
		[]byte(password),
		bcrypt.DefaultCost,
	)
	if err != nil {
		return nil, fmt.Errorf("hash password: %w", err)
	}

	return &User{
		FirstName:    firstName,
		LastName:     lastName,
		Email:        email,
		PasswordHash: string(passwordHash),
	}, nil
}

func (s *Service) Register(
	ctx context.Context,
	firstName, lastName, email, password string,
) (*User, error) {
	user, err := s.PrepareRegistration(
		ctx, firstName, lastName, email, password,
	)
	if err != nil {
		return nil, err
	}

	if err := s.repo.Create(ctx, user); err != nil {
		var pgErr *pgconn.PgError

		if errors.As(err, &pgErr) &&
			pgErr.Code == "23505" &&
			pgErr.ConstraintName == "users_email_lower_unique" {
			return nil, ErrEmailAlreadyExists
		}

		return nil, fmt.Errorf("create user: %w", err)
	}

	return user, nil
}

func validEmail(value string) bool {
	address, err := mail.ParseAddress(value)

	if err != nil || address.Address != value {
		return false
	}

	// Keep the accepted format predictable:
	// one local/domain separator and non-empty DNS labels.
	// Internationalized domains should be IDNA-encoded.

	parts := strings.Split(value, "@")

	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return false
	}

	labels := strings.Split(parts[1], ".")

	if len(labels) < 2 {
		return false
	}

	for _, label := range labels {
		if label == "" ||
			label[0] == '-' ||
			label[len(label)-1] == '-' {
			return false
		}

		for _, r := range label {
			if !((r >= 'a' && r <= 'z') ||
				(r >= '0' && r <= '9') ||
				r == '-') {
				return false
			}
		}
	}

	return true
}

func (s *Service) FindUnverifiedByEmail(
	ctx context.Context,
	email string,
) (*User, error) {
	email = strings.ToLower(strings.TrimSpace(email))

	if len(email) == 0 || len(email) > maxEmailBytes || !validEmail(email) {
		return nil, fmt.Errorf("%w: invalid email address", ErrInvalidInput)
	}

	user, err := s.repo.GetUnverifiedByEmail(ctx, email)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("find unverified user: %w", err)
	}

	return user, nil
}

func (s *Service) Authenticate(
	ctx context.Context,
	email string,
	password string,
) (*User, error) {
	email = strings.ToLower(strings.TrimSpace(email))

	// Do not apply registration password rules to login.
	// Do not trim or otherwise modify the submitted password.
	if email == "" || !validEmail(email) ||
		password == "" || len(password) > maxPasswordBytes {
		return nil, ErrInvalidCredentials
	}

	user, err := s.repo.GetByEmail(ctx, email)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrInvalidCredentials
	}

	if err != nil {
		return nil, fmt.Errorf("find user for authentication: %w", err)
	}

	if err := bcrypt.CompareHashAndPassword(
		[]byte(user.PasswordHash),
		[]byte(password),
	); err != nil {
		if errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) ||
			errors.Is(err, bcrypt.ErrPasswordTooLong) {
			return nil, ErrInvalidCredentials
		}

		return nil, fmt.Errorf("compare stored password hash: %w", err)
	}

	if user.EmailVerifiedAt == nil {
		return nil, ErrEmailNotVerified
	}

	return user, nil
}
