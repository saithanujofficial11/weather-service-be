package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	EnvDevelopment = "development"
	EnvStaging     = "staging"
	EnvProduction  = "production"

	ProviderStub = "stub"
	ProviderHTTP = "http"

	minJWTSecretLen = 32
)

// Config holds all runtime configuration loaded from environment variables.
type Config struct {
	AppEnv   string
	LogLevel string

	HTTP     HTTPConfig
	Postgres PostgresConfig
	Redis    RedisConfig
	Provider ProviderConfig
	Risk     RiskConfig
	Rate     RateLimitConfig
	Auth     AuthConfig
}

type HTTPConfig struct {
	Addr               string
	ReadTimeout        time.Duration
	WriteTimeout       time.Duration
	IdleTimeout        time.Duration
	ShutdownTimeout    time.Duration
	CORSAllowedOrigins []string
}

type PostgresConfig struct {
	DSN string
}

type RedisConfig struct {
	Addr     string
	Password string
	DB       int
	CacheTTL time.Duration
}

type ProviderConfig struct {
	Mode         string
	BaseURL      string
	APIKey       string
	Timeout      time.Duration
	MaxRetries   int
	RetryBackoff time.Duration
	MaxDataAge   time.Duration
}

type RiskConfig struct {
	RuleVersion string
}

type RateLimitConfig struct {
	Requests int
	Window   time.Duration
}

type AuthConfig struct {
	JWTSecret string
	JWTTTL    time.Duration
	JWTIssuer string
	Username  string
	Password  string
}

// Load reads configuration from the process environment, applies defaults,
// and validates the resulting configuration.
func Load() (Config, error) {
	return LoadFrom(os.LookupEnv)
}

// LoadFrom reads configuration using the supplied lookup function.
// Accepting lookup makes unit testing deterministic without mutating global env state.
func LoadFrom(lookup func(string) (string, bool)) (Config, error) {
	var errs []error

	getString := func(key, def string) string {
		if v, ok := lookup(key); ok {
			return strings.TrimSpace(v)
		}
		return def
	}

	getInt := func(key string, def int) int {
		v, ok := lookup(key)
		if !ok || strings.TrimSpace(v) == "" {
			return def
		}
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: invalid integer %q: %w", key, v, err))
			return def
		}
		return n
	}

	getDuration := func(key string, def time.Duration) time.Duration {
		v, ok := lookup(key)
		if !ok || strings.TrimSpace(v) == "" {
			return def
		}
		d, err := time.ParseDuration(strings.TrimSpace(v))
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: invalid duration %q: %w", key, v, err))
			return def
		}
		return d
	}

	getCSV := func(key string, def []string) []string {
		v, ok := lookup(key)
		if !ok || strings.TrimSpace(v) == "" {
			return def
		}
		parts := strings.Split(v, ",")
		out := make([]string, 0, len(parts))
		for _, p := range parts {
			if trimmed := strings.TrimSpace(p); trimmed != "" {
				out = append(out, trimmed)
			}
		}
		return out
	}

	cfg := Config{
		AppEnv:   strings.ToLower(getString("APP_ENV", EnvDevelopment)),
		LogLevel: strings.ToLower(getString("LOG_LEVEL", "info")),
		HTTP: HTTPConfig{
			Addr:               getString("HTTP_ADDR", ":8080"),
			ReadTimeout:        getDuration("HTTP_READ_TIMEOUT", 5*time.Second),
			WriteTimeout:       getDuration("HTTP_WRITE_TIMEOUT", 10*time.Second),
			IdleTimeout:        getDuration("HTTP_IDLE_TIMEOUT", 60*time.Second),
			ShutdownTimeout:    getDuration("HTTP_SHUTDOWN_TIMEOUT", 10*time.Second),
			CORSAllowedOrigins: getCSV("CORS_ALLOWED_ORIGINS", []string{"http://localhost:5173"}),
		},
		Postgres: PostgresConfig{
			DSN: getString("POSTGRES_DSN", "postgres://postgres:postgres@localhost:5432/weather?sslmode=disable"),
		},
		Redis: RedisConfig{
			Addr:     getString("REDIS_ADDR", "localhost:6379"),
			Password: getString("REDIS_PASSWORD", ""),
			DB:       getInt("REDIS_DB", 0),
			CacheTTL: getDuration("CACHE_TTL", 5*time.Minute),
		},
		Provider: ProviderConfig{
			Mode:         strings.ToLower(getString("WEATHER_PROVIDER", ProviderStub)),
			BaseURL:      getString("WEATHER_PROVIDER_BASE_URL", ""),
			APIKey:       getString("WEATHER_PROVIDER_API_KEY", ""),
			Timeout:      getDuration("WEATHER_PROVIDER_TIMEOUT", 3*time.Second),
			MaxRetries:   getInt("WEATHER_PROVIDER_MAX_RETRIES", 2),
			RetryBackoff: getDuration("WEATHER_PROVIDER_RETRY_BACKOFF", 200*time.Millisecond),
			MaxDataAge:   getDuration("WEATHER_MAX_DATA_AGE", 15*time.Minute),
		},
		Risk: RiskConfig{
			RuleVersion: getString("RISK_RULE_VERSION", "v1"),
		},
		Rate: RateLimitConfig{
			Requests: getInt("RATE_LIMIT_REQUESTS", 60),
			Window:   getDuration("RATE_LIMIT_WINDOW", time.Minute),
		},
		Auth: AuthConfig{
			JWTSecret: getString("AUTH_JWT_SECRET", ""),
			JWTTTL:    getDuration("AUTH_JWT_TTL", 24*time.Hour),
			JWTIssuer: getString("AUTH_JWT_ISSUER", "weather-service-be"),
			Username:  getString("AUTH_USERNAME", ""),
			Password:  getString("AUTH_PASSWORD", ""),
		},
	}

	if err := cfg.Validate(); err != nil {
		errs = append(errs, err)
	}

	if len(errs) > 0 {
		return Config{}, errors.Join(errs...)
	}

	return cfg, nil
}

