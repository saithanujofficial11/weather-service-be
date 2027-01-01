package store

import (
	"context"
	"errors"
	"os"
	"regexp"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"weather-service-be/internal/domain"
)

var uuidV4 = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func TestNewID(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 100; i++ {
		id, err := NewID()
		if err != nil {
			t.Fatal(err)
		}
		if !uuidV4.MatchString(id) {
			t.Fatalf("not a v4 uuid: %q", id)
		}
		if seen[id] {
			t.Fatalf("duplicate id %q", id)
		}
		seen[id] = true
	}
}

func TestMapPgError(t *testing.T) {
	if mapPgError(nil) != nil {
		t.Fatal("nil should map to nil")
	}
	if !errors.Is(mapPgError(pgx.ErrNoRows), domain.ErrNotFound) {
		t.Error("ErrNoRows should map to ErrNotFound")
	}
	if !errors.Is(mapPgError(&pgconn.PgError{Code: pgUniqueViolation}), ErrDuplicate) {
		t.Error("unique violation should map to ErrDuplicate")
	}
	if !errors.Is(mapPgError(&pgconn.PgError{Code: pgForeignKeyViolation}), domain.ErrNotFound) {
		t.Error("fk violation should map to ErrNotFound")
	}
	other := errors.New("boom")
	if mapPgError(other) != other {
		t.Error("unknown errors should pass through")
	}
}

// testPool connects to TEST_POSTGRES_DSN and applies migrations, or skips.
// Run with: docker compose up -d, then
// TEST_POSTGRES_DSN=postgres://postgres:postgres@localhost:5432/weather?sslmode=disable go test ./internal/store/...
func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_DSN not set; skipping Postgres integration test")
	}
	ctx := context.Background()
	pool, err := OpenPool(ctx, dsn)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	t.Cleanup(pool.Close)
	if err := Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM locations WHERE profile_id = $1`, DefaultProfileID); err != nil {
		t.Fatalf("reset: %v", err)
	}
	return pool
}

func f64(v float64) *float64 { return &v }

func TestIntegration_ProfileAndLocations(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	profiles := NewProfileRepo(pool)
	locations := NewLocationRepo(pool)

	p, err := profiles.Get(ctx, DefaultProfileID)
	if err != nil {
		t.Fatalf("seeded profile: %v", err)
	}
	if p.Language != "en" {
		t.Errorf("language = %q", p.Language)
	}

	now := time.Now().UTC()
	if err := profiles.SetLocationConsent(ctx, DefaultProfileID, &now); err != nil {
		t.Fatal(err)
	}
	if p, _ = profiles.Get(ctx, DefaultProfileID); !p.HasLocationConsent() {
		t.Error("expected consent recorded")
	}

	if _, err := locations.Create(ctx, domain.Location{ProfileID: DefaultProfileID, Name: "", Latitude: 1, Longitude: 1}); !errors.Is(err, domain.ErrInvalidInput) {
		t.Errorf("empty name: want ErrInvalidInput, got %v", err)
	}

	l, err := locations.Create(ctx, domain.Location{ProfileID: DefaultProfileID, Name: " Hyderabad ", Latitude: 17.385, Longitude: 78.4867})
	if err != nil {
		t.Fatal(err)
	}
	if l.ID == "" || l.Name != "Hyderabad" {
		t.Errorf("unexpected location %+v", l)
	}

	got, err := locations.Get(ctx, DefaultProfileID, l.ID)
	if err != nil || got.ID != l.ID {
		t.Fatalf("get: %v %+v", err, got)
	}
	if _, err := locations.Get(ctx, DefaultProfileID, "00000000-0000-0000-0000-00000000dead"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("missing: want ErrNotFound, got %v", err)
	}

	list, err := locations.ListByProfile(ctx, DefaultProfileID)
	if err != nil || len(list) != 1 {
		t.Fatalf("list: %v len=%d", err, len(list))
	}
}

func TestIntegration_RiskReadings(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	l, err := NewLocationRepo(pool).Create(ctx, domain.Location{ProfileID: DefaultProfileID, Name: "Chennai", Latitude: 13.08, Longitude: 80.27})
	if err != nil {
		t.Fatal(err)
	}
	repo := NewRiskReadingRepo(pool)

	hour := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	older := hour.Add(-time.Hour)
	newer := hour.Add(-10 * time.Minute)
	readings := []domain.RiskReading{
		{LocationID: l.ID, Hour: hour, TempC: f64(35), HumidityPct: f64(50), HeatIndexC: f64(39), Level: domain.RiskModerate, Source: "stub", FetchedAt: older, RuleVersion: "v1"},
		{LocationID: l.ID, Hour: hour, TempC: f64(38), HumidityPct: f64(60), HeatIndexC: f64(48), Level: domain.RiskHigh, Source: "stub", FetchedAt: newer, RuleVersion: "v1"},
		{LocationID: l.ID, Hour: hour.Add(time.Hour), Level: "bogus", Source: "stub", FetchedAt: newer, RuleVersion: "v1"},
	}
	if err := repo.SaveBatch(ctx, readings); err != nil {
		t.Fatal(err)
	}
	// Re-saving is idempotent thanks to ON CONFLICT DO NOTHING.
	if err := repo.SaveBatch(ctx, readings); err != nil {
		t.Fatalf("idempotent save: %v", err)
	}

	got, err := repo.ListLatest(ctx, l.ID, hour, hour.Add(2*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("want 2 hours, got %d", len(got))
	}
	if got[0].Level != domain.RiskHigh || !got[0].FetchedAt.Equal(newer) {
		t.Errorf("hour 0 should be latest fetch (high), got %+v", got[0])
	}
	if got[1].Level != domain.RiskUnknown || got[1].HeatIndexC != nil {
		t.Errorf("bogus level should persist as unknown with nil HI, got %+v", got[1])
	}
}
