# LLD: Heatwave Early Warning and Heat Stress (`weather-service-be`)

Low-Level Design implementing [HLD.md](HLD.md) for the single-process Go backend service.

## 1. Tech Stack Decisions (v1)

| Concern | Choice | Rationale |
| --- | --- | --- |
| Language | Go 1.22+ (installed: 1.27.5) | Matches HLD; fast, simple single binary |
| HTTP Router | stdlib `net/http` (`ServeMux` method/path patterns) | Zero router dependency; great for learning |
| Database & Driver | PostgreSQL + `jackc/pgx/v5` (`pgxpool`) | Fast, idiomatic Postgres driver |
| Migrations | `pressly/goose/v3` (SQL files) | Simple `-- +goose Up` / `-- +goose Down` |
| Cache & Rate Limit | Redis + `redis/go-redis/v9` | Standard Go client, TTL + atomic counters |
| Auth | HS256 JWT (`golang-jwt/jwt/v5`) | Simple single-user login via env credentials |
| Weather Provider | Stub/fixture adapter behind `WeatherProvider` | Unblocks development until live provider is chosen |
| Heat Metric | Heat Index only (behind `RiskCalculator` interface) | v1 scope; keeps WBGT pluggable later |
| Logging | stdlib `log/slog` (JSON) | Built-in structured logging |
| Config | Env vars via `internal/config` (stdlib only) | Already implemented & tested |

---

## 2. Package / Folder Structure

```text
weather-service-be/
├── cmd/
│   └── api/
│       └── main.go                  # Wiring, server start, graceful shutdown
├── configs/
│   └── thresholds/
│       └── v1.json                  # Versioned Heat Index thresholds (review required)
├── docs/
│   ├── PRD.md
│   ├── HLD.md
│   └── LLD.md
├── internal/
│   ├── config/                      # Env loader & validator (done)
│   ├── domain/                      # Entities, enums (RiskLevel), validation, sentinel errors
│   ├── engine/                      # Threshold loader + Heat Index calculator & risk mapper
│   ├── provider/                    # WeatherProvider interface, normalizer, retry client, stub adapter
│   ├── store/                       # Migrations + Postgres repositories (pgxpool)
│   ├── cache/                       # Redis client + RiskCache (TTL get/set) + RateLimiter
│   ├── service/                     # LocationService & RiskService (cache-first orchestration)
│   ├── auth/                        # HS256 JWT sign/verify + credential check
│   └── httpapi/                     # ServeMux routes, handlers, middleware, JSON error helper
├── api/
│   └── openapi.yaml                 # OpenAPI 3.0 contract (Day 5)
├── docker-compose.yml               # Local PostgreSQL & Redis
├── .env.example
├── Makefile
└── README.md
```

**Dependency rule (one direction only):**
`httpapi` → `service` → (`domain`, `engine`, `provider`, `store`, `cache`)

* `domain` depends on nothing.
* `engine` depends only on `domain`.
* `httpapi` never executes SQL or Redis commands directly.

---

## 3. Domain Model & Safety Rules (`internal/domain`)

### RiskLevel Enum
```go
type RiskLevel string

const (
    RiskUnknown  RiskLevel = "unknown"
    RiskLow      RiskLevel = "low"
    RiskModerate RiskLevel = "moderate"
    RiskHigh     RiskLevel = "high"
    RiskExtreme  RiskLevel = "extreme"
)
```
* **Zero/default safety:** Any missing, `NaN`, infinite, out-of-range, or stale reading maps to `RiskUnknown` — **never** `RiskLow`.

### Core Entities
* **`Profile`**: `ID` (UUID), `Language` (e.g. `"en"`), `LocationConsentAt` (`*time.Time`), `CreatedAt`, `UpdatedAt`.
* **`Location`**: `ID` (UUID), `ProfileID` (UUID), `Name` (1–120 chars), `Latitude` (`[-90, 90]`), `Longitude` (`[-180, 180]`), `CreatedAt`, `UpdatedAt`.
* **`ForecastPoint`**: `Hour` (`time.Time`, UTC truncated to hour), `TempC` (`*float64`), `HumidityPct` (`*float64`, `[0, 100]`), `Source` (`string`), `FetchedAt` (`time.Time`), `IsStale` (`bool`).
* **`RiskReading`**: `LocationID`, `Hour`, `TempC` (`*float64`), `HumidityPct` (`*float64`), `HeatIndexC` (`*float64`), `Level` (`RiskLevel`), `Source`, `FetchedAt`, `RuleVersion`.

