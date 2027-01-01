package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"weather-service-be/internal/cache"
	"weather-service-be/internal/domain"
	"weather-service-be/internal/engine"
	"weather-service-be/internal/provider"
	"weather-service-be/internal/store"
)

// Compile-time checks ensuring Day 2 concrete types satisfy service interfaces.
var (
	_ ProfileStore   = (*store.ProfileRepo)(nil)
	_ LocationStore  = (*store.LocationRepo)(nil)
	_ LocationFinder = (*store.LocationRepo)(nil)
	_ ReadingStore   = (*store.RiskReadingRepo)(nil)
	_ RiskCache      = (*cache.RiskCache)(nil)
)

type fakeProfileStore struct {
	profile    domain.Profile
	getErr     error
	consentSet bool
	consentAt  *time.Time
}

func (f *fakeProfileStore) Get(context.Context, string) (domain.Profile, error) {
	return f.profile, f.getErr
}

func (f *fakeProfileStore) SetLocationConsent(_ context.Context, _ string, at *time.Time) error {
	f.consentSet = true
	f.consentAt = at
	f.profile.LocationConsentAt = at
	return nil
}

type fakeLocationStore struct {
	locs    map[string]domain.Location
	created []domain.Location
}

func (f *fakeLocationStore) Create(_ context.Context, l domain.Location) (domain.Location, error) {
	if l.ID == "" {
		l.ID = "loc-1"
	}
	if f.locs == nil {
		f.locs = map[string]domain.Location{}
	}
	f.locs[l.ID] = l
	f.created = append(f.created, l)
	return l, nil
}

func (f *fakeLocationStore) Get(_ context.Context, profileID, id string) (domain.Location, error) {
	l, ok := f.locs[id]
	if !ok || l.ProfileID != profileID {
		return domain.Location{}, domain.ErrNotFound
	}
	return l, nil
}

func (f *fakeLocationStore) ListByProfile(_ context.Context, profileID string) ([]domain.Location, error) {
	var out []domain.Location
	for _, l := range f.locs {
		if l.ProfileID == profileID {
			out = append(out, l)
		}
	}
	return out, nil
}

type fakeReadingStore struct {
	saved []domain.RiskReading
}

func (f *fakeReadingStore) SaveBatch(_ context.Context, readings []domain.RiskReading) error {
	f.saved = append(f.saved, readings...)
	return nil
}

type fakeCache struct {
	getResp   *domain.LocationRiskResponse
	getStatus domain.CacheStatus
	getErr    error
	setErr    error
	setCalls  int
	lastSet   domain.LocationRiskResponse
}

func (f *fakeCache) Get(context.Context, string) (*domain.LocationRiskResponse, domain.CacheStatus, error) {
	return f.getResp, f.getStatus, f.getErr
}

func (f *fakeCache) Set(_ context.Context, resp domain.LocationRiskResponse) error {
	f.setCalls++
	f.lastSet = resp
	return f.setErr
}

type fakeWeatherProvider struct {
	calls    int
	forecast provider.Forecast
	err      error
}

func (f *fakeWeatherProvider) FetchForecast(context.Context, float64, float64) (provider.Forecast, error) {
	f.calls++
	return f.forecast, f.err
}

