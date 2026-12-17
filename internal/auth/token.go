package auth

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

var (
	ErrInvalidToken = errors.New("invalid or expired access token")
)

const (
	minJWTSecretBytes = 32
	maxTokenLifetime  = 24 * time.Hour
)

type TokenClaims struct {
	Email string `json:"email"`
	jwt.RegisteredClaims
}

type TokenManager struct {
	secret []byte
	issuer string
	ttl    time.Duration
}

func NewTokenManager(
	secret []byte,
	issuer string,
	ttl time.Duration,
) (*TokenManager, error) {
	issuer = strings.TrimSpace(issuer)

	if len(secret) < minJWTSecretBytes {
		return nil, errors.New("JWT secret must contain at least 32 bytes")
	}

	if issuer == "" {
		return nil, errors.New("JWT issuer is required")
	}

	if ttl <= 0 || ttl > maxTokenLifetime {
		return nil, errors.New("JWT lifetime must be between 1 nanosecond and 24 hours")
	}

	return &TokenManager{
		secret: append([]byte(nil), secret...),
		issuer: issuer,
		ttl:    ttl,
	}, nil
}

func (m *TokenManager) Issue(
	userID int64,
	email string,
) (string, time.Time, error) {
	if userID <= 0 {
		return "", time.Time{}, errors.New("invalid user ID")
	}

	email = strings.ToLower(strings.TrimSpace(email))

	if email == "" {
		return "", time.Time{}, errors.New("email is required")
	}

	now := time.Now().UTC()
	expiresAt := now.Add(m.ttl)

	claims := TokenClaims{
		Email: email,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    m.issuer,
			Subject:   strconv.FormatInt(userID, 10),
			IssuedAt:  jwt.NewNumericDate(now),
			NotBefore: jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(expiresAt),
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)

	signedToken, err := token.SignedString(m.secret)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("sign access token: %w", err)
	}

	return signedToken, expiresAt, nil
}

func (m *TokenManager) Validate(
	rawToken string,
) (*TokenClaims, error) {
	claims := &TokenClaims{}

	token, err := jwt.ParseWithClaims(
		rawToken,
		claims,
		func(token *jwt.Token) (any, error) {
			if token.Method != jwt.SigningMethodHS256 {
				return nil, ErrInvalidToken
			}

			return m.secret, nil
		},
		jwt.WithValidMethods([]string{
			jwt.SigningMethodHS256.Alg(),
		}),
		jwt.WithIssuer(m.issuer),
		jwt.WithExpirationRequired(),
		jwt.WithIssuedAt(),
		jwt.WithLeeway(30*time.Second),
	)

	if err != nil || token == nil || !token.Valid {
		return nil, ErrInvalidToken
	}

	userID, err := strconv.ParseInt(claims.Subject, 10, 64)
	if err != nil || userID <= 0 || claims.Email == "" {
		return nil, ErrInvalidToken
	}

	return claims, nil
}
