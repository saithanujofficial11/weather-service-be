# weather-service-be

Go REST backend for **Heatwave Early Warning and Heat Stress** — a personal, single-user, on-demand heat-risk API (Problem statement 26083).

Companion frontend: **[weather-service-fe](https://github.com/saithanujofficial11/weather-service-fe)** (React + TypeScript + Vite).

* Checks **Redis** first for fresh location risk data.
* On a cache miss/expiry, fetches hourly forecast data from either the deterministic **stub/fixture provider** or live **Open-Meteo** (`WEATHER_PROVIDER=http`), validates/normalizes it, and runs the internal **Heat Risk Engine** (NOAA Heat Index, versioned thresholds).
* Persists risk history in **PostgreSQL** and caches results in **Redis**.
* Safety rule: missing, invalid, or stale weather data **always produces `unknown`, never `low`**.

> **Out of scope in v1:** scheduled background workers, alerting/SMS/push notifications, WBGT calculation, and official IMD warning feed integration.

---

## Architecture

```mermaid
flowchart LR
  FE["weather-service-fe<br/>(React + TS + Vite)"] -->|Bearer JWT| API["weather-service-be<br/>(net/http + middleware)"]
  API --> RL["Redis Rate Limiter<br/>(atomic Lua script)"]
  API --> SVC["RiskService &<br/>LocationService"]
  SVC --> CACHE[("Redis 7<br/>risk:v1:{id}")]
  SVC --> DB[("PostgreSQL 16<br/>profiles / locations / risk_readings")]
  SVC --> PROV["ResilientProvider<br/>(timeout + backoff + jitter)"]
  PROV --> OM["Open-Meteo API<br/>(or Stub Fixtures)"]
  SVC --> ENG["Heat Index Engine<br/>(configs/thresholds/v1.json)"]
```

---

## Documentation

* [api/openapi.yaml](api/openapi.yaml) — OpenAPI 3.0.3 API specification
* [docs/LOCAL_DEV.md](docs/LOCAL_DEV.md) — Local development runbook (start, switch live/stub, test, stop, reset, troubleshooting)
* [docs/PRD.md](docs/PRD.md) — Product requirements & safety rules *(derived from the shared HLD PDF)*
* [docs/HLD.md](docs/HLD.md) — High-Level Design (architecture, data flow, targets, scope)
* [docs/LLD.md](docs/LLD.md) — Low-Level Design (packages, SQL schema, Redis keys, API contracts, sequence flow)

---

## Tech Stack

* **Go 1.26+** (stdlib `net/http` `ServeMux` + `log/slog`)
* **PostgreSQL 16** (`pgx/v5` + embedded `goose` SQL migrations)
* **Redis 7** (`go-redis/v9`) for caching and fixed-window rate limiting
* **Auth:** HS256 JWT (`golang-jwt/jwt/v5`, single-user login via environment credentials)
* **Observability & CI:** Zero-dependency Prometheus `/metrics`, multi-stage non-root Docker image, GitHub Actions CI + `.golangci.yml`

---

## Project Structure

```text
.github/workflows/
  ci.yml                # GitHub Actions: gofmt, go vet, go build, go test -race
api/
  openapi.yaml          # OpenAPI 3.0.3 contract
cmd/api/
  main.go               # Application wiring, migrations, HTTP server & graceful shutdown
configs/thresholds/
  v1.json               # Versioned Heat Index thresholds (review required before production)
docs/                   # PRD, HLD, and LLD
internal/
  auth/                 # HS256 JWT signing/verification & constant-time credential check
  cache/                # Redis client, RiskCache (TTL), and Lua fixed-window RateLimiter
  config/               # Environment config loader & validator
  domain/               # Entities, RiskLevel (SafeLevel), validation, sentinel errors
  engine/               # Heat Index calculator (NOAA Rothfusz) & threshold loader
  httpapi/              # ServeMux routes, handlers, middleware, JSON error envelope
  obs/                  # Zero-dependency Prometheus 0.0.4 metrics registry (/metrics)
  provider/             # WeatherProvider interface, normalizer, retry wrapper, stub + Open-Meteo HTTP adapters
  service/              # LocationService (consent) & cache-first RiskService
  store/                # Embedded goose SQL migrations, pgxpool helper, Postgres repositories
.dockerignore
.golangci.yml
Dockerfile              # Multi-stage golang:1.26-alpine -> alpine:3.21 non-root image
docker-compose.yml      # Local PostgreSQL, Redis, and API with healthchecks
```

---

## Run Locally From Scratch

### Prerequisites
* Go 1.26+ (tested with Go 1.27.5)
* Docker Desktop

### Option A — Full stack in Docker Compose *(easiest)*

**With deterministic stub data (default):**
```powershell
docker compose up -d --build
docker compose ps
```

**With live Open-Meteo weather data (no API key required):**
```powershell
$env:WEATHER_PROVIDER = "http"
$env:WEATHER_PROVIDER_BASE_URL = "https://api.open-meteo.com"
docker compose up -d --build
```

*(bash/zsh: `WEATHER_PROVIDER=http WEATHER_PROVIDER_BASE_URL=https://api.open-meteo.com docker compose up -d --build`)*

Migrations run automatically on startup via embedded `goose` SQL files.

### Option B — Databases in Docker, API via `go run`
```powershell
docker compose up -d postgres redis
$env:AUTH_JWT_SECRET = "dev-secret-change-me-at-least-32-chars"
$env:AUTH_USERNAME   = "admin"
$env:AUTH_PASSWORD   = "change-me"
go run ./cmd/api
```

### Quick API Walkthrough (`curl`)
```bash
# 1. Health, readiness & Prometheus metrics
curl http://localhost:8080/healthz
curl http://localhost:8080/readyz
curl http://localhost:8080/metrics

# 2. Login and capture JWT
TOKEN=$(curl -s -X POST http://localhost:8080/v1/auth/login \
  -H "Content-Type: application/json" \
  -d '{"username":"admin","password":"change-me"}' | jq -r .access_token)

# 3. Create a location (consent=true records location consent on the single user profile)
LOC_ID=$(curl -s -X POST http://localhost:8080/v1/locations \
  -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"name":"Home","latitude":17.385,"longitude":78.4867,"consent":true}' | jq -r .id)

# 4. List locations
curl -H "Authorization: Bearer $TOKEN" http://localhost:8080/v1/locations

# 5. Fetch heat risk twice: first is cache_status="miss", second is cache_status="hit"
curl -H "Authorization: Bearer $TOKEN" "http://localhost:8080/v1/locations/$LOC_ID/risk"
curl -H "Authorization: Bearer $TOKEN" "http://localhost:8080/v1/locations/$LOC_ID/risk"
```

---

## Testing

### Unit tests (no Docker required; Redis tests use `miniredis`)
```bash
go vet ./...
go test -count=1 ./...
```

### Postgres repository integration tests
With Postgres running (`docker compose up -d postgres`):

**PowerShell:**
```powershell
$env:TEST_POSTGRES_DSN = "postgres://postgres:postgres@localhost:5432/weather?sslmode=disable"
go test -v ./internal/store/...
```

**bash / zsh:**
```bash
TEST_POSTGRES_DSN="postgres://postgres:postgres@localhost:5432/weather?sslmode=disable" \
  go test -v ./internal/store/...
```

---

## Engineering Trade-offs (v1)

* **PostgreSQL + Redis instead of NoSQL:** Relational FKs and `UNIQUE (location_id, hour, fetched_time)` fit profiles/locations/snapshots cleanly, while Redis handles sub-millisecond hot reads and rate-limit counters.
* **Pointer weather fields (`*float64`):** Distinguishes missing readings (`nil` → `unknown`) from real `0°C` observations; `SafeLevel()` ensures zero/unrecognized values never default to `low`.
* **Graceful degradation:** Redis cache errors fall through to the provider (`cache_status: "unavailable"`); rate-limiter Redis errors fail open with a warning log; upstream failures return `503` with an `unknown` risk payload.
* **Atomic Lua rate limiting:** Runs `INCR` + `PEXPIRE` atomically in Redis so a crash cannot leave immortal keys.
* **Single-user HS256 JWT:** Keeps v1 minimal via env credentials; multi-user v2 would move to DB-backed accounts with `argon2id` hashing and refresh tokens.

---

## Key Configuration

| Variable | Default | Notes |
| --- | --- | --- |
| `HTTP_ADDR` | `:8080` | Server listen address |
| `POSTGRES_DSN` | `postgres://postgres:postgres@localhost:5432/weather?sslmode=disable` | PostgreSQL connection string |
| `REDIS_ADDR` | `localhost:6379` | Redis address |
| `CACHE_TTL` | `5m` | TTL for `risk:v1:{locationID}` |
| `RISK_RULE_VERSION` | `v1` | Loads `configs/thresholds/<version>.json` |
| `WEATHER_PROVIDER` | `stub` | `stub` (fixture adapter) or `http` (Open-Meteo) |
| `WEATHER_PROVIDER_BASE_URL` | *(empty)* | Required when `WEATHER_PROVIDER=http` (e.g. `https://api.open-meteo.com`) |
| `WEATHER_MAX_DATA_AGE` | `15m` | Older readings are marked stale → `unknown` |
| `RATE_LIMIT_REQUESTS` / `RATE_LIMIT_WINDOW` | `60` / `1m` | Fixed-window Redis limit (`429` + `Retry-After`) |
| `CORS_ALLOWED_ORIGINS` | `http://localhost:5173` | Comma-separated allowed browser origins |
| `AUTH_JWT_SECRET` | *(required)* | ≥ 32 characters, HS256 signing key |
| `AUTH_USERNAME` / `AUTH_PASSWORD` | *(required)* | Single-user login credentials |

> **Safety notice:** Placeholder heat-risk thresholds in [configs/thresholds/v1.json](configs/thresholds/v1.json) (`"reviewed": false`) must be reviewed by a qualified person before real-world use.
