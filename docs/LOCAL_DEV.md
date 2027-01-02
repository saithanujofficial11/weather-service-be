# Local Development Guide (Backend + Frontend)

Practical runbook for starting, switching data sources, testing, stopping, and resetting the full **Heatwave Early Warning** stack locally on **Windows PowerShell** (with bash equivalents where different).

Companion frontend repo: **[weather-service-fe](https://github.com/saithanujofficial11/weather-service-fe)**

---

## 1. Prerequisites
- **Docker Desktop** (open and showing **Engine running**)
- **Go 1.26+** (only needed for `go test` or running the API outside Docker)
- **Node.js 22+** (for the Vite frontend)

> **Windows PowerShell note:** If `npm` fails with a script execution policy error (`npm.ps1 cannot be loaded`), use `npm.cmd` instead of `npm`.

---

## 2. Start Everything

### Backend (`weather-service-be` → `http://localhost:8080`)

**Option A — Live Open-Meteo weather (recommended for demos, no API key):**
```powershell
$env:WEATHER_PROVIDER = "http"
$env:WEATHER_PROVIDER_BASE_URL = "https://api.open-meteo.com"
docker compose up -d --build
```
*(bash/zsh: `WEATHER_PROVIDER=http WEATHER_PROVIDER_BASE_URL=https://api.open-meteo.com docker compose up -d --build`)*

**Option B — Deterministic stub fixtures (offline-safe):**
```powershell
docker compose up -d --build
```

Verify containers and probes:
```powershell
docker compose ps
curl.exe http://localhost:8080/healthz
curl.exe http://localhost:8080/readyz
curl.exe http://localhost:8080/metrics
```

Default dev login: **`admin` / `change-me`**

### Frontend (`weather-service-fe` → `http://localhost:5173`)
```powershell
cd path\to\weather-service-fe
npm.cmd install
npm.cmd run dev
```

---

## 3. Switch Between Stub & Live Weather
Redis caches responses under `risk:v1:{locationID}` for `CACHE_TTL` (default `5m`). Flush Redis after switching providers so you don't see stale cached data from the previous provider:

```powershell
# Switch to live Open-Meteo
$env:WEATHER_PROVIDER = "http"
$env:WEATHER_PROVIDER_BASE_URL = "https://api.open-meteo.com"
docker compose up -d --force-recreate api
docker exec weather-redis redis-cli FLUSHDB

# Switch back to stub fixtures
Remove-Item Env:WEATHER_PROVIDER, Env:WEATHER_PROVIDER_BASE_URL -ErrorAction SilentlyContinue
docker compose up -d --force-recreate api
docker exec weather-redis redis-cli FLUSHDB
```

---

## 4. Run Tests

**Backend unit tests (no Docker required; Redis tests use `miniredis`):**
```powershell
go vet ./...
go test -v -count=1 ./...
```

**Backend Postgres integration tests (requires `postgres` container running):**
```powershell
$env:TEST_POSTGRES_DSN = "postgres://postgres:postgres@localhost:5432/weather?sslmode=disable"
go test -v -count=1 ./internal/store/...
```

**Frontend typecheck & production build:**
```powershell
cd path\to\weather-service-fe
npm.cmd run build
```

---

## 5. Stop Servers

**Backend (stops & removes containers, keeps Postgres data):**
```powershell
docker compose down
```

**Frontend:**
- Press **`Ctrl + C`** in the Vite terminal window, or stop port `5173`:
  ```powershell
  Stop-Process -Id (Get-NetTCPConnection -LocalPort 5173).OwningProcess -Force
  ```

---

## 6. Full Reset (Wipe Local Database & Cache)
```powershell
docker compose down -v
docker compose up -d --build
```
Migrations and the seeded single-user profile row (`00000000-0000-0000-0000-000000000001`) re-apply automatically on startup.

---

## 7. Quick Troubleshooting

| Symptom | Cause / Fix |
| --- | --- |
| `open //./pipe/dockerDesktopLinuxEngine: ...` | Docker Desktop is not running. Open Docker Desktop and wait for **Engine running**. |
| `500 Internal Server Error` from Docker pipe | Docker Desktop backend VM is stuck. Right-click the Docker tray icon → **Restart**. |
| `npm.ps1 cannot be loaded` on Windows | Use `npm.cmd` (e.g. `npm.cmd install`, `npm.cmd run dev`). |
| `401 invalid username or password` | Verify default dev creds (`admin` / `change-me`, no trailing spaces), or check `docker exec weather-api env`. |
| Still seeing `stub-fixture` after switching to `http` | Flush Redis: `docker exec weather-redis redis-cli FLUSHDB`. |
| `weather-api` logs or crashes | Inspect with `docker compose logs -f api`. |
