# PRD: Heatwave Early Warning and Heat Stress

> **Note:** Only the HLD PDF (*Final design · 28 December 2026 · Problem statement 26083*) was shared in this session. This PRD is distilled from the product requirements, constraints, safety rules, and out-of-scope items stated inside that document. Replace or refine it if you have a separate source PRD.

## 1. Overview & Purpose

A **personal heat-safety web application for a single user** (with a dedicated Go REST backend, `weather-service-be`). The application retrieves hourly weather forecast data on demand, calculates hourly heat risk, and displays current and upcoming heat risk for saved locations.

## 2. Problem Statement

Problem statement **26083**: Provide clear, trustworthy, location-specific heat-stress risk information (current + hourly forecast) without overwhelming infrastructure or premature notification systems.

## 3. Target User

* **Single personal user** who signs in, saves one or more locations (with explicit location consent), and opens/refreshes the app to inspect current and upcoming heat risk.

## 4. Functional Requirements

| ID | Requirement | Priority |
| --- | --- | --- |
| FR-1 | **Sign-in / Authentication:** User must authenticate before managing locations or viewing risk data. | Must (v1) |
| FR-2 | **Location consent:** Obtain and enforce consent for location data before saving locations. | Must (v1) |
| FR-3 | **Save locations:** User can save named locations with latitude and longitude (`POST /v1/locations`). | Must (v1) |
| FR-4 | **View current & hourly risk:** User can retrieve current and upcoming hourly heat risk for a saved location (`GET /v1/locations/{id}/risk`). | Must (v1) |
| FR-5 | **On-demand refresh with caching:** Return cached results while fresh; on cache miss/expiry, fetch forecast, compute risk, persist history, and cache the updated result. | Must (v1) |
| FR-6 | **Versioned Heat Index risk calculation:** Calculate heat index from temperature & humidity and map it to a risk level using a versioned threshold rule set. | Must (v1) |
| FR-7 | **Risk history persistence:** Persist risk readings in PostgreSQL with source, fetched timestamp, and rule version. | Must (v1) |
| FR-8 | **Rate limiting:** Protect API endpoints using Redis-backed rate-limit counters. | Must (v1) |
| FR-9 | **User profile language:** Store basic user profile (`id`, `language`). | Should (v1) |
| FR-10 | **List saved locations / read history:** Support frontend views showing saved locations and available risk history. | Should (v1) |

## 5. Non-Functional Requirements & Quality Targets

* **Latency (cached reads):** p95 **< 300 ms** (proposed target).
* **Freshness:** Refresh expired data on the next user request; target freshness of **up to 5 minutes** where provider cadence and API limits allow.
* **Resilience:** External weather provider calls must use timeouts and bounded retries.
* **Observability:** Track provider latency, data age, cache hit/miss rates, and fetch failures.
* **Operability:** Single Go codebase and single API process for v1; no background worker required.
* **Extensibility:** Keep the API contract stable so a scheduled refresh worker, real weather provider, fallback provider, or WBGT metric can be added later.

## 6. Safety & Trust Requirements

1. **Missing or stale weather data must produce `Unknown`, never `Low`.**
2. If the weather provider is unavailable and no valid cached result exists, return an unavailable/`Unknown` response rather than presenting outdated data as current.
3. Official **IMD warnings** (if incorporated later) must be displayed **separately** from the app's calculated estimate.
4. **Heat-risk thresholds must be reviewed by a qualified person** before real-world use.

## 7. Explicitly Out of Scope (v1)

* Alert Service
* SMS delivery
* Push / app notifications
* Notification scheduling
* Notification preferences
* Notification delivery tracking
* Background scheduled Forecast Job

## 8. Decisions & Open Questions

### Locked-in for v1
* **Weather provider:** Stub/fixture provider behind an interface for initial development.
* **Heat metric:** Heat Index only in v1 (WBGT deferred).
* **Auth:** Simple HS256 JWT (single-user env/config credentials + `POST /v1/auth/login`).
* **Stack:** Go 1.22+ stdlib `net/http`, `pgx`, `goose` SQL migrations, PostgreSQL, Redis.

### Still Open (from HLD)
1. Which live forecast provider will be used in production, and do its terms permit this use?
2. Is an official IMD warning feed available for reuse?
3. Should a future pilot add WBGT alongside Heat Index?
