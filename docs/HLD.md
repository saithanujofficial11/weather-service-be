# HLD: Heatwave Early Warning and Heat Stress

*Transcribed from the shared PDF: Final design · 28 December 2026 · Problem statement 26083.*

**Purpose:** A personal heat-safety application for one user. The Go REST API retrieves forecast data when required, calculates hourly heat risk, and presents current and upcoming risk for saved locations. The design does not include alerting or notification delivery.

---

## 1. Architecture

The application uses an **on-demand, cache-first** request flow:

1. The API checks **Redis** for a usable forecast/risk result.
2. On a cache miss or expiry, it fetches forecast data from the external **Weather API** provider.
3. It validates and normalizes the response, retaining source and timestamps.
4. It invokes the internal **Heat Risk Engine**.
5. It persists the risk readings in **PostgreSQL** and updates **Redis**.
6. It returns the current and hourly risk to the frontend.

```mermaid
flowchart TD
    FE["Frontend application\n(Dashboard, saved locations, hourly risk)"]
    API["Go REST API\n(Auth, location & risk endpoints)"]
    REDIS["Redis\n(Forecast cache & rate-limit counters)"]
    WEATHER["Weather API\n(External hourly forecast provider)"]
    ENGINE["Heat Risk Engine\n(Heat index & versioned risk thresholds)"]
    PG["PostgreSQL\n(Profile, locations & risk history)"]

    FE --> API
    API --> REDIS
    API --> WEATHER
    WEATHER --> ENGINE
    API --> ENGINE
    ENGINE --> PG
    API --> PG
```

> **Architecture decision:** A separate scheduled Forecast Job is **not** required for the initial version. Forecast retrieval and risk calculation run as part of the Go API request path when cached data is unavailable or expired.

---

## 2. Components and Responsibilities

| Component | Responsibility |
| --- | --- |
| **API service (Go, REST)** | Handles sign-in, location management, risk retrieval, request validation, and rate limits. Orchestrates cache lookup, provider access, risk calculation, and persistence. |
| **Weather API provider** | Supplies current and hourly forecast inputs, including temperature and humidity, subject to provider capabilities and terms. |
| **Heat Risk Engine** | Calculates heat index and maps it to a risk level using versioned threshold configuration. Implemented as an **internal Go module**, not a separate service. |
| **Redis** | Caches forecast/risk results and stores rate-limit counters. |
| **PostgreSQL** | Stores the user profile, saved locations, and risk history. |
| **Frontend application** | Displays current heat risk, hourly forecast, saved locations, and available risk history. Data is retrieved when the user opens or refreshes the app. |

The initial deployment can be a single Go codebase and one API process. No background worker is needed for the on-demand design.

---

## 3. Request and Data Flow

1. The user opens the application and selects a saved location.
2. The frontend calls `GET /v1/locations/{id}/risk`.
3. The API checks Redis for a non-expired result for that location.
4. If a valid cached result exists, the API returns it.
5. If the cache is missing or expired, the API fetches the forecast from the weather provider using timeouts and limited retries.
6. The API validates and normalizes the provider response, retaining its source and timestamps.
7. The Heat Risk Engine calculates the heat index and hourly risk levels using the active threshold-rule version.
8. The API stores the risk readings in PostgreSQL, updates Redis, and returns the current and hourly risk to the frontend.

---

## 4. Data Model

| Entity | Key fields |
| --- | --- |
| **Profile** | `id`, `language` |
| **Location** | `id`, `name`, `latitude`, `longitude` |
| **Risk reading** | `location`, `hour`, `temperature`, `humidity`, `index`, `level`, `source`, `fetched_time`, `rule_version` |

---

## 5. API Design

| Method | Endpoint | Purpose |
| --- | --- | --- |
| `POST` | `/v1/locations` | Save a location. |
| `GET` | `/v1/locations/{id}/risk` | Retrieve current and hourly heat risk. Performs a cache lookup and refreshes data on a cache miss or expiry. |

*(Auth sign-in and optional read endpoints such as listing saved locations are detailed in [LLD.md](LLD.md).)*

---

## 6. Cache and Refresh Behaviour

* Redis is checked before calling the external provider.
* Cached results are returned until their configured expiry.
* After expiry, the next request triggers a provider fetch and recalculation.
* Cache TTL should be configured against the provider's forecast update cadence, API limits, and desired freshness target.
* Because this design is on-demand, stored readings are not refreshed while nobody is using the application. If continuous refresh or precomputed readings become necessary later, a scheduled worker can be introduced **without changing the user-facing API contract**.

---

## 7. Failure Handling and Safety

* Missing or stale weather data **must produce `Unknown`, never `Low`**.
* Provider calls use timeouts and limited retries. A fallback provider may be added later.
* Official IMD warnings, if incorporated, are displayed separately from the application's calculated estimate.
* Heat-risk thresholds require review by a qualified person before real-world use.
* If the provider is unavailable and no valid cached result exists, return an appropriate unavailable/`Unknown` risk response rather than presenting an outdated value as current.

---

## 8. Quality Targets and Operations

* **Cached reads:** p95 under **300 ms** (proposed target).
* **Risk freshness:** Refresh expired data on the next request; target data freshness of up to **5 minutes** where provider cadence and availability support it.
* **Security & privacy:** Require sign-in and obtain consent for location data.
* **Monitoring:** Track provider latency, data age, cache hit/miss rates, and fetch failures.

---

## 9. Explicitly Out of Scope

* Alert Service
* SMS delivery
* Push/app notifications
* Notification scheduling
* Notification preferences
* Notification delivery tracking

---

## 10. Open Questions

* Which forecast provider will be used, and do its terms permit this use?
* Is an official IMD warning feed available for reuse?
* Should the pilot use heat index only, or include WBGT? *(v1 decision: Heat Index only.)*

---

## Final Design Summary

A lightweight, read-oriented heat-risk application. The frontend retrieves risk through the Go REST API; the API uses Redis to avoid unnecessary provider calls, calculates risk on cache miss/expiry, and stores risk history in PostgreSQL. There is no scheduled Forecast Job and no alerting or notification infrastructure in the initial version.
