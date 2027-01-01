package store

import (
	"strings"
	"testing"
)

func TestEmbeddedMigrations(t *testing.T) {
	data, err := migrationsFS.ReadFile("migrations/00001_init.sql")
	if err != nil {
		t.Fatalf("read embedded migration: %v", err)
	}

	sql := string(data)
	checks := []string{
		"-- +goose Up",
		"-- +goose Down",
		"CREATE TABLE profiles",
		"CREATE TABLE locations",
		"CREATE TABLE risk_readings",
		DefaultProfileID,
		"CHECK (level IN ('unknown', 'low', 'moderate', 'high', 'extreme'))",
		"UNIQUE (location_id, hour, fetched_time)",
	}
	for _, want := range checks {
		if !strings.Contains(sql, want) {
			t.Errorf("migration SQL missing expected clause %q", want)
		}
	}
}
