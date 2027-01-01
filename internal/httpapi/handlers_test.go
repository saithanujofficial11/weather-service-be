package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"weather-service-be/internal/domain"
	"weather-service-be/internal/service"
	"weather-service-be/internal/store"
)

var (
	_ LocationService = (*service.LocationService)(nil)
	_ RiskService     = (*service.RiskService)(nil)
)

type fakeLocationSvc struct {
	createFn func(ctx context.Context, profileID string, in service.CreateLocationInput) (domain.Location, error)
	listFn   func(ctx context.Context, profileID string) ([]domain.Location, error)
}

func (f fakeLocationSvc) CreateLocation(ctx context.Context, profileID string, in service.CreateLocationInput) (domain.Location, error) {
	return f.createFn(ctx, profileID, in)
}

func (f fakeLocationSvc) ListLocations(ctx context.Context, profileID string) ([]domain.Location, error) {
	return f.listFn(ctx, profileID)
}

type fakeRiskSvc struct {
	getFn func(ctx context.Context, profileID, locationID string) (domain.LocationRiskResponse, error)
}

func (f fakeRiskSvc) GetLocationRisk(ctx context.Context, profileID, locationID string) (domain.LocationRiskResponse, error) {
	return f.getFn(ctx, profileID, locationID)
}

func TestLocationsAndRiskHandlers(t *testing.T) {
	authMgr := newTestAuthManager(t)
	token, _, err := authMgr.IssueToken(store.DefaultProfileID)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)

	newReq := func(method, target, body string) *http.Request {
		req := httptest.NewRequest(method, target, bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer "+token)
		return req
	}

	t.Run("POST /v1/locations returns 201 on valid consented request", func(t *testing.T) {
		srv := NewServerWithOptions(ServerOptions{
			Auth: authMgr,
			Locations: fakeLocationSvc{
				createFn: func(_ context.Context, pid string, in service.CreateLocationInput) (domain.Location, error) {
					if pid != store.DefaultProfileID || !in.Consent {
						t.Errorf("unexpected pid=%q consent=%v", pid, in.Consent)
					}
					return domain.Location{ID: "loc-1", ProfileID: pid, Name: in.Name, Latitude: in.Latitude, Longitude: in.Longitude, CreatedAt: now}, nil
				},
			},
		})
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, newReq(http.MethodPost, "/v1/locations", `{"name":"Home","latitude":17.385,"longitude":78.4867,"consent":true}`))
		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d, want 201 (body=%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("POST /v1/locations enforces auth (401), bad json (400), and consent (403)", func(t *testing.T) {
		srv := NewServerWithOptions(ServerOptions{
			Auth: authMgr,
			Locations: fakeLocationSvc{
				createFn: func(context.Context, string, service.CreateLocationInput) (domain.Location, error) {
					return domain.Location{}, domain.ErrConsentRequired
				},
			},
		})

		// 401
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/locations", bytes.NewBufferString(`{}`)))
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("no auth: status=%d, want 401", rec.Code)
		}

		// 400
		rec = httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, newReq(http.MethodPost, "/v1/locations", `{"bad":`))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("bad json: status=%d, want 400", rec.Code)
		}

		// 403
		rec = httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, newReq(http.MethodPost, "/v1/locations", `{"name":"Home","latitude":17.38,"longitude":78.48,"consent":false}`))
		if rec.Code != http.StatusForbidden {
			t.Errorf("no consent: status=%d, want 403", rec.Code)
		}
	})

	t.Run("GET /v1/locations returns 200 empty array when none exist", func(t *testing.T) {
		srv := NewServerWithOptions(ServerOptions{
			Auth: authMgr,
			Locations: fakeLocationSvc{
				listFn: func(context.Context, string) ([]domain.Location, error) { return nil, nil },
			},
		})
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, newReq(http.MethodGet, "/v1/locations", ""))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		var out []domain.Location
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out == nil || len(out) != 0 {
			t.Errorf("expected empty JSON array, got %q (err=%v)", rec.Body.String(), err)
		}
	})

	t.Run("GET /v1/locations/{id}/risk handles 200, 404, 429, and 503 unknown payload", func(t *testing.T) {
		// 200
		hi := 38.2
		srv := NewServerWithOptions(ServerOptions{
			Auth: authMgr,
			Risks: fakeRiskSvc{
				getFn: func(_ context.Context, _, id string) (domain.LocationRiskResponse, error) {
					if id == "missing" {
						return domain.LocationRiskResponse{}, domain.ErrNotFound
					}
					if id == "down" {
						return domain.LocationRiskResponse{
							LocationID:  id,
							FetchedAt:   now,
							RuleVersion: "v1",
							Current:     domain.NewUnknownReading(id, now, "", now, "v1"),
						}, fmt.Errorf("%w: timeout", domain.ErrProviderUnavailable)
					}
					return domain.LocationRiskResponse{
						LocationID:  id,
						Source:      "stub-fixture",
						FetchedAt:   now,
						RuleVersion: "v1",
						CacheStatus: domain.CacheMiss,
						Current:     domain.RiskReading{LocationID: id, HeatIndexC: &hi, Level: domain.RiskHigh},
					}, nil
				},
			},
		})

		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, newReq(http.MethodGet, "/v1/locations/loc-1/risk", ""))
		if rec.Code != http.StatusOK {
			t.Fatalf("200 case: status=%d body=%s", rec.Code, rec.Body.String())
		}

		// 404
		rec = httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, newReq(http.MethodGet, "/v1/locations/missing/risk", ""))
		if rec.Code != http.StatusNotFound {
			t.Errorf("404 case: status=%d, want 404", rec.Code)
		}

		// 503 with unknown risk level + provider_unavailable error envelope
		rec = httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, newReq(http.MethodGet, "/v1/locations/down/risk", ""))
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("503 case: status=%d, want 503", rec.Code)
		}
		var payload riskUnavailablePayload
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatal(err)
		}
		if payload.Current.Level != domain.RiskUnknown || payload.Error.Code != "provider_unavailable" {
			t.Errorf("unexpected 503 payload: %+v", payload)
		}

		// 429 rate limited
		rlSrv := NewServerWithOptions(ServerOptions{
			Auth:        authMgr,
			RateLimiter: fakeLimiter{allow: false, retry: 30 * time.Second},
			Risks: fakeRiskSvc{
				getFn: func(context.Context, string, string) (domain.LocationRiskResponse, error) {
					t.Error("risk service must not run when rate limited")
					return domain.LocationRiskResponse{}, nil
				},
			},
		})
		rec = httptest.NewRecorder()
		rlSrv.Handler().ServeHTTP(rec, newReq(http.MethodGet, "/v1/locations/loc-1/risk", ""))
		if rec.Code != http.StatusTooManyRequests {
			t.Errorf("429 case: status=%d, want 429", rec.Code)
		}
	})
}
