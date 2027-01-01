package provider

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"net"
	"time"

	"weather-service-be/internal/domain"
)

// Forecast holds normalized current and hourly weather observations returned
// by a WeatherProvider for a single coordinate pair.
type Forecast struct {
	Source    string
	FetchedAt time.Time
	Current   domain.ForecastPoint
	Hourly    []domain.ForecastPoint
}

// WeatherProvider abstracts external weather APIs so the service layer can run
// against deterministic fixtures in v1 and live APIs later.
type WeatherProvider interface {
	FetchForecast(ctx context.Context, lat, lon float64) (Forecast, error)
}

// Normalize converts timestamps to UTC (truncating point hours to the hour),
// fills missing point metadata from the forecast envelope, and marks points
// stale when FetchedAt is missing or older than maxDataAge.
func Normalize(f Forecast, now time.Time, maxDataAge time.Duration) Forecast {
	nowUTC := now.UTC()
	fetchedUTC := f.FetchedAt.UTC()
	stale := f.FetchedAt.IsZero() || (maxDataAge > 0 && nowUTC.Sub(fetchedUTC) > maxDataAge)

	out := Forecast{
		Source:    f.Source,
		FetchedAt: fetchedUTC,
		Current:   normalizePoint(f.Current, f.Source, fetchedUTC, stale),
		Hourly:    make([]domain.ForecastPoint, len(f.Hourly)),
	}
	for i, p := range f.Hourly {
		out.Hourly[i] = normalizePoint(p, f.Source, fetchedUTC, stale)
	}
	return out
}

func normalizePoint(p domain.ForecastPoint, source string, fetchedAt time.Time, stale bool) domain.ForecastPoint {
	p.Hour = p.Hour.UTC().Truncate(time.Hour)
	if p.Source == "" {
		p.Source = source
	}
	if p.FetchedAt.IsZero() {
		p.FetchedAt = fetchedAt
	} else {
		p.FetchedAt = p.FetchedAt.UTC()
	}
	if stale {
		p.IsStale = true
	}
	return p
}

// RetryableError marks an error (such as HTTP 429 or 5xx) as safe to retry.
type RetryableError struct {
	Err error
}

func (e *RetryableError) Error() string { return e.Err.Error() }
func (e *RetryableError) Unwrap() error { return e.Err }

// NewRetryableError wraps err so ResilientProvider treats it as transient.
func NewRetryableError(err error) error {
	if err == nil {
		return nil
	}
	return &RetryableError{Err: err}
}

// IsRetryable reports whether err is a transient failure worth retrying.
// Explicit context cancellations are never retried.
func IsRetryable(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	var re *RetryableError
	if errors.As(err, &re) {
		return true
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

// ResilienceOptions configures ResilientProvider.
type ResilienceOptions struct {
	Timeout    time.Duration
	MaxRetries int
	Backoff    time.Duration
	MaxDataAge time.Duration
	Now        func() time.Time
	Sleep      func(context.Context, time.Duration) error
	Jitter     func(time.Duration) time.Duration
}

// ResilientProvider wraps a WeatherProvider with per-attempt timeouts,
// bounded exponential backoff retries for transient errors, and normalization.
type ResilientProvider struct {
	inner      WeatherProvider
	timeout    time.Duration
	maxRetries int
	backoff    time.Duration
	maxDataAge time.Duration
	now        func() time.Time
	sleep      func(context.Context, time.Duration) error
	jitter     func(time.Duration) time.Duration
}

var _ WeatherProvider = (*ResilientProvider)(nil)

// NewResilientProvider constructs a ResilientProvider around inner.
func NewResilientProvider(inner WeatherProvider, opts ResilienceOptions) *ResilientProvider {
	if opts.Timeout <= 0 {
		opts.Timeout = 3 * time.Second
	}
	if opts.MaxRetries < 0 {
		opts.MaxRetries = 0
	}
	if opts.Backoff < 0 {
		opts.Backoff = 0
	}
	if opts.MaxDataAge <= 0 {
		opts.MaxDataAge = 15 * time.Minute
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Sleep == nil {
		opts.Sleep = sleepWithContext
	}
	if opts.Jitter == nil {
		opts.Jitter = defaultJitter
	}
	return &ResilientProvider{
		inner:      inner,
		timeout:    opts.Timeout,
		maxRetries: opts.MaxRetries,
		backoff:    opts.Backoff,
		maxDataAge: opts.MaxDataAge,
		now:        opts.Now,
		sleep:      opts.Sleep,
		jitter:     opts.Jitter,
	}
}

// FetchForecast calls the inner provider with timeout, retry, and normalization.
func (r *ResilientProvider) FetchForecast(ctx context.Context, lat, lon float64) (Forecast, error) {
	if r == nil || r.inner == nil {
		return Forecast{}, fmt.Errorf("%w: weather provider not configured", domain.ErrProviderUnavailable)
	}

	var lastErr error
	for attempt := 0; attempt <= r.maxRetries; attempt++ {
		if err := ctx.Err(); err != nil {
			return Forecast{}, fmt.Errorf("%w: %w", domain.ErrProviderUnavailable, err)
		}

		attemptCtx, cancel := context.WithTimeout(ctx, r.timeout)
		forecast, err := r.inner.FetchForecast(attemptCtx, lat, lon)
		cancel()

		if err == nil {
			return Normalize(forecast, r.now(), r.maxDataAge), nil
		}
		lastErr = err

		if attempt == r.maxRetries || !IsRetryable(err) {
			break
		}

		delay := r.backoff * time.Duration(1<<attempt)
		if delay > 0 {
			delay += r.jitter(delay)
		}
		if err := r.sleep(ctx, delay); err != nil {
			return Forecast{}, fmt.Errorf("%w: %w", domain.ErrProviderUnavailable, err)
		}
	}

	return Forecast{}, fmt.Errorf("%w: %w", domain.ErrProviderUnavailable, lastErr)
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// defaultJitter adds up to 25% positive jitter to avoid synchronized retries.
func defaultJitter(base time.Duration) time.Duration {
	max := base / 4
	if max <= 0 {
		return 0
	}
	return time.Duration(rand.Int63n(int64(max)))
}
