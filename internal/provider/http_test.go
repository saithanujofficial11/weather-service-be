package provider

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"weather-service-be/internal/domain"
)

func TestNewHTTPProvider_Validation(t *testing.T) {
	for _, bad := range []string{"", "ftp://example.com", "not-a-url"} {
		if _, err := NewHTTPProvider(bad, "", nil); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("baseURL %q: want ErrInvalidInput, got %v", bad, err)
		}
	}
}

func TestHTTPProvider_FetchForecastSuccessAndNulls(t *testing.T) {
	fixed := time.Date(2027, 1, 1, 12, 5, 0, 0, time.UTC)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/forecast" {
			t.Errorf("path = %q, want /v1/forecast", r.URL.Path)
		}
		if got := r.URL.Query().Get("latitude"); got != "17.3850" {
			t.Errorf("latitude = %q, want 17.3850", got)
		}
		if got := r.URL.Query().Get("timezone"); got != "UTC" {
			t.Errorf("timezone = %q, want UTC", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"current": {
				"time": "2027-01-01T12:00",
				"temperature_2m": 34.5,
				"relative_humidity_2m": 58,
				"weather_code": 61,
				"is_day": 1,
				"wind_speed_10m": 14.2,
				"uv_index": 3.5,
				"precipitation": 2.4
			},
			"hourly": {
				"time": ["2027-01-01T12:00", "2027-01-01T13:00"],
				"temperature_2m": [34.5, 35.0],
				"relative_humidity_2m": [58, null],
				"weather_code": [61, 95],
				"is_day": [1, 0],
				"wind_speed_10m": [14.2, 22.0],
				"uv_index": [3.5, 0],
				"precipitation": [2.4, 5.1]
			}
		}`))
	}))
	defer srv.Close()

	hp, err := NewHTTPProvider(srv.URL+"/", "", srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	hp.now = func() time.Time { return fixed }

	raw, err := hp.FetchForecast(context.Background(), 17.385, 78.4867)
	if err != nil {
		t.Fatalf("FetchForecast: %v", err)
	}
	got := Normalize(raw, fixed, 15*time.Minute)

	if got.Source != HTTPSource {
		t.Errorf("source = %q, want %q", got.Source, HTTPSource)
	}
	if got.Current.TempC == nil || *got.Current.TempC != 34.5 || !got.Current.HasValidInputs() {
		t.Errorf("unexpected current point: %+v", got.Current)
	}
	if got.Current.WeatherCode == nil || *got.Current.WeatherCode != 61 {
		t.Errorf("expected weather_code=61, got %v", got.Current.WeatherCode)
	}
	if got.Current.IsDay == nil || !*got.Current.IsDay {
		t.Errorf("expected is_day=true, got %v", got.Current.IsDay)
	}
	if got.Current.WindSpeedKmh == nil || *got.Current.WindSpeedKmh != 14.2 {
		t.Errorf("expected wind_speed_kmh=14.2, got %v", got.Current.WindSpeedKmh)
	}
	if got.Current.UVIndex == nil || *got.Current.UVIndex != 3.5 {
		t.Errorf("expected uv_index=3.5, got %v", got.Current.UVIndex)
	}
	if got.Current.PrecipitationMM == nil || *got.Current.PrecipitationMM != 2.4 {
		t.Errorf("expected precipitation_mm=2.4, got %v", got.Current.PrecipitationMM)
	}
	if len(got.Hourly) != 2 {
		t.Fatalf("len(hourly) = %d, want 2", len(got.Hourly))
	}
	if got.Hourly[1].HumidityPct != nil || got.Hourly[1].HasValidInputs() {
		t.Errorf("null humidity must stay nil/invalid: %+v", got.Hourly[1])
	}
	if got.Hourly[1].IsDay == nil || *got.Hourly[1].IsDay {
		t.Errorf("expected hourly[1] is_day=false, got %v", got.Hourly[1].IsDay)
	}
}

func TestHTTPProvider_StatusErrorsAndRetry(t *testing.T) {
	t.Run("retries 503 then succeeds via ResilientProvider", func(t *testing.T) {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if calls.Add(1) == 1 {
				http.Error(w, "busy", http.StatusServiceUnavailable)
				return
			}
			_, _ = w.Write([]byte(`{"current":{"time":"2027-01-01T12:00","temperature_2m":31,"relative_humidity_2m":50},"hourly":{"time":[],"temperature_2m":[],"relative_humidity_2m":[]}}`))
		}))
		defer srv.Close()

		hp, err := NewHTTPProvider(srv.URL, "", srv.Client())
		if err != nil {
			t.Fatal(err)
		}
		now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
		hp.now = func() time.Time { return now }

		rp := NewResilientProvider(hp, ResilienceOptions{
			Timeout:    time.Second,
			MaxRetries: 2,
			Backoff:    time.Millisecond,
			MaxDataAge: 15 * time.Minute,
			Now:        func() time.Time { return now },
			Sleep:      func(context.Context, time.Duration) error { return nil },
			Jitter:     func(time.Duration) time.Duration { return 0 },
		})

		got, err := rp.FetchForecast(context.Background(), 17.38, 78.48)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if calls.Load() != 2 || got.Source != HTTPSource {
			t.Errorf("calls=%d source=%q", calls.Load(), got.Source)
		}
	})

	t.Run("429 is retryable", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "rate limited", http.StatusTooManyRequests)
		}))
		defer srv.Close()

		hp, _ := NewHTTPProvider(srv.URL, "", srv.Client())
		_, err := hp.FetchForecast(context.Background(), 0, 0)
		if !IsRetryable(err) {
			t.Errorf("expected 429 error to be retryable, got %v", err)
		}
	})

	t.Run("400 is not retryable", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "bad coords", http.StatusBadRequest)
		}))
		defer srv.Close()

		hp, _ := NewHTTPProvider(srv.URL, "", srv.Client())
		_, err := hp.FetchForecast(context.Background(), 0, 0)
		if err == nil || IsRetryable(err) {
			t.Errorf("expected non-retryable 400 error, got %v", err)
		}
	})
}
