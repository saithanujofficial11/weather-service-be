# weather-service-be

Go REST backend for **Heatwave Early Warning and Heat Stress** — a personal, single-user, on-demand heat-risk API (Problem statement 26083).

* Checks **Redis** first for fresh location risk data.
* On a cache miss/expiry, fetches hourly forecast data from a weather provider (**stub/fixture provider in v1**), validates/normalizes it, and runs the internal **Heat Risk Engine** (NOAA Heat Index, versioned thresholds).
* Persists risk history in **PostgreSQL** and caches results in **Redis**.
* Safety rule: missing, invalid, or stale weather data **always produces `unknown`, never `low`**.

> **Out of scope in v1:** scheduled background workers, alerting/SMS/push notifications, WBGT calculation, and official IMD warning feed integration.

---

## Documentation

* [api/openapi.yaml](api/openapi.yaml) — OpenAPI 3.0.3 API specification
* [docs/PRD.md](docs/PRD.md) — Product requirements & safety rules *(derived from the shared HLD PDF)*
* [docs/HLD.md](docs/HLD.md) — High-Level Design (architecture, data flow, targets, scope)
* [docs/LLD.md](docs/LLD.md) — Low-Level Design (packages, SQL schema, Redis keys, API contracts, sequence flow)

---

## Tech Stack

* **Go 1.26+** (stdlib `net/http` `ServeMux` + `log/slog`)
* **PostgreSQL 16** (`pgx/v5` + embedded `goose` SQL migrations)
* **Redis 7** (`go-redis/v9`) for caching and fixed-window rate limiting
* **Auth:** HS256 JWT (`golang-jwt/jwt/v5`, single-user login via environment credentials)

---

## Project Structure

```text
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
  provider/             # WeatherProvider interface, normalizer, retry wrapper, stub adapter
  service/              # LocationService (consent) & cache-first RiskService
  store/                # Embedded goose SQL migrations, pgxpool helper, Postgres repositories
docker-compose.yml      # Local PostgreSQL & Redis with healthchecks
```

---

## Run Locally From Scratch

### Prerequisites
* Go 1.26+ (tested with Go 1.27.5)
* Docker Desktop (for PostgreSQL and Redis)

### 1. Start PostgreSQL and Redis
```bash
docker compose up -d
docker compose ps
```

### 2. Configure Environment
See [.env.example](.env.example) for all settings. At minimum, set the required auth variables (`AUTH_JWT_SECRET` must be at least 32 characters):

**PowerShell:**
```powershell
$env:AUTH_JWT_SECRET = "dev-secret-change-me-at-least-32-chars"
$env:AUTH_USERNAME   = "admin"
$env:AUTH_PASSWORD   = "change-me"
```

**bash / zsh:**
```bash
export AUTH_JWT_SECRET="dev-secret-change-me-at-least-32-chars"
export AUTH_USERNAME="admin"
export AUTH_PASSWORD="change-me"
```

### 3. Start the API Server
Migrations run automatically on startup via embedded `goose` SQL files.
```bash
go run ./cmd/api
```

### 4. Quick API Walkthrough (`curl`)
```bash
# 1. Health & readiness
curl http://localhost:8080/healthz
curl http://localhost:8080/readyz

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
With `docker compose up -d` running:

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

## Key Configuration

| Variable | Default | Notes |
| --- | --- | --- |
| `HTTP_ADDR` | `:8080` | Server listen address |
| `POSTGRES_DSN` | `postgres://postgres:postgres@localhost:5432/weather?sslmode=disable` | PostgreSQL connection string |
| `REDIS_ADDR` | `localhost:6379` | Redis address |
| `CACHE_TTL` | `5m` | TTL for `risk:v1:{locationID}` |
| `RISK_RULE_VERSION` | `v1` | Loads `configs/thresholds/<version>.json` |
| `WEATHER_PROVIDER` | `stub` | `stub` (fixture adapter) or `http` |
| `WEATHER_MAX_DATA_AGE` | `15m` | Older readings are marked stale → `unknown` |
| `RATE_LIMIT_REQUESTS` / `RATE_LIMIT_WINDOW` | `60` / `1m` | Fixed-window Redis limit (`429` + `Retry-After`) |
| `AUTH_JWT_SECRET` | *(required)* | ≥ 32 characters, HS256 signing key |
| `AUTH_USERNAME` / `AUTH_PASSWORD` | *(required)* | Single-user login credentials |

> **Safety notice:** Placeholder heat-risk thresholds in [configs/thresholds/v1.json](configs/thresholds/v1.json) (`"reviewed": false`) must be reviewed by a qualified person before real-world use.
