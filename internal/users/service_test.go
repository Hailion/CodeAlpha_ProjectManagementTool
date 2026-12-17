package users

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
)

type fakeUserRepository struct {
	user           *User
	unverifiedUser *User
	createErr      error
}

func (f *fakeUserRepository) GetByEmail(
	ctx context.Context,
	email string,
) (*User, error) {
	if f.user != nil && f.user.Email == email {
		return f.user, nil
	}

	return nil, pgx.ErrNoRows
}

func (f *fakeUserRepository) GetUnverifiedByEmail(
	ctx context.Context,
	email string,
) (*User, error) {
	if f.unverifiedUser != nil && f.unverifiedUser.Email == email {
		return f.unverifiedUser, nil
	}

	return nil, pgx.ErrNoRows
}

func (f *fakeUserRepository) Create(
	ctx context.Context,
	user *User,
) error {
	if f.createErr != nil {
		return f.createErr
	}

	f.user = user
	user.ID = 1

	return nil
}

func TestRegisterSuccess(t *testing.T) {
	repo := &fakeUserRepository{}
	service := NewService(repo)

	user, err := service.Register(
		context.Background(),
		"  Haileamlak ",
		"Gashaw",
		" HAILE@example.com ",
		"Correct-Horse-Battery!",
	)

	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	if user.FirstName != "Haileamlak" {
		t.Errorf(
			"expected trimmed first name, got %q",
			user.FirstName,
		)
	}

	if user.Email != "haile@example.com" {
		t.Errorf(
			"expected normalized email, got %q",
			user.Email,
		)
	}

	if user.PasswordHash == "Correct-Horse-Battery!" {
		t.Error("password must not be stored as plain text")
	}

	if err := bcrypt.CompareHashAndPassword(
		[]byte(user.PasswordHash),
		[]byte("Correct-Horse-Battery!"),
	); err != nil {
		t.Error("password hash does not match original password")
	}

	if user.ID != 1 {
		t.Errorf("expected user ID 1, got %d", user.ID)
	}
}

func TestRegisterRejectsInvalidInput(t *testing.T) {
	tests := []struct {
		name      string
		firstName string
		lastName  string
		email     string
		password  string
	}{
		{
			name:      "missing first name",
			firstName: "",
			lastName:  "Gashaw",
			email:     "haile@example.com",
			password:  "Correct-Horse-Battery!",
		},
		{
			name:      "invalid email",
			firstName: "Haileamlak",
			lastName:  "Gashaw",
			email:     "invalid-email",
			password:  "Correct-Horse-Battery!",
		},
		{
			name:      "short password",
			firstName: "Haileamlak",
			lastName:  "Gashaw",
			email:     "haile@example.com",
			password:  "short",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &fakeUserRepository{}
			service := NewService(repo)

			_, err := service.Register(
				context.Background(),
				tt.firstName,
				tt.lastName,
				tt.email,
				tt.password,
			)

			if !errors.Is(err, ErrInvalidInput) {
				t.Errorf("expected ErrInvalidInput, got %v", err)
			}
		})
	}
}

func TestRegisterPasswordBoundaries(t *testing.T) {
	tests := []struct {
		name     string
		password string
		wantErr  bool
	}{
		{
			name:     "15 character minimum",
			password: "123456789012345",
		},
		{
			name:     "14 characters rejected",
			password: "12345678901234",
			wantErr:  true,
		},
		{
			name:     "72 byte maximum",
			password: strings.Repeat("a", 72),
		},
		{
			name:     "73 bytes rejected",
			password: strings.Repeat("a", 73),
			wantErr:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := NewService(&fakeUserRepository{})

			_, err := service.Register(
				context.Background(),
				"Test",
				"User",
				"test@example.com",
				tt.password,
			)

			if tt.wantErr && !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("expected ErrInvalidInput, got %v", err)
			}

			if !tt.wantErr && err != nil {
				t.Fatalf("expected success, got %v", err)
			}
		})
	}
}

func TestRegisterRejectsMalformedEmailDomains(t *testing.T) {
	emails := []string{
		"user@example..com",
		"user@-example.com",
		"user@example-.com",
		"user@localhost",
	}

	for _, email := range emails {
		t.Run(email, func(t *testing.T) {
			service := NewService(&fakeUserRepository{})

			_, err := service.Register(
				context.Background(),
				"Test",
				"User",
				email,
				"Correct-Horse-Battery!",
			)

			if !errors.Is(err, ErrInvalidInput) {
				t.Fatalf(
					"expected ErrInvalidInput for %q, got %v",
					email,
					err,
				)
			}
		})
	}
}

func TestRegisterRejectsDuplicateEmail(t *testing.T) {
	repo := &fakeUserRepository{
		user: &User{
			Email: "haile@example.com",
		},
	}

	service := NewService(repo)

	_, err := service.Register(
		context.Background(),
		"Haileamlak",
		"Gashaw",
		"HAILE@example.com",
		"Correct-Horse-Battery!",
	)

	if !errors.Is(err, ErrEmailAlreadyExists) {
		t.Errorf("expected ErrEmailAlreadyExists, got %v", err)
	}
}