func newTestCalculator(t *testing.T) *engine.HeatIndexCalculator {
	t.Helper()
	cfg, err := engine.LoadThresholds("../../configs/thresholds/v1.json")
	if err != nil {
		t.Fatal(err)
	}
	calc, err := engine.NewHeatIndexCalculator(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return calc
}

func TestLocationService_ConsentAndValidation(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)

	t.Run("rejects missing consent", func(t *testing.T) {
		profiles := &fakeProfileStore{profile: domain.Profile{ID: "p1"}}
		locs := &fakeLocationStore{}
		svc := NewLocationService(profiles, locs)

		_, err := svc.CreateLocation(context.Background(), "p1", CreateLocationInput{
			Name: "Home", Latitude: 17.38, Longitude: 78.48, Consent: false,
		})
		if !errors.Is(err, domain.ErrConsentRequired) {
			t.Fatalf("want ErrConsentRequired, got %v", err)
		}
		if len(locs.created) != 0 {
			t.Error("location should not be saved without consent")
		}
	})

	t.Run("records consent inline and saves location", func(t *testing.T) {
		profiles := &fakeProfileStore{profile: domain.Profile{ID: "p1"}}
		locs := &fakeLocationStore{}
		svc := NewLocationService(profiles, locs)
		svc.now = func() time.Time { return now }

		got, err := svc.CreateLocation(context.Background(), "p1", CreateLocationInput{
			Name: " Office ", Latitude: 17.38, Longitude: 78.48, Consent: true,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !profiles.consentSet || profiles.consentAt == nil || !profiles.consentAt.Equal(now) {
			t.Errorf("expected consent recorded at %v, got %v", now, profiles.consentAt)
		}
		if got.Name != "Office" {
			t.Errorf("name = %q, want Office", got.Name)
		}
	})

	t.Run("validates input before checking profile", func(t *testing.T) {
		profiles := &fakeProfileStore{getErr: errors.New("should not be called")}
		svc := NewLocationService(profiles, &fakeLocationStore{})

		_, err := svc.CreateLocation(context.Background(), "p1", CreateLocationInput{
			Name: "", Latitude: 999, Longitude: 0,
		})
		if !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("want ErrInvalidInput, got %v", err)
		}
	})
}

func TestRiskService_Flow(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	loc := domain.Location{ID: "loc-1", ProfileID: "p1", Name: "Home", Latitude: 17.38, Longitude: 78.48}
	calc := newTestCalculator(t)

	t.Run("location not found short-circuits", func(t *testing.T) {
		prov := &fakeWeatherProvider{}
		svc := NewRiskService(&fakeLocationStore{}, &fakeReadingStore{}, &fakeCache{}, prov, calc, "v1", nil)
		_, err := svc.GetLocationRisk(context.Background(), "p1", "missing")
		if !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("want ErrNotFound, got %v", err)
		}
		if prov.calls != 0 {
			t.Error("provider should not be called when location missing")
		}
	})

	t.Run("cache hit skips provider and store", func(t *testing.T) {
		prov := &fakeWeatherProvider{}
		readings := &fakeReadingStore{}
		c := &fakeCache{
			getStatus: domain.CacheHit,
			getResp:   &domain.LocationRiskResponse{LocationID: loc.ID, RuleVersion: "v1"},
		}
		svc := NewRiskService(&fakeLocationStore{locs: map[string]domain.Location{loc.ID: loc}}, readings, c, prov, calc, "v1", nil)

		resp, err := svc.GetLocationRisk(context.Background(), "p1", loc.ID)
		if err != nil {
			t.Fatal(err)
		}
		if resp.CacheStatus != domain.CacheHit {
			t.Errorf("cache_status = %q, want hit", resp.CacheStatus)
		}
		if prov.calls != 0 || len(readings.saved) != 0 || c.setCalls != 0 {
			t.Errorf("unexpected downstream calls: prov=%d saved=%d set=%d", prov.calls, len(readings.saved), c.setCalls)
		}
	})

	t.Run("cache miss fetches, evaluates, saves, and caches", func(t *testing.T) {
		stub, err := provider.NewStubProvider(provider.ScenarioHeatwave, func() time.Time { return now })
		if err != nil {
			t.Fatal(err)
		}
		readings := &fakeReadingStore{}
		c := &fakeCache{getStatus: domain.CacheMiss}
		svc := NewRiskService(&fakeLocationStore{locs: map[string]domain.Location{loc.ID: loc}}, readings, c, stub, calc, "v1", nil)

		resp, err := svc.GetLocationRisk(context.Background(), "p1", loc.ID)
		if err != nil {
			t.Fatal(err)
		}
		if resp.CacheStatus != domain.CacheMiss || resp.Source != provider.StubSource || len(resp.Hourly) != 6 {
			t.Fatalf("unexpected response: %+v", resp)
		}
		if resp.Current.Level != domain.RiskHigh && resp.Current.Level != domain.RiskExtreme {
			t.Errorf("expected high/extreme for heatwave, got %q", resp.Current.Level)
		}
		if len(readings.saved) != 6 || readings.saved[0].LocationID != loc.ID {
			t.Errorf("expected 6 saved readings for %s, got %d", loc.ID, len(readings.saved))
		}
		if c.setCalls != 1 {
			t.Errorf("expected 1 cache set, got %d", c.setCalls)
		}
	})

	t.Run("cache unavailable falls through to provider", func(t *testing.T) {
		stub, err := provider.NewStubProvider(provider.ScenarioNormal, func() time.Time { return now })
		if err != nil {
			t.Fatal(err)
		}
		c := &fakeCache{getStatus: domain.CacheUnavailable, getErr: errors.New("redis down")}
		svc := NewRiskService(&fakeLocationStore{locs: map[string]domain.Location{loc.ID: loc}}, &fakeReadingStore{}, c, stub, calc, "v1", nil)

		resp, err := svc.GetLocationRisk(context.Background(), "p1", loc.ID)
		if err != nil {
			t.Fatal(err)
		}
		if resp.CacheStatus != domain.CacheUnavailable {
			t.Errorf("cache_status = %q, want unavailable", resp.CacheStatus)
		}
	})

	t.Run("provider error returns unknown payload and ErrProviderUnavailable", func(t *testing.T) {
		prov := &fakeWeatherProvider{err: errors.New("upstream timeout")}
		c := &fakeCache{getStatus: domain.CacheMiss}
		svc := NewRiskService(&fakeLocationStore{locs: map[string]domain.Location{loc.ID: loc}}, &fakeReadingStore{}, c, prov, calc, "v1", nil)
		svc.now = func() time.Time { return now }

		resp, err := svc.GetLocationRisk(context.Background(), "p1", loc.ID)
		if !errors.Is(err, domain.ErrProviderUnavailable) {
			t.Fatalf("want ErrProviderUnavailable, got %v", err)
		}
		if resp.Current.Level != domain.RiskUnknown || resp.Current.HeatIndexC != nil {
			t.Errorf("expected unknown reading with nil HI, got %+v", resp.Current)
		}
		if c.setCalls != 0 {
			t.Error("provider failure should not overwrite cache")
		}
	})

	t.Run("missing humidity yields unknown risk safely", func(t *testing.T) {
		stub, err := provider.NewStubProvider(provider.ScenarioMissingHumidity, func() time.Time { return now })
		if err != nil {
			t.Fatal(err)
		}
		svc := NewRiskService(&fakeLocationStore{locs: map[string]domain.Location{loc.ID: loc}}, &fakeReadingStore{}, &fakeCache{getStatus: domain.CacheMiss}, stub, calc, "v1", nil)

		resp, err := svc.GetLocationRisk(context.Background(), "p1", loc.ID)
		if err != nil {
			t.Fatal(err)
		}
		if resp.Current.Level != domain.RiskUnknown || resp.Current.HeatIndexC != nil {
			t.Errorf("expected unknown risk for missing humidity, got %+v", resp.Current)
		}
	})
}
