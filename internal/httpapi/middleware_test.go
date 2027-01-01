package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"weather-service-be/internal/auth"
	"weather-service-be/internal/cache"
	"weather-service-be/internal/config"
	"weather-service-be/internal/store"
)

var (
	_ Authenticator = (*auth.Manager)(nil)
	_ Limiter       = (*cache.RateLimiter)(nil)
)

type fakeLimiter struct {
	allow bool
	retry time.Duration
	err   error
}

func (f fakeLimiter) Allow(context.Context, string) (bool, time.Duration, error) {
	return f.allow, f.retry, f.err
}

func newTestAuthManager(t *testing.T) *auth.Manager {
	t.Helper()
	m, err := auth.NewManager(config.AuthConfig{
		JWTSecret: strings.Repeat("k", 32),
		JWTTTL:    time.Hour,
		JWTIssuer: "weather-service-be",
		Username:  "admin",
		Password:  "secret-pass",
	})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestLoginHandler(t *testing.T) {
	srv := NewServerWithOptions(ServerOptions{Auth: newTestAuthManager(t)})

	t.Run("valid login returns bearer jwt", func(t *testing.T) {
		body := bytes.NewBufferString(`{"username":"admin","password":"secret-pass"}`)
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/v1/auth/login", body)
		srv.Handler().ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
		}
		var resp loginResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		if resp.TokenType != "Bearer" || resp.AccessToken == "" || resp.ExpiresIn != 3600 {
			t.Errorf("unexpected login response: %+v", resp)
		}
	})

	t.Run("invalid password returns 401", func(t *testing.T) {
		body := bytes.NewBufferString(`{"username":"admin","password":"nope"}`)
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/v1/auth/login", body)
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", rec.Code)
		}
	})

	t.Run("malformed json returns 400", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/v1/auth/login", bytes.NewBufferString(`{bad`))
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rec.Code)
		}
	})
}

func TestMiddleware_RequestIDAndCORS(t *testing.T) {
	srv := NewServerWithOptions(ServerOptions{AllowedOrigins: []string{"http://localhost:5173"}})

	// Generates request ID + sets CORS header for allowed origin
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	req.Header.Set("Origin", "http://localhost:5173")
	srv.Handler().ServeHTTP(rec, req)

	if rec.Header().Get("X-Request-ID") == "" {
		t.Error("expected generated X-Request-ID header")
	}
	if rec.Header().Get("Access-Control-Allow-Origin") != "http://localhost:5173" {
		t.Errorf("unexpected ACAO header: %q", rec.Header().Get("Access-Control-Allow-Origin"))
	}

	// Echoes provided request ID + blocks disallowed origin header
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodOptions, "/v1/locations", nil)
	req2.Header.Set("X-Request-ID", "req-123")
	req2.Header.Set("Origin", "https://evil.example")
	srv.Handler().ServeHTTP(rec2, req2)

	if rec2.Code != http.StatusNoContent {
		t.Errorf("OPTIONS status = %d, want 204", rec2.Code)
	}
	if rec2.Header().Get("X-Request-ID") != "req-123" {
		t.Errorf("X-Request-ID = %q, want req-123", rec2.Header().Get("X-Request-ID"))
	}
	if rec2.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Error("disallowed origin must not receive ACAO header")
	}
}

func TestAuthAndRateLimitMiddleware(t *testing.T) {
	mgr := newTestAuthManager(t)
	tok, _, err := mgr.IssueToken(store.DefaultProfileID)
	if err != nil {
		t.Fatal(err)
	}

	okHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"subject": SubjectFromContext(r.Context())})
	})

	// Missing token -> 401
	rec := httptest.NewRecorder()
	AuthMiddleware(mgr)(okHandler).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/test", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing token: status=%d, want 401", rec.Code)
	}

	// Valid token + rate limited -> 429 with Retry-After
	limited := AuthMiddleware(mgr)(RateLimitMiddleware(fakeLimiter{allow: false, retry: 12 * time.Second}, nil)(okHandler))
	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	rec = httptest.NewRecorder()
	limited.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "12" {
		t.Fatalf("rate limited: status=%d retry=%q", rec.Code, rec.Header().Get("Retry-After"))
	}

	// Redis error -> fails open (200)
	failOpen := AuthMiddleware(mgr)(RateLimitMiddleware(fakeLimiter{err: errors.New("redis down")}, nil)(okHandler))
	req = httptest.NewRequest(http.MethodGet, "/test", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	rec = httptest.NewRecorder()
	failOpen.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("fail open: status=%d, want 200", rec.Code)
	}
}