### Sentinel Errors
* `ErrInvalidInput` → HTTP `400`
* `ErrUnauthorized` → HTTP `401`
* `ErrConsentRequired` → HTTP `403`
* `ErrNotFound` → HTTP `404`
* `ErrRateLimited` → HTTP `429`
* `ErrProviderUnavailable` → HTTP `503` (with `RiskUnknown` payload when serving `/risk`)

---

## 4. Heat Risk Engine (`internal/engine`)

### Versioned Threshold Config (`configs/thresholds/v1.json`)
> Marked clearly as **placeholder values pending qualified-person review**.

```json
{
  "version": "v1",
  "reviewed": false,
  "unit": "C",
  "bands": [
    { "level": "low",      "max_c": 27.0 },
    { "level": "moderate", "max_c": 32.0 },
    { "level": "high",     "max_c": 41.0 },
    { "level": "extreme",  "max_c": null }
  ]
}
```
Validation rules at load time:
* `version` non-empty.
* Bands ordered strictly ascending by `max_c`.
* Only the final band may have `max_c: null` (open upper bound).
* No duplicate or unknown `level` values.

### Heat Index Calculation (v1)
* Interface:
  ```go
  type Calculator interface {
      Evaluate(point domain.ForecastPoint) domain.RiskReading
  }
  ```
* If `point.IsStale`, `point.TempC == nil`, `point.HumidityPct == nil`, or humidity is outside `[0, 100]` → return `Level: RiskUnknown`, `HeatIndexC: nil`.
* Convert °C to °F, apply NOAA Steadman simple formula; when HI ≥ 80°F, apply the Rothfusz regression with NOAA low-humidity (< 13%, 80–112°F) and high-humidity (> 85%, 80–87°F) adjustments; convert back to °C rounded to 1 decimal.
* Map computed `HeatIndexC` to the first matching band and tag `RuleVersion`.

---

## 5. Database Schema (PostgreSQL + `goose`)

```sql
-- +goose Up
CREATE TABLE profiles (
    id                  UUID PRIMARY KEY,
    language            TEXT NOT NULL DEFAULT 'en',
    location_consent_at TIMESTAMPTZ,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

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
```

* Single-user seed row in `profiles` uses a deterministic ID so login and location ownership work out of the box.
* `UNIQUE (location_id, hour, fetched_time)` preserves risk history snapshots while preventing exact duplicates.

---

## 6. Redis Key Design (`internal/cache`)

| Purpose | Key | Value | TTL |
| --- | --- | --- | --- |
| Cached location risk | `risk:v1:{locationID}` | JSON `LocationRiskResponse` | `CACHE_TTL` (default `5m`) |
| Fixed-window rate limit | `rl:v1:{subject}:{windowUnix}` | Integer counter (`INCR` + `EXPIRE`) | `RATE_LIMIT_WINDOW` (default `1m`) |

* **Cache error behavior:** On Redis `GET` error (non-miss), log a warning and fall through to the provider rather than failing a valid user request.
* **Rate limit error behavior:** Fail-open with warning log if Redis is briefly unreachable (keeps API available for single-user v1).

---

## 7. Weather Provider Adapter (`internal/provider`)

```go
type Forecast struct {
    Source    string
    FetchedAt time.Time
    Current   domain.ForecastPoint
    Hourly    []domain.ForecastPoint
}

type WeatherProvider interface {
    FetchForecast(ctx context.Context, lat, lon float64) (Forecast, error)
}
```

* **Normalization & staleness check:**
  * Compare `now.Sub(FetchedAt) > maxDataAge` (`WEATHER_MAX_DATA_AGE`, default `15m`). If stale, mark points `IsStale = true` (which forces `RiskUnknown`).
  * Ensure hourly timestamps are UTC.
* **Resilience wrapper (used by `http` provider later):**
  * Per-attempt `context.WithTimeout` (`WEATHER_PROVIDER_TIMEOUT`, default `3s`).
  * Bounded retries (`WEATHER_PROVIDER_MAX_RETRIES`, default `2`) with exponential backoff + jitter on network errors, timeouts, `429`, and `5xx` only.
* **Stub/fixture adapter (v1):**
  * Loads deterministic hourly forecast fixtures (normal day, heatwave, missing humidity, stale timestamp) selectable for testing and local development.

---

## 8. Sequence Flow: `GET /v1/locations/{id}/risk`

