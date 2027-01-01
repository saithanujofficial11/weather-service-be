package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"time"
)

// Pinger reports the readiness of a backing dependency such as Postgres or Redis.
type Pinger interface {
	Ping(ctx context.Context) error
}

// ReadinessChecks holds named dependency checks invoked by GET /readyz.
type ReadinessChecks struct {
	Postgres Pinger
	Redis    Pinger
}

// RequestMetrics records per-request HTTP count and latency.
type RequestMetrics interface {
	RecordHTTP(method, path string, status int, d time.Duration)
}

// ServerOptions configures optional dependencies and middleware for Server.
type ServerOptions struct {
	Checks         ReadinessChecks
	Logger         *slog.Logger
	Auth           Authenticator
	RateLimiter    Limiter
	Locations      LocationService
	Risks          RiskService
	Metrics        RequestMetrics
	MetricsHandler http.Handler
	AllowedOrigins []string
}

// Server owns the HTTP ServeMux and middleware chain for weather-service-be.
type Server struct {
	mux       *http.ServeMux
	handler   http.Handler
	checks    ReadinessChecks
	logger    *slog.Logger
	auth      Authenticator
	limiter   Limiter
	locations LocationService
	risks     RiskService
}

// NewServer constructs a Server and registers baseline health and readiness routes.
func NewServer(checks ReadinessChecks, logger *slog.Logger) *Server {
	return NewServerWithOptions(ServerOptions{Checks: checks, Logger: logger})
}

// NewServerWithOptions constructs a Server with auth, rate-limiting, and CORS middleware.
func NewServerWithOptions(opts ServerOptions) *Server {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	s := &Server{
		mux:       http.NewServeMux(),
		checks:    opts.Checks,
		logger:    logger,
		auth:      opts.Auth,
		limiter:   opts.RateLimiter,
		locations: opts.Locations,
		risks:     opts.Risks,
	}
	s.mux.HandleFunc("GET /healthz", s.handleHealthz)
	s.mux.HandleFunc("GET /readyz", s.handleReadyz)
	if opts.MetricsHandler != nil {
		s.mux.Handle("GET /metrics", opts.MetricsHandler)
	}
	if s.auth != nil {
		s.mux.HandleFunc("POST /v1/auth/login", s.handleLogin)
		protect := func(fn http.HandlerFunc) http.Handler {
			return AuthMiddleware(s.auth)(RateLimitMiddleware(s.limiter, logger)(fn))
		}
		if s.locations != nil {
			s.mux.Handle("POST /v1/locations", protect(s.handleCreateLocation))
			s.mux.Handle("GET /v1/locations", protect(s.handleListLocations))
		}
		if s.risks != nil {
			s.mux.Handle("GET /v1/locations/{id}/risk", protect(s.handleGetLocationRisk))
		}
	}

	var h http.Handler = s.mux
	h = CORSMiddleware(opts.AllowedOrigins)(h)
	h = LoggingMiddleware(logger)(h)
	if opts.Metrics != nil {
		h = MetricsMiddleware(opts.Metrics)(h)
	}
	h = RequestIDMiddleware(h)
	s.handler = h
	return s
}

// Handler returns the root http.Handler wrapped with global middleware.
func (s *Server) Handler() http.Handler {
	return s.handler
}

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleReadyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()

	deps := map[string]string{}
	ready := true

	check := func(name string, p Pinger) {
		if p == nil {
			deps[name] = "unconfigured"
			ready = false
			return
		}
		if err := p.Ping(ctx); err != nil {
			s.logger.WarnContext(ctx, "readiness check failed", "dependency", name, "error", err)
			deps[name] = "unavailable"
			ready = false
			return
		}
		deps[name] = "ok"
	}

	check("postgres", s.checks.Postgres)
	check("redis", s.checks.Redis)

	status := http.StatusOK
	overall := "ready"
	if !ready {
		status = http.StatusServiceUnavailable
		overall = "not_ready"
	}
	writeJSON(w, status, map[string]any{
		"status":       overall,
		"dependencies": deps,
	})
}
