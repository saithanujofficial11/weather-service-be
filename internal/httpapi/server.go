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

// Server owns the HTTP ServeMux and routes for weather-service-be.
type Server struct {
	mux    *http.ServeMux
	checks ReadinessChecks
	logger *slog.Logger
}

// NewServer constructs a Server and registers baseline health and readiness routes.
func NewServer(checks ReadinessChecks, logger *slog.Logger) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	s := &Server{
		mux:    http.NewServeMux(),
		checks: checks,
		logger: logger,
	}
	s.mux.HandleFunc("GET /healthz", s.handleHealthz)
	s.mux.HandleFunc("GET /readyz", s.handleReadyz)
	return s
}

// Handler returns the root http.Handler for the server.
func (s *Server) Handler() http.Handler {
	return s.mux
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
