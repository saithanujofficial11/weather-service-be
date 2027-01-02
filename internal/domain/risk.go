package domain

import (
	"math"
	"time"
)

// RiskLevel classifies calculated heat-stress risk.
// Safety rule: missing or stale weather data MUST produce RiskUnknown, never RiskLow.
type RiskLevel string

const (
	RiskUnknown  RiskLevel = "unknown"
	RiskLow      RiskLevel = "low"
	RiskModerate RiskLevel = "moderate"
	RiskHigh     RiskLevel = "high"
	RiskExtreme  RiskLevel = "extreme"
)

// IsValid reports whether l is a recognized RiskLevel value.
func (l RiskLevel) IsValid() bool {
	switch l {
	case RiskUnknown, RiskLow, RiskModerate, RiskHigh, RiskExtreme:
		return true
	default:
		return false
	}
}

// SafeLevel returns l if recognized, otherwise RiskUnknown.
// This ensures zero values or unexpected strings never default to RiskLow.
func (l RiskLevel) SafeLevel() RiskLevel {
	if l.IsValid() {
		return l
	}
	return RiskUnknown
}

// CacheStatus describes how a risk response was fulfilled.
type CacheStatus string

const (
	CacheHit         CacheStatus = "hit"
	CacheMiss        CacheStatus = "miss"
	CacheUnavailable CacheStatus = "unavailable"
)

// ForecastPoint holds normalized weather inputs for a single hour.
// Pointer fields distinguish a missing reading (nil) from a real 0 value (e.g. 0°C).
type ForecastPoint struct {
	Hour            time.Time
	TempC           *float64
	HumidityPct     *float64
	WeatherCode     *int
	IsDay           *bool
	WindSpeedKmh    *float64
	UVIndex         *float64
	PrecipitationMM *float64
	Source          string
	FetchedAt       time.Time
	IsStale         bool
}

// HasValidInputs reports whether the point is fresh and has finite, in-range
// temperature and relative humidity values suitable for heat-index calculation.
func (p ForecastPoint) HasValidInputs() bool {
	if p.IsStale || p.TempC == nil || p.HumidityPct == nil {
		return false
	}
	temp := *p.TempC
	hum := *p.HumidityPct
	if math.IsNaN(temp) || math.IsInf(temp, 0) {
		return false
	}
	if math.IsNaN(hum) || math.IsInf(hum, 0) || hum < 0 || hum > 100 {
		return false
	}
	return true
}

// RiskReading stores the evaluated heat risk for a location and hour.
type RiskReading struct {
	LocationID      string    `json:"location_id,omitempty"`
	Hour            time.Time `json:"hour"`
	TempC           *float64  `json:"temperature_c"`
	HumidityPct     *float64  `json:"humidity_pct"`
	HeatIndexC      *float64  `json:"heat_index_c"`
	WeatherCode     *int      `json:"weather_code,omitempty"`
	IsDay           *bool     `json:"is_day,omitempty"`
	WindSpeedKmh    *float64  `json:"wind_speed_kmh,omitempty"`
	UVIndex         *float64  `json:"uv_index,omitempty"`
	PrecipitationMM *float64  `json:"precipitation_mm,omitempty"`
	Level           RiskLevel `json:"level"`
	Source          string    `json:"source"`
	FetchedAt       time.Time `json:"fetched_time"`
	RuleVersion     string    `json:"rule_version"`
}

// NewUnknownReading builds a safe fallback reading marked RiskUnknown with no heat index.
func NewUnknownReading(locationID string, hour time.Time, source string, fetchedAt time.Time, ruleVersion string) RiskReading {
	return RiskReading{
		LocationID:  locationID,
		Hour:        hour,
		Level:       RiskUnknown,
		Source:      source,
		FetchedAt:   fetchedAt,
		RuleVersion: ruleVersion,
	}
}

// LocationRiskResponse is the payload returned by GET /v1/locations/{id}/risk
// and cached in Redis.
type LocationRiskResponse struct {
	LocationID  string        `json:"location_id"`
	Source      string        `json:"source"`
	FetchedAt   time.Time     `json:"fetched_time"`
	RuleVersion string        `json:"rule_version"`
	CacheStatus CacheStatus   `json:"cache_status"`
	Current     RiskReading   `json:"current"`
	Hourly      []RiskReading `json:"hourly"`
}
