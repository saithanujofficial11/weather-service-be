package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"strings"

	"weather-service-be/internal/domain"
)

// ThresholdBand maps an upper heat-index bound (inclusive, in °C) to a RiskLevel.
// A nil MaxC represents an open upper bound and is allowed only on the final band.
type ThresholdBand struct {
	Level domain.RiskLevel `json:"level"`
	MaxC  *float64         `json:"max_c"`
}

// ThresholdConfig defines a versioned set of heat-index risk bands.
type ThresholdConfig struct {
	Version  string          `json:"version"`
	Reviewed bool            `json:"reviewed"`
	Unit     string          `json:"unit"`
	Note     string          `json:"note,omitempty"`
	Bands    []ThresholdBand `json:"bands"`
}

// LoadThresholds reads and validates a threshold config JSON file from disk.
func LoadThresholds(path string) (ThresholdConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return ThresholdConfig{}, fmt.Errorf("read thresholds %q: %w", path, err)
	}
	return ParseThresholds(data)
}

// ParseThresholds unmarshals and validates threshold config JSON bytes.
func ParseThresholds(data []byte) (ThresholdConfig, error) {
	var cfg ThresholdConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return ThresholdConfig{}, fmt.Errorf("parse thresholds json: %w", err)
	}
	if err := cfg.Validate(); err != nil {
		return ThresholdConfig{}, err
	}
	return cfg, nil
}

// Validate checks schema invariants: non-empty version, Celsius unit, unique
// recognized non-unknown levels, strictly ascending bounds, and open bound last.
func (c ThresholdConfig) Validate() error {
	var errs []error

	if strings.TrimSpace(c.Version) == "" {
		errs = append(errs, errors.New("thresholds: version must not be empty"))
	}
	if strings.ToUpper(strings.TrimSpace(c.Unit)) != "C" {
		errs = append(errs, fmt.Errorf("thresholds: unsupported unit %q (want \"C\")", c.Unit))
	}
	if len(c.Bands) == 0 {
		errs = append(errs, errors.New("thresholds: at least one band is required"))
		return errors.Join(errs...)
	}

	seenLevels := make(map[domain.RiskLevel]struct{}, len(c.Bands))
	var prevMax *float64

	for i, band := range c.Bands {
		if !band.Level.IsValid() || band.Level == domain.RiskUnknown {
			errs = append(errs, fmt.Errorf("thresholds: band[%d] has invalid level %q", i, band.Level))
		} else if _, dup := seenLevels[band.Level]; dup {
			errs = append(errs, fmt.Errorf("thresholds: duplicate level %q", band.Level))
		} else {
			seenLevels[band.Level] = struct{}{}
		}

		isLast := i == len(c.Bands)-1
		if band.MaxC == nil {
			if !isLast {
				errs = append(errs, fmt.Errorf("thresholds: band[%d] (%q) has nil max_c before the final band", i, band.Level))
			}
			continue
		}

		maxC := *band.MaxC
		if math.IsNaN(maxC) || math.IsInf(maxC, 0) {
			errs = append(errs, fmt.Errorf("thresholds: band[%d] max_c must be finite", i))
			continue
		}
		if prevMax != nil && maxC <= *prevMax {
			errs = append(errs, fmt.Errorf("thresholds: band[%d] max_c %.2f must be greater than previous %.2f", i, maxC, *prevMax))
		}
		val := maxC
		prevMax = &val
	}

	return errors.Join(errs...)
}

// Classify maps a computed heat index (°C) to a RiskLevel using the configured bands.
// Non-finite inputs or unmatched values safely return domain.RiskUnknown, never RiskLow.
func (c ThresholdConfig) Classify(heatIndexC float64) domain.RiskLevel {
	if math.IsNaN(heatIndexC) || math.IsInf(heatIndexC, 0) {
		return domain.RiskUnknown
	}
	for _, band := range c.Bands {
		if band.MaxC == nil || heatIndexC <= *band.MaxC {
			return band.Level.SafeLevel()
		}
	}
	return domain.RiskUnknown
}