func TestFindUnverifiedByEmailSuccess(t *testing.T) {
	expectedUser := &User{
		ID:    1,
		Email: "haile@example.com",
	}

	repo := &fakeUserRepository{
		unverifiedUser: expectedUser,
	}

	service := NewService(repo)

	user, err := service.FindUnverifiedByEmail(
		context.Background(),
		" HAILE@EXAMPLE.COM ",
	)

	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	if user != expectedUser {
		t.Fatal("expected the matching unverified user")
	}
}
func TestFindUnverifiedByEmailNotFound(t *testing.T) {
	service := NewService(&fakeUserRepository{})

	user, err := service.FindUnverifiedByEmail(
		context.Background(),
		"unknown@example.com",
	)

	if err != nil {
		t.Fatalf("expected no error for unknown email, got %v", err)
	}

	if user != nil {
		t.Fatal("expected nil user for unknown email")
	}
}

func TestFindUnverifiedByEmailRejectsInvalidEmail(t *testing.T) {
	service := NewService(&fakeUserRepository{})

	_, err := service.FindUnverifiedByEmail(
		context.Background(),
		"invalid-email",
	)

	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput, got %v", err)
	}
}

func TestAuthenticateSuccess(t *testing.T) {
	password := "Correct-Horse-Battery!"

	hash, err := bcrypt.GenerateFromPassword(
		[]byte(password),
		bcrypt.DefaultCost,
	)
	if err != nil {
		t.Fatal(err)
	}

	verifiedAt := time.Now()

	expectedUser := &User{
		ID:              1,
		Email:           "haile@example.com",
		PasswordHash:    string(hash),
		EmailVerifiedAt: &verifiedAt,
	}

	service := NewService(&fakeUserRepository{
		user: expectedUser,
	})

	user, err := service.Authenticate(
		context.Background(),
		" HAILE@EXAMPLE.COM ",
		password,
	)

	if err != nil {
		t.Fatalf("expected authentication success, got %v", err)
	}

	if user.ID != expectedUser.ID {
		t.Fatalf("expected user ID %d, got %d", expectedUser.ID, user.ID)
	}
}

func TestAuthenticateRejectsUnknownEmail(t *testing.T) {
	service := NewService(&fakeUserRepository{})

	_, err := service.Authenticate(
		context.Background(),
		"unknown@example.com",
		"Correct-Horse-Battery!",
	)

	if !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected ErrInvalidCredentials, got %v", err)
	}
}

func TestAuthenticateRejectsWrongPassword(t *testing.T) {
	hash, err := bcrypt.GenerateFromPassword(
		[]byte("Correct-Horse-Battery!"),
		bcrypt.DefaultCost,
	)
	if err != nil {
		t.Fatal(err)
	}

	verifiedAt := time.Now()

	service := NewService(&fakeUserRepository{
		user: &User{
			ID:              1,
			Email:           "haile@example.com",
			PasswordHash:    string(hash),
			EmailVerifiedAt: &verifiedAt,
		},
	})

	_, err = service.Authenticate(
		context.Background(),
		"haile@example.com",
		"Wrong-Password-Here!",
	)

	if !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected ErrInvalidCredentials, got %v", err)
	}
}

func TestAuthenticateRejectsUnverifiedEmail(t *testing.T) {
	hash, err := bcrypt.GenerateFromPassword(
		[]byte("Correct-Horse-Battery!"),
		bcrypt.DefaultCost,
	)
	if err != nil {
		t.Fatal(err)
	}

	service := NewService(&fakeUserRepository{
		user: &User{
			ID:           1,
			Email:        "haile@example.com",
			PasswordHash: string(hash),
		},
	})

	_, err = service.Authenticate(
		context.Background(),
		"haile@example.com",
		"Correct-Horse-Battery!",
	)

	if !errors.Is(err, ErrEmailNotVerified) {
		t.Fatalf("expected ErrEmailNotVerified, got %v", err)
	}
}

func TestAuthenticateRejectsInvalidInput(t *testing.T) {
	service := NewService(&fakeUserRepository{})

	tests := []struct {
		name     string
		email    string
		password string
	}{
		{
			name:     "empty email",
			email:    "",
			password: "Correct-Horse-Battery!",
		},
		{
			name:     "invalid email",
			email:    "invalid-email",
			password: "Correct-Horse-Battery!",
		},
		{
			name:     "empty password",
			email:    "haile@example.com",
			password: "",
		},
		{
			name:     "password exceeding bcrypt limit",
			email:    "haile@example.com",
			password: strings.Repeat("a", 73),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := service.Authenticate(
				context.Background(),
				tt.email,
				tt.password,
			)

			if !errors.Is(err, ErrInvalidCredentials) {
				t.Fatalf("expected ErrInvalidCredentials, got %v", err)
			}
		})
	}
}
