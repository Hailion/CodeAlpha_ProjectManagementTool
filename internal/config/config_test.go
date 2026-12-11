package config

import "testing"

func TestLoadAppConfig(t *testing.T) {
	tests := []struct {
		name        string
		environment string
		baseURL     string
		wantError   bool
		wantBaseURL string
	}{
		{
			name:        "development HTTP",
			environment: "development",
			baseURL:     "http://localhost:8080",
			wantBaseURL: "http://localhost:8080",
		},
		{
			name:        "production HTTPS",
			environment: "production",
			baseURL:     "https://api.example.com",
			wantBaseURL: "https://api.example.com",
		},
		{
			name:        "normalizes environment and trailing slash",
			environment: " PRODUCTION ",
			baseURL:     "https://api.example.com/",
			wantBaseURL: "https://api.example.com",
		},
		{
			name:        "rejects unsupported environment",
			environment: "staging",
			baseURL:     "https://api.example.com",
			wantError:   true,
		},
		{
			name:        "rejects empty base URL",
			environment: "development",
			baseURL:     "",
			wantError:   true,
		},
		{
			name:        "rejects relative URL",
			environment: "development",
			baseURL:     "/api",
			wantError:   true,
		},
		{
			name:        "rejects production HTTP",
			environment: "production",
			baseURL:     "http://api.example.com",
			wantError:   true,
		},
		{
			name:        "rejects unsupported scheme",
			environment: "development",
			baseURL:     "ftp://api.example.com",
			wantError:   true,
		},
		{
			name:        "rejects URL credentials",
			environment: "development",
			baseURL:     "http://user:pass@localhost:8080",
			wantError:   true,
		},
		{
			name:        "rejects query parameters",
			environment: "development",
			baseURL:     "http://localhost:8080?token=abc",
			wantError:   true,
		},
		{
			name:        "rejects URL fragment",
			environment: "development",
			baseURL:     "http://localhost:8080#section",
			wantError:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := LoadAppConfig(tt.environment, tt.baseURL)

			if tt.wantError {
				if err == nil {
					t.Fatal("expected an error, got nil")
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if got.Environment != "development" &&
				got.Environment != "production" {
				t.Errorf("unexpected environment: %q", got.Environment)
			}

			if got.BaseURL != tt.wantBaseURL {
				t.Errorf(
					"BaseURL = %q, want %q",
					got.BaseURL,
					tt.wantBaseURL,
				)
			}
		})
	}
}