```mermaid
sequenceDiagram
    participant C as Client
    participant H as HTTP Handler + Middleware
    participant S as RiskService
    participant R as Redis
    participant P as WeatherProvider
    participant E as Heat Risk Engine
    participant DB as PostgreSQL

    C->>H: GET /v1/locations/{id}/risk (Bearer JWT)
    H->>H: Verify JWT + check rate limit (Redis)
    H->>S: GetLocationRisk(ctx, profileID, locationID)
    S->>DB: GetLocation(profileID, locationID)
    DB-->>S: Location (or 404)
    S->>R: GET risk:v1:{locationID}
    alt Cache Hit
        R-->>S: Cached JSON
        S-->>H: LocationRiskResponse (cache_status="hit")
        H-->>C: 200 OK
    else Cache Miss / Expired
        S->>P: FetchForecast(ctx, lat, lon)
        alt Provider Error
            P-->>S: error
            S-->>H: UnknownRiskResponse (level="unknown")
            H-->>C: 503 Service Unavailable
        else Provider OK
            P-->>S: Forecast (source, fetched_at, points)
            S->>E: Evaluate current & hourly points
            E-->>S: []RiskReading (rule_version="v1")
            S->>DB: InsertReadings(readings)
            S->>R: SET risk:v1:{locationID} (TTL=5m)
            S-->>H: LocationRiskResponse (cache_status="miss")
            H-->>C: 200 OK
        end
    end
```

---

## 9. HTTP API Contracts (`internal/httpapi`)

### Endpoints

| Method | Path | Auth | Description |
| --- | --- | --- | --- |
| `GET` | `/healthz` | No | Liveness probe (`200 {"status":"ok"}`) |
| `GET` | `/readyz` | No | Readiness probe (Postgres + Redis ping) |
| `POST` | `/v1/auth/login` | No | Returns HS256 JWT for single-user credentials |
| `POST` | `/v1/locations` | JWT + Consent | Save a location (`201 Created`) |
| `GET` | `/v1/locations` | JWT | List saved locations (`200 OK`) |
| `GET` | `/v1/locations/{id}/risk` | JWT | Current + hourly heat risk (`200 OK` / `503` unknown) |

### Key Payloads

**`POST /v1/auth/login`**
```json
// Request
{ "username": "admin", "password": "change-me" }
// Response 200
{ "access_token": "<jwt>", "token_type": "Bearer", "expires_in": 86400 }
```

**`POST /v1/locations`**
```json
// Request
{ "name": "Home", "latitude": 17.385, "longitude": 78.4867, "consent": true }
// Response 201
{ "id": "uuid", "name": "Home", "latitude": 17.385, "longitude": 78.4867, "created_at": "..." }
```

**`GET /v1/locations/{id}/risk`**
```json
// Response 200
{
  "location_id": "uuid",
  "source": "stub-fixture",
  "fetched_time": "2026-12-29T04:00:00Z",
  "rule_version": "v1",
  "cache_status": "miss",
  "current": {
    "hour": "2026-12-29T04:00:00Z",
    "temperature_c": 34.5,
    "humidity_pct": 58,
    "heat_index_c": 41.2,
    "level": "extreme"
  },
  "hourly": [ /* same shape */ ]
}
```

**Error Envelope**
```json
{ "error": { "code": "invalid_input", "message": "latitude must be between -90 and 90" } }
```

* When provider fails with no valid cache: return `503 Service Unavailable` with `current.level = "unknown"` and `error.code = "provider_unavailable"`.

---

## 10. Configuration Reference

See [.env.example](../.env.example) and [internal/config/config.go](../internal/config/config.go) for the full list of environment variables, defaults, and validation rules.

---

## 11. Testing Strategy

| Layer | Approach |
| --- | --- |
| `internal/config` | Unit tests with `LoadFrom` map lookup |
| `internal/domain` | Boundary validation tests + safe `Unknown` defaults |
| `internal/engine` | Table-driven tests (NOAA reference values, boundaries, missing/stale → `Unknown`) |
| `internal/provider` | Contract tests against fixture JSON + `httptest.Server` timeout/retry tests |
| `internal/store` | Integration tests against local Docker Postgres |
| `internal/cache` | Tests for hit, miss, expiry, and rate-limit counter increment |
| `internal/service` | Unit tests with fake store/cache/provider covering all HLD branches |
| `internal/httpapi` | `httptest` handler/middleware tests (`200`, `201`, `400`, `401`, `403`, `404`, `429`, `503`) |
