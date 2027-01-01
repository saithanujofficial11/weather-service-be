package store

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"weather-service-be/internal/domain"
)

// pgUniqueViolation is the PostgreSQL SQLSTATE for unique_violation.
const pgUniqueViolation = "23505"

// pgForeignKeyViolation is the PostgreSQL SQLSTATE for foreign_key_violation.
const pgForeignKeyViolation = "23503"

// ErrDuplicate is returned when an insert violates a unique constraint.
var ErrDuplicate = errors.New("duplicate record")

// NewID returns a random RFC 4122 version-4 UUID string.
func NewID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate id: %w", err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

// mapPgError translates driver errors into domain/store sentinel errors.
func mapPgError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrNotFound
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case pgUniqueViolation:
			return fmt.Errorf("%w: %s", ErrDuplicate, pgErr.ConstraintName)
		case pgForeignKeyViolation:
			return fmt.Errorf("%w: referenced record does not exist", domain.ErrNotFound)
		}
	}
	return err
}

// ---------------------------------------------------------------------------
// Profiles
// ---------------------------------------------------------------------------

// ProfileRepo persists the single-user profile.
type ProfileRepo struct{ pool *pgxpool.Pool }

// NewProfileRepo returns a ProfileRepo backed by pool.
func NewProfileRepo(pool *pgxpool.Pool) *ProfileRepo { return &ProfileRepo{pool: pool} }

// Get returns the profile with the given id or domain.ErrNotFound.
func (r *ProfileRepo) Get(ctx context.Context, id string) (domain.Profile, error) {
	var p domain.Profile
	err := r.pool.QueryRow(ctx, `
		SELECT id::text, language, location_consent_at, created_at, updated_at
		FROM profiles WHERE id = $1`, id,
	).Scan(&p.ID, &p.Language, &p.LocationConsentAt, &p.CreatedAt, &p.UpdatedAt)
	if err != nil {
		return domain.Profile{}, fmt.Errorf("get profile: %w", mapPgError(err))
	}
	return p, nil
}

