package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

type AppConfig struct {
	Environment         string
	BaseURL             string
	RateLimitSecret     []byte
	OutboxEncryptionKey []byte
}

func LoadAppConfig(
	environment string,
	baseURL string,
	rateLimitSecret string,
	outboxEncryptionKey string,
) (AppConfig, error) {
	environment = strings.ToLower(strings.TrimSpace(environment))
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	rateLimitSecret = strings.TrimSpace(rateLimitSecret)
	outboxEncryptionKey = strings.TrimSpace(outboxEncryptionKey)

	if environment != "development" && environment != "production" {
		return AppConfig{}, errors.New(
			"APP_ENV must be either development or production",
		)
	}

	if baseURL == "" {
		return AppConfig{}, errors.New("APP_BASE_URL is required")
	}

	parsedURL, err := url.Parse(baseURL)
	if err != nil {
		return AppConfig{}, fmt.Errorf("invalid APP_BASE_URL: %w", err)
	}

	if parsedURL.Hostname() == "" {
		return AppConfig{}, errors.New("APP_BASE_URL must include a hostname")
	}

	if parsedURL.User != nil {
		return AppConfig{}, errors.New("APP_BASE_URL must not contain credentials")
	}

	if parsedURL.RawQuery != "" || parsedURL.Fragment != "" {
		return AppConfig{}, errors.New(
			"APP_BASE_URL must not contain a query or fragment",
		)
	}

	if parsedURL.Path != "" {
		return AppConfig{}, errors.New(
			"APP_BASE_URL must not contain a path",
		)
	}

	if environment == "production" && parsedURL.Scheme != "https" {
		return AppConfig{}, errors.New(
			"APP_BASE_URL must use HTTPS in production",
		)
	}

	if parsedURL.Scheme != "http" && parsedURL.Scheme != "https" {
		return AppConfig{}, errors.New(
			"APP_BASE_URL must use HTTP or HTTPS",
		)
	}

	decodedSecret, err := base64.StdEncoding.DecodeString(rateLimitSecret)
	if err != nil {
		return AppConfig{}, errors.New(
			"RATE_LIMIT_SECRET must be valid Base64",
		)
	}

	if len(decodedSecret) != 32 {
		return AppConfig{}, errors.New(
			"RATE_LIMIT_SECRET must decode to exactly 32 bytes",
		)
	}

	decodedEncryptionKey, err := base64.StdEncoding.DecodeString(
		outboxEncryptionKey,
	)
	if err != nil {
		return AppConfig{}, errors.New(
			"OUTBOX_ENCRYPTION_KEY must be valid Base64",
		)
	}

	if len(decodedEncryptionKey) != 32 {
		return AppConfig{}, errors.New(
			"OUTBOX_ENCRYPTION_KEY must decode to exactly 32 bytes",
		)
	}

	return AppConfig{
		Environment:         environment,
		BaseURL:             baseURL,
		RateLimitSecret:     decodedSecret,
		OutboxEncryptionKey: decodedEncryptionKey,
	}, nil
}
