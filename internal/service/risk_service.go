package service

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"weather-service-be/internal/domain"
	"weather-service-be/internal/engine"
	"weather-service-be/internal/provider"
)

// LocationFinder retrieves a single location owned by a profile.
type LocationFinder interface {
	Get(ctx context.Context, profileID, id string) (domain.Location, error)
}

// ReadingStore persists evaluated hourly risk snapshots.
type ReadingStore interface {
	SaveBatch(ctx context.Context, readings []domain.RiskReading) error
}

// RiskCache caches LocationRiskResponse payloads by location ID.
type RiskCache interface {
	Get(ctx context.Context, locationID string) (*domain.LocationRiskResponse, domain.CacheStatus, error)
	Set(ctx context.Context, resp domain.LocationRiskResponse) error
}

// RiskService orchestrates cache-first, on-demand heat risk evaluation.
type RiskService struct {
	locations   LocationFinder
	readings    ReadingStore
	cache       RiskCache
	provider    provider.WeatherProvider
	calculator  engine.Calculator
	ruleVersion string
	logger      *slog.Logger
	now         func() time.Time
}

// NewRiskService constructs a RiskService. cache and logger may be nil.
func NewRiskService(
	locations LocationFinder,
	readings ReadingStore,
	cache RiskCache,
	weatherProvider provider.WeatherProvider,
	calculator engine.Calculator,
	ruleVersion string,
	logger *slog.Logger,
) *RiskService {
	if logger == nil {
		logger = slog.Default()
	}
	return &RiskService{
		locations:   locations,
		readings:    readings,
		cache:       cache,
		provider:    weatherProvider,
		calculator:  calculator,
		ruleVersion: ruleVersion,
		logger:      logger,
		now:         time.Now,
	}
}

// GetLocationRisk executes the cache-first risk flow:
//  1. Verify location exists and belongs to profileID.
//  2. Return cached payload on Redis hit; log and fall through on error.
//  3. On miss/unavailable, fetch forecast, evaluate risk, persist snapshot, and cache.
//  4. On provider error, return a RiskUnknown payload alongside ErrProviderUnavailable.
func (s *RiskService) GetLocationRisk(ctx context.Context, profileID, locationID string) (domain.LocationRiskResponse, error) {
	loc, err := s.locations.Get(ctx, profileID, locationID)
	if err != nil {
		return domain.LocationRiskResponse{}, err
	}

	cacheStatus := domain.CacheMiss
	if s.cache != nil {
		cached, status, err := s.cache.Get(ctx, loc.ID)
		if err != nil {
			s.logger.WarnContext(ctx, "risk cache get failed; falling through to provider",
				"location_id", loc.ID, "error", err)
			cacheStatus = domain.CacheUnavailable
		} else if status == domain.CacheHit && cached != nil {
			cached.CacheStatus = domain.CacheHit
			return *cached, nil
		} else {
			cacheStatus = status
		}
	} else {
		cacheStatus = domain.CacheUnavailable
	}

	forecast, err := s.provider.FetchForecast(ctx, loc.Latitude, loc.Longitude)
	if err != nil {
		now := s.now().UTC()
		unknown := domain.NewUnknownReading(loc.ID, now.Truncate(time.Hour), "", now, s.ruleVersion)
		resp := domain.LocationRiskResponse{
			LocationID:  loc.ID,
			FetchedAt:   now,
			RuleVersion: s.ruleVersion,
			CacheStatus: cacheStatus,
			Current:     unknown,
			Hourly:      []domain.RiskReading{},
		}
		return resp, fmt.Errorf("%w: %w", domain.ErrProviderUnavailable, err)
	}

	hourly := make([]domain.RiskReading, len(forecast.Hourly))
	for i, point := range forecast.Hourly {
		rd := s.calculator.Evaluate(point)
		rd.LocationID = loc.ID
		rd.Level = rd.Level.SafeLevel()
		hourly[i] = rd
	}

	current := s.calculator.Evaluate(forecast.Current)
	current.LocationID = loc.ID
	current.Level = current.Level.SafeLevel()
	if current.Hour.IsZero() && len(hourly) > 0 {
		current = hourly[0]
	}

	resp := domain.LocationRiskResponse{
		LocationID:  loc.ID,
		Source:      forecast.Source,
		FetchedAt:   forecast.FetchedAt.UTC(),
		RuleVersion: s.ruleVersion,
		CacheStatus: cacheStatus,
		Current:     current,
		Hourly:      hourly,
	}

	if s.readings != nil && len(hourly) > 0 {
		if err := s.readings.SaveBatch(ctx, hourly); err != nil {
			s.logger.WarnContext(ctx, "failed to persist risk readings",
				"location_id", loc.ID, "error", err)
		}
	}

	if s.cache != nil {
		if err := s.cache.Set(ctx, resp); err != nil {
			s.logger.WarnContext(ctx, "risk cache set failed",
				"location_id", loc.ID, "error", err)
			resp.CacheStatus = domain.CacheUnavailable
		}
	}

	return resp, nil
}
