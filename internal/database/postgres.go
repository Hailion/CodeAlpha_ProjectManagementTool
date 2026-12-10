package database

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

func Connect(ctx context.Context) (*pgxpool.Pool, error) {
	host := os.Getenv("DB_HOST")
	port := os.Getenv("DB_PORT")
	user := os.Getenv("DB_USER")
	password := os.Getenv("DB_PASSWORD")
	name := os.Getenv("DB_NAME")

	sslmode := strings.TrimSpace(os.Getenv("DB_SSLMODE"))
	appEnv := strings.ToLower(strings.TrimSpace(os.Getenv("APP_ENV")))

	if host == "" || port == "" || user == "" || password == "" || name == "" {
		return nil, fmt.Errorf(
			"missing required database environment variables",
		)
	}

	if sslmode == "" {
		if appEnv == "production" {
			return nil, fmt.Errorf(
				"DB_SSLMODE must be explicitly configured in production",
			)
		}

		sslmode = "disable" // Local development only.
	}

	if appEnv == "production" &&
		(sslmode == "disable" ||
			sslmode == "allow" ||
			sslmode == "prefer") {
		return nil, fmt.Errorf(
			"DB_SSLMODE must require TLS in production (for example verify-full)",
		)
	}

	dsn := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(user, password),
		Host:   net.JoinHostPort(host, port),
		Path:   "/" + name,
	}

	query := dsn.Query()
	query.Set("sslmode", sslmode)
	dsn.RawQuery = query.Encode()

	pool, err := pgxpool.New(ctx, dsn.String())

	if err != nil {
		return nil, fmt.Errorf(
			"create PostgreSQL connection pool: %w",
			err,
		)
	}

	if err := pool.Ping(ctx); err != nil {
		pool.Close()

		return nil, fmt.Errorf(
			"connect to PostgreSQL: %w",
			err,
		)
	}

	return pool, nil
}
