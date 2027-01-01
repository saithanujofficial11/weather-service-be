package obs

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestMetrics_RenderAndHandler(t *testing.T) {
	m := NewMetrics()
	m.RecordHTTP(http.MethodGet, "/healthz", http.StatusOK, 12*time.Millisecond)
	m.RecordHTTP(http.MethodGet, "/v1/locations/{id}/risk", http.StatusOK, 180*time.Millisecond)
	m.RecordCacheEvent("hit")
	m.RecordCacheEvent("miss")
	m.RecordCacheEvent("unavailable")
	m.RecordProviderFetch(45*time.Millisecond, nil)
	m.RecordProviderFetch(2*time.Second, errors.New("timeout"))
	m.RecordDataAge(90 * time.Second)

	rec := httptest.NewRecorder()
	m.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain; version=0.0.4") {
		t.Errorf("unexpected Content-Type: %q", ct)
	}

	body := rec.Body.String()
	checks := []string{
		`weather_http_requests_total{method="GET",path="/healthz",status="200"} 1`,
		`weather_http_request_duration_seconds_bucket{le="0.3"} 2`,
		`weather_http_request_duration_seconds_count 2`,
		`weather_cache_events_total{status="hit"} 1`,
		`weather_cache_events_total{status="miss"} 1`,
		`weather_cache_events_total{status="unavailable"} 1`,
		`weather_provider_fetch_total{outcome="ok"} 1`,
		`weather_provider_fetch_total{outcome="error"} 1`,
		`weather_provider_fetch_duration_seconds_count 2`,
		`weather_forecast_data_age_seconds 90.000`,
	}
	for _, want := range checks {
		if !strings.Contains(body, want) {
			t.Errorf("metrics output missing %q\nfull output:\n%s", want, body)
		}
	}
}
