package config

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
)

type AppConfig struct {
	Environment string
	BaseURL     string
}

func LoadAppConfig(environment, baseURL string) (AppConfig, error) {
	environment = strings.ToLower(strings.TrimSpace(environment))
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")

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

	if environment == "production" && parsedURL.Scheme != "https" {
		return AppConfig{}, errors.New(
			"APP_BASE_URL must use HTTPS in production",
		)
	}

	if environment == "development" &&
		parsedURL.Scheme != "http" &&
		parsedURL.Scheme != "https" {
		return AppConfig{}, errors.New(
			"APP_BASE_URL must use HTTP or HTTPS in development",
		)
	}

	if parsedURL.Scheme != "http" && parsedURL.Scheme != "https" {
		return AppConfig{}, errors.New(
			"APP_BASE_URL must use HTTP or HTTPS",
		)
	}

	return AppConfig{
		Environment: environment,
		BaseURL:     baseURL,
	}, nil
}
