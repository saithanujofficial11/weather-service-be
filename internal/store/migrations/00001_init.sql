-- +goose Up
CREATE TABLE profiles (
    id                  UUID PRIMARY KEY,
    language            TEXT NOT NULL DEFAULT 'en',
    location_consent_at TIMESTAMPTZ,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Seed the single personal user profile so login and location ownership
-- work immediately on a fresh database.
INSERT INTO profiles (id, language)
VALUES ('00000000-0000-0000-0000-000000000001', 'en')
ON CONFLICT (id) DO NOTHING;

CREATE TABLE locations (
    id         UUID PRIMARY KEY,
    profile_id UUID NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
    name       TEXT NOT NULL CHECK (char_length(name) BETWEEN 1 AND 120),
    latitude   DOUBLE PRECISION NOT NULL CHECK (latitude BETWEEN -90 AND 90),
    longitude  DOUBLE PRECISION NOT NULL CHECK (longitude BETWEEN -180 AND 180),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_locations_profile_id ON locations(profile_id);

CREATE TABLE risk_readings (
    id           BIGSERIAL PRIMARY KEY,
    location_id  UUID NOT NULL REFERENCES locations(id) ON DELETE CASCADE,
    hour         TIMESTAMPTZ NOT NULL,
    temp_c       DOUBLE PRECISION,
    humidity_pct DOUBLE PRECISION CHECK (humidity_pct IS NULL OR (humidity_pct BETWEEN 0 AND 100)),
    heat_index_c DOUBLE PRECISION,
    level        TEXT NOT NULL CHECK (level IN ('unknown', 'low', 'moderate', 'high', 'extreme')),
    source       TEXT NOT NULL,
    fetched_time TIMESTAMPTZ NOT NULL,
    rule_version TEXT NOT NULL,
    UNIQUE (location_id, hour, fetched_time)
);

CREATE INDEX idx_risk_readings_location_hour ON risk_readings(location_id, hour DESC);

-- +goose Down
DROP TABLE IF EXISTS risk_readings;
DROP TABLE IF EXISTS locations;
DROP TABLE IF EXISTS profiles;
