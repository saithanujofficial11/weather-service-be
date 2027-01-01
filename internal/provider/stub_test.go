package provider

import (
	"context"
	"errors"
	"testing"
	"time"

	"weather-service-be/internal/domain"
	"weather-service-be/internal/engine"
)

func TestNewStubProvider_Validation(t *testing.T) {
	p, err := NewStubProvider("", nil)
	if err != nil {
		t.Fatalf("empty scenario should default to normal: %v", err)
	}
	if p.scenario != ScenarioNormal {
		t.Errorf("scenario = %q, want %q", p.scenario, ScenarioNormal)
	}
	if _, err := NewStubProvider("hurricane", nil); !errors.Is(err, domain.ErrInvalidInput) {
		t.Errorf("invalid scenario: want ErrInvalidInput, got %v", err)
	}
}

func TestStubProvider_AllScenarios(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 30, 0, 0, time.UTC)
	thresholds, err := engine.LoadThresholds("../../configs/thresholds/v1.json")
	if err != nil {
		t.Fatalf("load thresholds: %v", err)
	}
	calc, err := engine.NewHeatIndexCalculator(thresholds)
	if err != nil {
		t.Fatalf("new calculator: %v", err)
	}

	tests := []struct {
		scenario    Scenario
		wantValid   bool
		wantStale   bool
		wantUnknown bool
		wantMinRisk domain.RiskLevel
	}{
		{scenario: ScenarioNormal, wantValid: true, wantStale: false, wantUnknown: false},
		{scenario: ScenarioHeatwave, wantValid: true, wantStale: false, wantUnknown: false, wantMinRisk: domain.RiskHigh},
		{scenario: ScenarioMissingHumidity, wantValid: false, wantStale: false, wantUnknown: true},
		{scenario: ScenarioStale, wantValid: false, wantStale: true, wantUnknown: true},
	}

	for _, tc := range tests {
		t.Run(string(tc.scenario), func(t *testing.T) {
			stub, err := NewStubProvider(tc.scenario, func() time.Time { return now })
			if err != nil {
				t.Fatal(err)
			}
			raw, err := stub.FetchForecast(context.Background(), 17.385, 78.4867)
			if err != nil {
				t.Fatalf("FetchForecast: %v", err)
			}
			f := Normalize(raw, now, 15*time.Minute)
			if f.Source != StubSource {
				t.Errorf("source = %q, want %q", f.Source, StubSource)
			}
			if len(f.Hourly) != 6 {
				t.Fatalf("len(hourly) = %d, want 6", len(f.Hourly))
			}
			if f.Current.IsStale != tc.wantStale {
				t.Errorf("IsStale = %v, want %v", f.Current.IsStale, tc.wantStale)
			}
			if f.Current.HasValidInputs() != tc.wantValid {
				t.Errorf("HasValidInputs = %v, want %v", f.Current.HasValidInputs(), tc.wantValid)
			}

			reading := calc.Evaluate(f.Current)
			if tc.wantUnknown && reading.Level != domain.RiskUnknown {
				t.Errorf("level = %q, want unknown", reading.Level)
			}
			if !tc.wantUnknown && reading.Level == domain.RiskUnknown {
				t.Errorf("unexpected unknown risk for %s: %+v", tc.scenario, reading)
			}
			if tc.wantMinRisk == domain.RiskHigh && reading.Level != domain.RiskHigh && reading.Level != domain.RiskExtreme {
				t.Errorf("expected high/extreme for heatwave, got %q (HI=%v)", reading.Level, reading.HeatIndexC)
			}
		})
	}
}

func TestStubProvider_CanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	stub, err := NewStubProvider(ScenarioNormal, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := stub.FetchForecast(ctx, 0, 0); !errors.Is(err, context.Canceled) {
		t.Errorf("want context.Canceled, got %v", err)
	}
}
