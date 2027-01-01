package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"weather-service-be/internal/domain"
)

type fakePinger struct{ err error }

func (f fakePinger) Ping(context.Context) error { return f.err }

func TestHealthz(t *testing.T) {
	srv := NewServer(ReadinessChecks{}, nil)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)

	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["status"] != "ok" {
		t.Errorf("status body = %q, want ok", body["status"])
	}
}

func TestReadyz(t *testing.T) {
	tests := []struct {
		name     string
		checks   ReadinessChecks
		wantCode int
		wantStat string
	}{
		{
			name:     "all dependencies ready",
			checks:   ReadinessChecks{Postgres: fakePinger{}, Redis: fakePinger{}},
			wantCode: http.StatusOK,
			wantStat: "ready",
		},
		{
			name:     "postgres unavailable",
			checks:   ReadinessChecks{Postgres: fakePinger{err: errors.New("down")}, Redis: fakePinger{}},
			wantCode: http.StatusServiceUnavailable,
			wantStat: "not_ready",
		},
		{
			name:     "redis unconfigured",
			checks:   ReadinessChecks{Postgres: fakePinger{}},
			wantCode: http.StatusServiceUnavailable,
			wantStat: "not_ready",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := NewServer(tc.checks, nil)
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/readyz", nil)

			srv.Handler().ServeHTTP(rec, req)
			if rec.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d (body=%s)", rec.Code, tc.wantCode, rec.Body.String())
			}
			var body map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if body["status"] != tc.wantStat {
				t.Errorf("body status = %v, want %s", body["status"], tc.wantStat)
			}
		})
	}
}

func TestMapDomainError(t *testing.T) {
	tests := []struct {
		err      error
		wantCode int
		wantKey  string
	}{
		{domain.ErrInvalidInput, http.StatusBadRequest, "invalid_input"},
		{domain.ErrUnauthorized, http.StatusUnauthorized, "unauthorized"},
		{domain.ErrConsentRequired, http.StatusForbidden, "consent_required"},
		{domain.ErrNotFound, http.StatusNotFound, "not_found"},
		{domain.ErrRateLimited, http.StatusTooManyRequests, "rate_limited"},
		{domain.ErrProviderUnavailable, http.StatusServiceUnavailable, "provider_unavailable"},
		{errors.New("secret detail"), http.StatusInternalServerError, "internal_error"},
	}
	for _, tc := range tests {
		status, key, msg := mapDomainError(tc.err)
		if status != tc.wantCode || key != tc.wantKey {
			t.Errorf("%v -> (%d, %q), want (%d, %q)", tc.err, status, key, tc.wantCode, tc.wantKey)
		}
		if tc.wantCode == http.StatusInternalServerError && msg == "secret detail" {
			t.Error("internal errors must not leak raw error text")
		}
	}
}
