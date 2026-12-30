package engine

import (
	"math"
	"testing"
	"time"

	"weather-service-be/internal/domain"
)

func floatPtr(v float64) *float64 { return &v }

func mustLoadV1Calculator(t *testing.T) *HeatIndexCalculator {
	t.Helper()
	cfg, err := LoadThresholds("../../configs/thresholds/v1.json")
	if err != nil {
		t.Fatalf("load v1 thresholds: %v", err)
	}
	calc, err := NewHeatIndexCalculator(cfg)
	if err != nil {
		t.Fatalf("new calculator: %v", err)
	}
	return calc
}

func TestNewHeatIndexCalculator_InvalidThresholds(t *testing.T) {
	_, err := NewHeatIndexCalculator(ThresholdConfig{})
	if err == nil {
		t.Fatal("expected error for invalid empty ThresholdConfig, got nil")
	}
}

func TestHeatIndexCalculator_Evaluate(t *testing.T) {
	calc := mustLoadV1Calculator(t)
	hour := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	fetched := hour.Add(-1 * time.Minute)

	tests := []struct {
		name      string
		tempC     float64
		rh        float64
		wantHI    float64
		wantLevel domain.RiskLevel
		tolerance float64
	}{
		{
			name:      "cool dry day uses simple formula",
			tempC:     20.0,
			rh:        50.0,
			wantHI:    19.4,
			wantLevel: domain.RiskLow,
			tolerance: 0.2,
		},
		{
			name:      "NOAA reference 90F 50pct (~94.6F / 34.8C)",
			tempC:     32.222,
			rh:        50.0,
			wantHI:    34.8,
			wantLevel: domain.RiskHigh,
			tolerance: 0.1,
		},
		{
			name:      "NOAA reference 95F 60pct (~113.1F / 45.1C)",
			tempC:     35.0,
			rh:        60.0,
			wantHI:    45.1,
			wantLevel: domain.RiskExtreme,
			tolerance: 0.1,
		},
		{
			name:      "low humidity adjustment (100F 10pct -> 94.1F / 34.5C)",
			tempC:     37.778,
			rh:        10.0,
			wantHI:    34.5,
			wantLevel: domain.RiskHigh,
			tolerance: 0.1,
		},
		{
			name:      "high humidity adjustment (84F 90pct -> 98.3F / 36.9C)",
			tempC:     28.889,
			rh:        90.0,
			wantHI:    36.9,
			wantLevel: domain.RiskHigh,
			tolerance: 0.1,
		},
		{
			name:      "warm moderate day (28C 55pct)",
			tempC:     28.0,
			rh:        55.0,
			wantHI:    29.1,
			wantLevel: domain.RiskModerate,
			tolerance: 0.3,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			point := domain.ForecastPoint{
				Hour:        hour,
				TempC:       floatPtr(tc.tempC),
				HumidityPct: floatPtr(tc.rh),
				Source:      "stub-fixture",
				FetchedAt:   fetched,
			}

			got := calc.Evaluate(point)
			if got.HeatIndexC == nil {
				t.Fatalf("expected non-nil HeatIndexC, got nil (level=%q)", got.Level)
			}
			if math.Abs(*got.HeatIndexC-tc.wantHI) > tc.tolerance {
				t.Errorf("HeatIndexC = %.1f, want %.1f (±%.1f)", *got.HeatIndexC, tc.wantHI, tc.tolerance)
			}
			if got.Level != tc.wantLevel {
				t.Errorf("Level = %q, want %q (HI=%.1f)", got.Level, tc.wantLevel, *got.HeatIndexC)
			}
			if got.RuleVersion != "v1" || got.Source != "stub-fixture" || !got.FetchedAt.Equal(fetched) {
				t.Errorf("metadata mismatch: %+v", got)
			}
		})
	}
}

func TestHeatIndexCalculator_SafetyUnknown(t *testing.T) {
	calc := mustLoadV1Calculator(t)
	hour := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	fetched := hour.Add(-30 * time.Minute)

	tests := []struct {
		name  string
		point domain.ForecastPoint
	}{
		{
			name: "stale reading",
			point: domain.ForecastPoint{
				Hour: hour, TempC: floatPtr(35), HumidityPct: floatPtr(60),
				Source: "stub-fixture", FetchedAt: fetched, IsStale: true,
			},
		},
		{
			name: "missing temperature",
			point: domain.ForecastPoint{
				Hour: hour, HumidityPct: floatPtr(60),
				Source: "stub-fixture", FetchedAt: fetched,
			},
		},
		{
			name: "missing humidity",
			point: domain.ForecastPoint{
				Hour: hour, TempC: floatPtr(35),
				Source: "stub-fixture", FetchedAt: fetched,
			},
		},
		{
			name: "NaN temperature",
			point: domain.ForecastPoint{
				Hour: hour, TempC: floatPtr(math.NaN()), HumidityPct: floatPtr(50),
				Source: "stub-fixture", FetchedAt: fetched,
			},
		},
		{
			name: "humidity out of range high",
			point: domain.ForecastPoint{
				Hour: hour, TempC: floatPtr(30), HumidityPct: floatPtr(105),
				Source: "stub-fixture", FetchedAt: fetched,
			},
		},
		{
			name: "humidity out of range low",
			point: domain.ForecastPoint{
				Hour: hour, TempC: floatPtr(30), HumidityPct: floatPtr(-5),
				Source: "stub-fixture", FetchedAt: fetched,
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := calc.Evaluate(tc.point)
			if got.Level != domain.RiskUnknown {
				t.Fatalf("Level = %q, want %q", got.Level, domain.RiskUnknown)
			}
			if got.HeatIndexC != nil {
				t.Fatalf("expected nil HeatIndexC on unknown reading, got %v", *got.HeatIndexC)
			}
			if got.RuleVersion != "v1" {
				t.Fatalf("RuleVersion = %q, want %q", got.RuleVersion, "v1")
			}
		})
	}
}
