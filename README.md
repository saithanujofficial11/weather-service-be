# weather-service-be

Go REST backend for **Heatwave Early Warning and Heat Stress** — a personal, single-user, on-demand heat-risk API (Problem statement 26083).

* Checks **Redis** first for fresh location risk data.
* On a cache miss/expiry, fetches hourly forecast data from a weather provider (**stub/fixture provider in v1**), validates/normalizes it, and runs the internal **Heat Risk Engine** (Heat Index only, versioned thresholds).
* Persists risk history in **PostgreSQL** and caches results in **Redis**.
* Safety rule: missing or stale weather data **always produces `unknown`, never `low`**.

> **Out of scope in v1:** scheduled background workers, alerting/SMS/push notifications, WBGT calculation, and official IMD warning feed integration.

---

## Documentation

* [docs/PRD.md](docs/PRD.md) — Product requirements & safety rules *(derived from the shared HLD PDF)*
* [docs/HLD.md](docs/HLD.md) — High-Level Design (architecture, data flow, targets, scope)
* [docs/LLD.md](docs/LLD.md) — Low-Level Design (packages, SQL schema, Redis keys, API contracts, sequence flow)

---

## Tech Stack

* **Go 1.22+** (stdlib `net/http` `ServeMux` + `log/slog`)
* **PostgreSQL** (`pgx/v5` + `goose` SQL migrations)
* **Redis** (`go-redis/v9`) for caching and rate limiting
* **Auth:** HS256 JWT (single-user login via environment credentials)

---

## Project Structure

```text
cmd/api/              # Application entrypoint & graceful shutdown (upcoming)
configs/thresholds/   # Versioned heat-risk threshold configs (upcoming)
docs/                 # PRD, HLD, and LLD
internal/
  config/             # Environment config loader & validator (implemented)
  domain/             # Entities, RiskLevel, validation, errors (upcoming)
  engine/             # Heat Index calculator & threshold loader (upcoming)
  provider/           # WeatherProvider interface + stub adapter (upcoming)
  store/              # Migrations + Postgres repositories (upcoming)
  cache/              # Redis cache & rate limiter (upcoming)
  service/            # Location & cache-first Risk services (upcoming)
  auth/               # HS256 JWT helpers (upcoming)
  httpapi/            # HTTP handlers & middleware (upcoming)
```

---

## Getting Started

### Prerequisites
* Go 1.22+ (tested with Go 1.27.5)
* Docker Desktop (for local PostgreSQL and Redis)

### Run Tests (current state)
```bash
go vet ./...
go test -v ./...
```

### Configuration
Copy [.env.example](.env.example) to `.env` and adjust values as needed. Key settings include:
* `HTTP_ADDR`, `CACHE_TTL`, `RISK_RULE_VERSION`
* `POSTGRES_DSN`, `REDIS_ADDR`
* `WEATHER_PROVIDER` (`stub` or `http`), timeouts, and retries
* `AUTH_JWT_SECRET` (≥ 32 chars), `AUTH_USERNAME`, `AUTH_PASSWORD`
* `RATE_LIMIT_REQUESTS`, `RATE_LIMIT_WINDOW`

> **Safety notice:** Placeholder heat-risk thresholds require review by a qualified person before real-world use.

---

## Current Status

* **Completed:** Commit 1 — Go module, project hygiene, `.env.example`, `Makefile`, and `internal/config` (tested & passing).
* **Next:** Day 1 — `internal/domain` and `internal/engine` (Heat Index calculator + versioned thresholds).