// SetLocationConsent records (or clears, when at is nil) the user's location consent.
func (r *ProfileRepo) SetLocationConsent(ctx context.Context, id string, at *time.Time) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE profiles SET location_consent_at = $2, updated_at = NOW()
		WHERE id = $1`, id, at)
	if err != nil {
		return fmt.Errorf("set location consent: %w", mapPgError(err))
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("set location consent: %w", domain.ErrNotFound)
	}
	return nil
}

// ---------------------------------------------------------------------------
// Locations
// ---------------------------------------------------------------------------

// LocationRepo persists saved locations.
type LocationRepo struct{ pool *pgxpool.Pool }

// NewLocationRepo returns a LocationRepo backed by pool.
func NewLocationRepo(pool *pgxpool.Pool) *LocationRepo { return &LocationRepo{pool: pool} }

// Create validates and inserts a location, assigning an ID when empty.
// Consent enforcement lives in the service layer, not here.
func (r *LocationRepo) Create(ctx context.Context, l domain.Location) (domain.Location, error) {
	l.Name = strings.TrimSpace(l.Name)
	if err := l.Validate(); err != nil {
		return domain.Location{}, err
	}
	if l.ID == "" {
		id, err := NewID()
		if err != nil {
			return domain.Location{}, err
		}
		l.ID = id
	}
	err := r.pool.QueryRow(ctx, `
		INSERT INTO locations (id, profile_id, name, latitude, longitude)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING created_at, updated_at`,
		l.ID, l.ProfileID, l.Name, l.Latitude, l.Longitude,
	).Scan(&l.CreatedAt, &l.UpdatedAt)
	if err != nil {
		return domain.Location{}, fmt.Errorf("create location: %w", mapPgError(err))
	}
	return l, nil
}

// Get returns a location owned by profileID, or domain.ErrNotFound.
func (r *LocationRepo) Get(ctx context.Context, profileID, id string) (domain.Location, error) {
	var l domain.Location
	err := r.pool.QueryRow(ctx, `
		SELECT id::text, profile_id::text, name, latitude, longitude, created_at, updated_at
		FROM locations WHERE id = $1 AND profile_id = $2`, id, profileID,
	).Scan(&l.ID, &l.ProfileID, &l.Name, &l.Latitude, &l.Longitude, &l.CreatedAt, &l.UpdatedAt)
	if err != nil {
		return domain.Location{}, fmt.Errorf("get location: %w", mapPgError(err))
	}
	return l, nil
}

// ListByProfile returns all locations for profileID, oldest first.
func (r *LocationRepo) ListByProfile(ctx context.Context, profileID string) ([]domain.Location, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id::text, profile_id::text, name, latitude, longitude, created_at, updated_at
		FROM locations WHERE profile_id = $1
		ORDER BY created_at, id`, profileID)
	if err != nil {
		return nil, fmt.Errorf("list locations: %w", mapPgError(err))
	}
	defer rows.Close()

	out := make([]domain.Location, 0)
	for rows.Next() {
		var l domain.Location
		if err := rows.Scan(&l.ID, &l.ProfileID, &l.Name, &l.Latitude, &l.Longitude, &l.CreatedAt, &l.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan location: %w", err)
		}
		out = append(out, l)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate locations: %w", err)
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// Risk readings
// ---------------------------------------------------------------------------

// RiskReadingRepo persists evaluated hourly risk readings.
type RiskReadingRepo struct{ pool *pgxpool.Pool }

// NewRiskReadingRepo returns a RiskReadingRepo backed by pool.
func NewRiskReadingRepo(pool *pgxpool.Pool) *RiskReadingRepo { return &RiskReadingRepo{pool: pool} }

// SaveBatch inserts readings in one transaction. Rows that already exist for
// (location_id, hour, fetched_time) are skipped, making retries idempotent.
// Unrecognised levels are stored as "unknown" (never "low").
func (r *RiskReadingRepo) SaveBatch(ctx context.Context, readings []domain.RiskReading) error {
	if len(readings) == 0 {
		return nil
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	batch := &pgx.Batch{}
	for _, rd := range readings {
		if rd.LocationID == "" {
			return fmt.Errorf("%w: reading missing location_id", domain.ErrInvalidInput)
		}
		batch.Queue(`
			INSERT INTO risk_readings
				(location_id, hour, temp_c, humidity_pct, heat_index_c, level, source, fetched_time, rule_version)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
			ON CONFLICT (location_id, hour, fetched_time) DO NOTHING`,
			rd.LocationID, rd.Hour.UTC(), rd.TempC, rd.HumidityPct, rd.HeatIndexC,
			string(rd.Level.SafeLevel()), rd.Source, rd.FetchedAt.UTC(), rd.RuleVersion)
	}
	if err := tx.SendBatch(ctx, batch).Close(); err != nil {
		return fmt.Errorf("save risk readings: %w", mapPgError(err))
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit risk readings: %w", err)
	}
	return nil
}

// ListLatest returns, for each hour in [from, to), the most recently fetched
// reading for locationID, ordered by hour ascending.
func (r *RiskReadingRepo) ListLatest(ctx context.Context, locationID string, from, to time.Time) ([]domain.RiskReading, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT DISTINCT ON (hour)
			location_id::text, hour, temp_c, humidity_pct, heat_index_c, level, source, fetched_time, rule_version
		FROM risk_readings
		WHERE location_id = $1 AND hour >= $2 AND hour < $3
		ORDER BY hour ASC, fetched_time DESC`, locationID, from.UTC(), to.UTC())
	if err != nil {
		return nil, fmt.Errorf("list risk readings: %w", mapPgError(err))
	}
	defer rows.Close()

	out := make([]domain.RiskReading, 0)
	for rows.Next() {
		var rd domain.RiskReading
		var level string
		if err := rows.Scan(&rd.LocationID, &rd.Hour, &rd.TempC, &rd.HumidityPct, &rd.HeatIndexC,
			&level, &rd.Source, &rd.FetchedAt, &rd.RuleVersion); err != nil {
			return nil, fmt.Errorf("scan risk reading: %w", err)
		}
		rd.Level = domain.RiskLevel(level).SafeLevel()
		out = append(out, rd)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate risk readings: %w", err)
	}
	return out, nil
}
