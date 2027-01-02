package engine

import (
	"math"

	"weather-service-be/internal/domain"
)

// Calculator evaluates a normalized forecast point into a RiskReading.
// Keeping this behind an interface allows additional metrics (e.g. WBGT) later.
type Calculator interface {
	Evaluate(point domain.ForecastPoint) domain.RiskReading
}

// HeatIndexCalculator computes NOAA Heat Index (Steadman / Rothfusz) and maps
// it to a RiskLevel using a versioned ThresholdConfig.
type HeatIndexCalculator struct {
	thresholds ThresholdConfig
}

// Compile-time assertion that HeatIndexCalculator satisfies Calculator.
var _ Calculator = (*HeatIndexCalculator)(nil)

// NewHeatIndexCalculator validates thresholds and returns a HeatIndexCalculator.
func NewHeatIndexCalculator(thresholds ThresholdConfig) (*HeatIndexCalculator, error) {
	if err := thresholds.Validate(); err != nil {
		return nil, err
	}
	return &HeatIndexCalculator{thresholds: thresholds}, nil
}

// RuleVersion returns the active threshold rule version used by this calculator.
func (c *HeatIndexCalculator) RuleVersion() string {
	return c.thresholds.Version
}

// Evaluate computes the Heat Index and risk level for a single forecast point.
// Missing, non-finite, out-of-range, or stale inputs always produce RiskUnknown.
func (c *HeatIndexCalculator) Evaluate(point domain.ForecastPoint) domain.RiskReading {
	if !point.HasValidInputs() {
		return domain.NewUnknownReading("", point.Hour, point.Source, point.FetchedAt, c.thresholds.Version)
	}

	tempC := *point.TempC
	rh := *point.HumidityPct
	hiC := computeHeatIndexC(tempC, rh)
	level := c.thresholds.Classify(hiC)

	return domain.RiskReading{
		Hour:            point.Hour,
		TempC:           &tempC,
		HumidityPct:     &rh,
		HeatIndexC:      &hiC,
		WeatherCode:     point.WeatherCode,
		IsDay:           point.IsDay,
		WindSpeedKmh:    point.WindSpeedKmh,
		UVIndex:         point.UVIndex,
		PrecipitationMM: point.PrecipitationMM,
		Level:           level,
		Source:          point.Source,
		FetchedAt:       point.FetchedAt,
		RuleVersion:     c.thresholds.Version,
	}
}

// computeHeatIndexC implements the NOAA/NWS Heat Index calculation:
//  1. Convert °C to °F.
//  2. Compute the Steadman simple formula.
//  3. If the average with air temperature is >= 80°F, apply the Rothfusz
//     regression with NWS low- and high-humidity adjustments.
//  4. Convert back to °C rounded to 1 decimal place.
func computeHeatIndexC(tempC, rh float64) float64 {
	tF := tempC*9.0/5.0 + 32.0

	hiF := 0.5 * (tF + 61.0 + ((tF - 68.0) * 1.2) + (rh * 0.094))
	if (hiF+tF)/2.0 >= 80.0 {
		hiF = -42.379 +
			2.04901523*tF +
			10.14333127*rh -
			0.22475541*tF*rh -
			0.00683783*tF*tF -
			0.05481717*rh*rh +
			0.00122874*tF*tF*rh +
			0.00085282*tF*rh*rh -
			0.00000199*tF*tF*rh*rh

		if rh < 13.0 && tF >= 80.0 && tF <= 112.0 {
			adj := ((13.0 - rh) / 4.0) * math.Sqrt((17.0-math.Abs(tF-95.0))/17.0)
			hiF -= adj
		} else if rh > 85.0 && tF >= 80.0 && tF <= 87.0 {
			adj := ((rh - 85.0) / 10.0) * ((87.0 - tF) / 5.0)
			hiF += adj
		}
	}

	hiC := (hiF - 32.0) * 5.0 / 9.0
	return math.Round(hiC*10.0) / 10.0
}
