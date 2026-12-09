package users

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
)

type fakeUserRepository struct {
	user      *User
	createErr error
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
		"SecurePass123",
	)

	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	if user.FirstName != "Haileamlak" {
		t.Errorf("expected trimmed first name, got %q", user.FirstName)
	}

	if user.Email != "haile@example.com" {
		t.Errorf("expected normalized email, got %q", user.Email)
	}

	if user.PasswordHash == "SecurePass123" {
		t.Error("password must not be stored as plain text")
	}

	if err := bcrypt.CompareHashAndPassword(
		[]byte(user.PasswordHash),
		[]byte("SecurePass123"),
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
			password:  "SecurePass123",
		},
		{
			name:      "invalid email",
			firstName: "Haileamlak",
			lastName:  "Gashaw",
			email:     "invalid-email",
			password:  "SecurePass123",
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
		"SecurePass123",
	)

	if !errors.Is(err, ErrEmailAlreadyExists) {
		t.Errorf("expected ErrEmailAlreadyExists, got %v", err)
	}
}