// Validate checks semantic invariants across the loaded configuration.
func (c Config) Validate() error {
	var errs []error

	switch c.AppEnv {
	case EnvDevelopment, EnvStaging, EnvProduction:
	default:
		errs = append(errs, fmt.Errorf("APP_ENV: unsupported value %q", c.AppEnv))
	}

	switch c.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		errs = append(errs, fmt.Errorf("LOG_LEVEL: unsupported value %q", c.LogLevel))
	}

	if c.HTTP.Addr == "" {
		errs = append(errs, errors.New("HTTP_ADDR: must not be empty"))
	}
	if c.HTTP.ReadTimeout <= 0 {
		errs = append(errs, errors.New("HTTP_READ_TIMEOUT: must be positive"))
	}
	if c.HTTP.WriteTimeout <= 0 {
		errs = append(errs, errors.New("HTTP_WRITE_TIMEOUT: must be positive"))
	}
	if c.HTTP.IdleTimeout <= 0 {
		errs = append(errs, errors.New("HTTP_IDLE_TIMEOUT: must be positive"))
	}
	if c.HTTP.ShutdownTimeout <= 0 {
		errs = append(errs, errors.New("HTTP_SHUTDOWN_TIMEOUT: must be positive"))
	}

	if c.Postgres.DSN == "" {
		errs = append(errs, errors.New("POSTGRES_DSN: must not be empty"))
	}

	if c.Redis.Addr == "" {
		errs = append(errs, errors.New("REDIS_ADDR: must not be empty"))
	}
	if c.Redis.DB < 0 {
		errs = append(errs, errors.New("REDIS_DB: must be non-negative"))
	}
	if c.Redis.CacheTTL <= 0 {
		errs = append(errs, errors.New("CACHE_TTL: must be positive"))
	}

	switch c.Provider.Mode {
	case ProviderStub:
	case ProviderHTTP:
		if c.Provider.BaseURL == "" {
			errs = append(errs, errors.New("WEATHER_PROVIDER_BASE_URL: required when WEATHER_PROVIDER=http"))
		}
	default:
		errs = append(errs, fmt.Errorf("WEATHER_PROVIDER: unsupported mode %q (want %q or %q)", c.Provider.Mode, ProviderStub, ProviderHTTP))
	}

	if c.Provider.Timeout <= 0 {
		errs = append(errs, errors.New("WEATHER_PROVIDER_TIMEOUT: must be positive"))
	}
	if c.Provider.MaxRetries < 0 {
		errs = append(errs, errors.New("WEATHER_PROVIDER_MAX_RETRIES: must be non-negative"))
	}
	if c.Provider.RetryBackoff < 0 {
		errs = append(errs, errors.New("WEATHER_PROVIDER_RETRY_BACKOFF: must be non-negative"))
	}
	if c.Provider.MaxDataAge <= 0 {
		errs = append(errs, errors.New("WEATHER_MAX_DATA_AGE: must be positive"))
	}

	if c.Risk.RuleVersion == "" {
		errs = append(errs, errors.New("RISK_RULE_VERSION: must not be empty"))
	}

	if c.Rate.Requests <= 0 {
		errs = append(errs, errors.New("RATE_LIMIT_REQUESTS: must be positive"))
	}
	if c.Rate.Window <= 0 {
		errs = append(errs, errors.New("RATE_LIMIT_WINDOW: must be positive"))
	}

	if len(c.Auth.JWTSecret) < minJWTSecretLen {
		errs = append(errs, fmt.Errorf("AUTH_JWT_SECRET: must be at least %d characters", minJWTSecretLen))
	}
	if c.Auth.JWTTTL <= 0 {
		errs = append(errs, errors.New("AUTH_JWT_TTL: must be positive"))
	}
	if c.Auth.JWTIssuer == "" {
		errs = append(errs, errors.New("AUTH_JWT_ISSUER: must not be empty"))
	}
	if c.Auth.Username == "" {
		errs = append(errs, errors.New("AUTH_USERNAME: must not be empty"))
	}
	if c.Auth.Password == "" {
		errs = append(errs, errors.New("AUTH_PASSWORD: must not be empty"))
	}

	return errors.Join(errs...)
}
