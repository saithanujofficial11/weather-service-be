package config

import (
	"strings"
	"testing"
	"time"
)

func mapLookup(m map[string]string) func(string) (string, bool) {
	return func(key string) (string, bool) {
		v, ok := m[key]
		return v, ok
	}
}

func baseValidEnv() map[string]string {
	return map[string]string{
		"AUTH_JWT_SECRET": "0123456789abcdef0123456789abcdef",
		"AUTH_USERNAME":   "admin",
		"AUTH_PASSWORD":   "secret-password",
	}
}

func TestLoadFrom_Defaults(t *testing.T) {
	cfg, err := LoadFrom(mapLookup(baseValidEnv()))
	if err != nil {
		t.Fatalf("expected valid default config, got error: %v", err)
	}

	if cfg.AppEnv != EnvDevelopment {
		t.Errorf("AppEnv = %q, want %q", cfg.AppEnv, EnvDevelopment)
	}
	if cfg.HTTP.Addr != ":8080" {
		t.Errorf("HTTP.Addr = %q, want %q", cfg.HTTP.Addr, ":8080")
	}
	if cfg.Redis.CacheTTL != 5*time.Minute {
		t.Errorf("Redis.CacheTTL = %s, want %s", cfg.Redis.CacheTTL, 5*time.Minute)
	}
	if cfg.Provider.Mode != ProviderStub {
		t.Errorf("Provider.Mode = %q, want %q", cfg.Provider.Mode, ProviderStub)
	}
	if cfg.Provider.MaxRetries != 2 {
		t.Errorf("Provider.MaxRetries = %d, want 2", cfg.Provider.MaxRetries)
	}
	if cfg.Risk.RuleVersion != "v1" {
		t.Errorf("Risk.RuleVersion = %q, want %q", cfg.Risk.RuleVersion, "v1")
	}
	if cfg.Rate.Requests != 60 || cfg.Rate.Window != time.Minute {
		t.Errorf("Rate = (%d, %s), want (60, 1m0s)", cfg.Rate.Requests, cfg.Rate.Window)
	}
}

func TestLoadFrom_Overrides(t *testing.T) {
	env := baseValidEnv()
	env["APP_ENV"] = "PRODUCTION"
	env["LOG_LEVEL"] = "WARN"
	env["HTTP_ADDR"] = "127.0.0.1:9090"
	env["CORS_ALLOWED_ORIGINS"] = "https://app.example.com, https://admin.example.com "
	env["REDIS_DB"] = "2"
	env["CACHE_TTL"] = "3m"
	env["WEATHER_PROVIDER"] = "http"
	env["WEATHER_PROVIDER_BASE_URL"] = "https://api.weather.example"
	env["WEATHER_PROVIDER_MAX_RETRIES"] = "0"
	env["RISK_RULE_VERSION"] = "v2"

	cfg, err := LoadFrom(mapLookup(env))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if cfg.AppEnv != EnvProduction {
		t.Errorf("AppEnv = %q, want %q", cfg.AppEnv, EnvProduction)
	}
	if cfg.LogLevel != "warn" {
		t.Errorf("LogLevel = %q, want %q", cfg.LogLevel, "warn")
	}
	if cfg.HTTP.Addr != "127.0.0.1:9090" {
		t.Errorf("HTTP.Addr = %q, want %q", cfg.HTTP.Addr, "127.0.0.1:9090")
	}
	if len(cfg.HTTP.CORSAllowedOrigins) != 2 ||
		cfg.HTTP.CORSAllowedOrigins[0] != "https://app.example.com" ||
		cfg.HTTP.CORSAllowedOrigins[1] != "https://admin.example.com" {
		t.Errorf("CORSAllowedOrigins = %#v", cfg.HTTP.CORSAllowedOrigins)
	}
	if cfg.Redis.DB != 2 {
		t.Errorf("Redis.DB = %d, want 2", cfg.Redis.DB)
	}
	if cfg.Redis.CacheTTL != 3*time.Minute {
		t.Errorf("Redis.CacheTTL = %s, want 3m", cfg.Redis.CacheTTL)
	}
	if cfg.Provider.Mode != ProviderHTTP || cfg.Provider.MaxRetries != 0 {
		t.Errorf("Provider = (%q, %d), want (http, 0)", cfg.Provider.Mode, cfg.Provider.MaxRetries)
	}
	if cfg.Risk.RuleVersion != "v2" {
		t.Errorf("Risk.RuleVersion = %q, want v2", cfg.Risk.RuleVersion)
	}
}

func TestLoadFrom_ValidationErrors(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(map[string]string)
		wantErr string
	}{
		{
			name:    "missing auth secret",
			mutate:  func(m map[string]string) { delete(m, "AUTH_JWT_SECRET") },
			wantErr: "AUTH_JWT_SECRET",
		},
		{
			name:    "short auth secret",
			mutate:  func(m map[string]string) { m["AUTH_JWT_SECRET"] = "too-short" },
			wantErr: "AUTH_JWT_SECRET",
		},
		{
			name:    "missing username",
			mutate:  func(m map[string]string) { delete(m, "AUTH_USERNAME") },
			wantErr: "AUTH_USERNAME",
		},
		{
			name:    "http provider requires base url",
			mutate:  func(m map[string]string) { m["WEATHER_PROVIDER"] = "http" },
			wantErr: "WEATHER_PROVIDER_BASE_URL",
		},
		{
			name:    "invalid provider mode",
			mutate:  func(m map[string]string) { m["WEATHER_PROVIDER"] = "ftp" },
			wantErr: "WEATHER_PROVIDER",
		},
		{
			name:    "invalid duration parse error",
			mutate:  func(m map[string]string) { m["CACHE_TTL"] = "not-a-duration" },
			wantErr: "CACHE_TTL",
		},
		{
			name:    "invalid redis db int",
			mutate:  func(m map[string]string) { m["REDIS_DB"] = "abc" },
			wantErr: "REDIS_DB",
		},
		{
			name:    "negative retries",
			mutate:  func(m map[string]string) { m["WEATHER_PROVIDER_MAX_RETRIES"] = "-1" },
			wantErr: "WEATHER_PROVIDER_MAX_RETRIES",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			env := baseValidEnv()
			tc.mutate(env)

			_, err := LoadFrom(mapLookup(env))
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got: %v", tc.wantErr, err)
			}
		})
	}
}
