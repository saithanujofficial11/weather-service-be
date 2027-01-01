package provider

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"weather-service-be/internal/domain"
)

type fakeProvider struct {
	fn func(ctx context.Context, lat, lon float64) (Forecast, error)
}

func (f fakeProvider) FetchForecast(ctx context.Context, lat, lon float64) (Forecast, error) {
	return f.fn(ctx, lat, lon)
}

func f64(v float64) *float64 { return &v }

func TestNormalize_FreshAndUTC(t *testing.T) {
	ist := time.FixedZone("IST", 5*3600+1800)
	now := time.Date(2027, 1, 1, 12, 10, 0, 0, time.UTC)
	fetched := time.Date(2027, 1, 1, 17, 30, 0, 0, ist) // 12:00 UTC

	in := Forecast{
		Source:    "stub",
		FetchedAt: fetched,
		Current: domain.ForecastPoint{
			Hour:        time.Date(2027, 1, 1, 17, 45, 12, 0, ist),
			TempC:       f64(34),
			HumidityPct: f64(60),
		},
		Hourly: []domain.ForecastPoint{
			{
				Hour:        time.Date(2027, 1, 1, 19, 22, 0, 0, ist), // 13:52 UTC -> 13:00 UTC
				TempC:       f64(35),
				HumidityPct: f64(55),
			},
		},
	}

	got := Normalize(in, now, 15*time.Minute)
	if got.FetchedAt.Location() != time.UTC {
		t.Errorf("FetchedAt location = %v, want UTC", got.FetchedAt.Location())
	}
	wantHour := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	if !got.Current.Hour.Equal(wantHour) || got.Current.IsStale {
		t.Errorf("Current unexpected: %+v", got.Current)
	}
	if got.Current.Source != "stub" || got.Current.FetchedAt.IsZero() {
		t.Errorf("Current metadata not populated: %+v", got.Current)
	}
	if !got.Hourly[0].Hour.Equal(wantHour.Add(time.Hour)) || got.Hourly[0].IsStale {
		t.Errorf("Hourly[0] unexpected: %+v", got.Hourly[0])
	}
}

func TestNormalize_MarksStale(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)

	t.Run("older than maxDataAge", func(t *testing.T) {
		in := Forecast{
			Source:    "stub",
			FetchedAt: now.Add(-16 * time.Minute),
			Current:   domain.ForecastPoint{Hour: now, TempC: f64(30), HumidityPct: f64(50)},
			Hourly:    []domain.ForecastPoint{{Hour: now, TempC: f64(30), HumidityPct: f64(50)}},
		}
		got := Normalize(in, now, 15*time.Minute)
		if !got.Current.IsStale || !got.Hourly[0].IsStale {
			t.Errorf("expected stale points: current=%v hourly=%v", got.Current.IsStale, got.Hourly[0].IsStale)
		}
	})

	t.Run("zero FetchedAt is stale", func(t *testing.T) {
		in := Forecast{
			Source:  "stub",
			Current: domain.ForecastPoint{Hour: now, TempC: f64(30), HumidityPct: f64(50)},
		}
		got := Normalize(in, now, 15*time.Minute)
		if !got.Current.IsStale {
			t.Error("expected zero FetchedAt to mark current point stale")
		}
	})
}

func TestIsRetryable(t *testing.T) {
	if IsRetryable(nil) {
		t.Error("nil should not be retryable")
	}
	if IsRetryable(context.Canceled) {
		t.Error("context.Canceled should not be retryable")
	}
	if !IsRetryable(context.DeadlineExceeded) {
		t.Error("DeadlineExceeded should be retryable")
	}
	if !IsRetryable(NewRetryableError(errors.New("503"))) {
		t.Error("RetryableError should be retryable")
	}
	if IsRetryable(errors.New("bad request")) {
		t.Error("plain error should not be retryable")
	}
	var timeoutErr net.Error = &net.DNSError{IsTimeout: true}
	if !IsRetryable(timeoutErr) {
		t.Error("timeout net.Error should be retryable")
	}
}

func TestResilientProvider_RetriesThenSucceeds(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	calls := 0
	var sleeps []time.Duration

	rp := NewResilientProvider(fakeProvider{
		fn: func(ctx context.Context, lat, lon float64) (Forecast, error) {
			calls++
			if calls < 3 {
				return Forecast{}, NewRetryableError(errors.New("upstream 503"))
			}
			return Forecast{
				Source:    "fake",
				FetchedAt: now,
				Current:   domain.ForecastPoint{Hour: now, TempC: f64(33), HumidityPct: f64(50)},
			}, nil
		},
	}, ResilienceOptions{
		Timeout:    time.Second,
		MaxRetries: 2,
		Backoff:    100 * time.Millisecond,
		MaxDataAge: 15 * time.Minute,
		Now:        func() time.Time { return now },
		Sleep: func(_ context.Context, d time.Duration) error {
			sleeps = append(sleeps, d)
			return nil
		},
		Jitter: func(time.Duration) time.Duration { return 0 },
	})

	got, err := rp.FetchForecast(context.Background(), 17.38, 78.48)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if calls != 3 {
		t.Errorf("calls = %d, want 3", calls)
	}
	if len(sleeps) != 2 || sleeps[0] != 100*time.Millisecond || sleeps[1] != 200*time.Millisecond {
		t.Errorf("unexpected backoff sleeps: %v", sleeps)
	}
	if got.Current.IsStale || got.Current.Source != "fake" {
		t.Errorf("unexpected forecast: %+v", got)
	}
}

func TestResilientProvider_ExhaustsAndNonRetryable(t *testing.T) {
	t.Run("exhausts retries on retryable error", func(t *testing.T) {
		calls := 0
		rp := NewResilientProvider(fakeProvider{
			fn: func(context.Context, float64, float64) (Forecast, error) {
				calls++
				return Forecast{}, NewRetryableError(errors.New("upstream 429"))
			},
		}, ResilienceOptions{
			MaxRetries: 2,
			Backoff:    time.Millisecond,
			Sleep:      func(context.Context, time.Duration) error { return nil },
			Jitter:     func(time.Duration) time.Duration { return 0 },
		})

		_, err := rp.FetchForecast(context.Background(), 0, 0)
		if !errors.Is(err, domain.ErrProviderUnavailable) {
			t.Fatalf("want ErrProviderUnavailable, got %v", err)
		}
		if calls != 3 {
			t.Errorf("calls = %d, want 3", calls)
		}
	})

	t.Run("does not retry non-retryable error", func(t *testing.T) {
		calls := 0
		rp := NewResilientProvider(fakeProvider{
			fn: func(context.Context, float64, float64) (Forecast, error) {
				calls++
				return Forecast{}, errors.New("400 bad coordinates")
			},
		}, ResilienceOptions{
			MaxRetries: 3,
			Sleep:      func(context.Context, time.Duration) error { return nil },
		})

		_, err := rp.FetchForecast(context.Background(), 0, 0)
		if !errors.Is(err, domain.ErrProviderUnavailable) {
			t.Fatalf("want ErrProviderUnavailable, got %v", err)
		}
		if calls != 1 {
			t.Errorf("calls = %d, want 1", calls)
		}
	})

	t.Run("per-attempt timeout triggers retry", func(t *testing.T) {
		calls := 0
		rp := NewResilientProvider(fakeProvider{
			fn: func(ctx context.Context, _ float64, _ float64) (Forecast, error) {
				calls++
				<-ctx.Done()
				return Forecast{}, ctx.Err()
			},
		}, ResilienceOptions{
			Timeout:    15 * time.Millisecond,
			MaxRetries: 1,
			Backoff:    0,
			Sleep:      func(context.Context, time.Duration) error { return nil },
		})

		_, err := rp.FetchForecast(context.Background(), 0, 0)
		if !errors.Is(err, domain.ErrProviderUnavailable) || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("want ErrProviderUnavailable wrapping DeadlineExceeded, got %v", err)
		}
		if calls != 2 {
			t.Errorf("calls = %d, want 2", calls)
		}
	})
}
