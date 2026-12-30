package domain

import (
	"errors"
	"math"
	"strings"
	"testing"
	"time"
)

func floatPtr(v float64) *float64 { return &v }

func TestLocationValidate(t *testing.T) {
	tests := []struct {
		name    string
		loc     Location
		wantErr bool
	}{
		{
			name: "valid location",
			loc:  Location{Name: "Home", Latitude: 17.385, Longitude: 78.4867},
		},
		{
			name: "valid extreme bounds",
			loc:  Location{Name: "South Pole Edge", Latitude: -90, Longitude: 180},
		},
		{
			name: "valid max name length in unicode runes",
			loc:  Location{Name: strings.Repeat("a", MaxLocationNameLen), Latitude: 0, Longitude: 0},
		},
		{
			name:    "empty name",
			loc:     Location{Name: "   ", Latitude: 17.385, Longitude: 78.4867},
			wantErr: true,
		},
		{
			name:    "name too long",
			loc:     Location{Name: strings.Repeat("a", MaxLocationNameLen+1), Latitude: 0, Longitude: 0},
			wantErr: true,
		},
		{
			name:    "latitude below range",
			loc:     Location{Name: "Bad Lat", Latitude: -90.1, Longitude: 0},
			wantErr: true,
		},
		{
			name:    "latitude above range",
			loc:     Location{Name: "Bad Lat", Latitude: 90.1, Longitude: 0},
			wantErr: true,
		},
		{
			name:    "latitude NaN",
			loc:     Location{Name: "NaN Lat", Latitude: math.NaN(), Longitude: 0},
			wantErr: true,
		},
		{
			name:    "longitude out of range",
			loc:     Location{Name: "Bad Lon", Latitude: 0, Longitude: 181},
			wantErr: true,
		},
		{
			name:    "longitude Inf",
			loc:     Location{Name: "Inf Lon", Latitude: 0, Longitude: math.Inf(1)},
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.loc.Validate()
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				if !errors.Is(err, ErrInvalidInput) {
					t.Fatalf("expected errors.Is(err, ErrInvalidInput), got: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestProfileHasLocationConsent(t *testing.T) {
	now := time.Now().UTC()
	var zero time.Time

	if (Profile{}).HasLocationConsent() {
		t.Error("nil consent timestamp must return false")
	}
	if (Profile{LocationConsentAt: &zero}).HasLocationConsent() {
		t.Error("zero consent timestamp must return false")
	}
	if !(Profile{LocationConsentAt: &now}).HasLocationConsent() {
		t.Error("non-zero consent timestamp must return true")
	}
}

func TestRiskLevelSafeLevel(t *testing.T) {
	tests := []struct {
		in   RiskLevel
		want RiskLevel
	}{
		{RiskLow, RiskLow},
		{RiskModerate, RiskModerate},
		{RiskHigh, RiskHigh},
		{RiskExtreme, RiskExtreme},
		{RiskUnknown, RiskUnknown},
		{"", RiskUnknown},
		{"invalid", RiskUnknown},
	}

	for _, tc := range tests {
		if got := tc.in.SafeLevel(); got != tc.want {
			t.Errorf("RiskLevel(%q).SafeLevel() = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestForecastPointHasValidInputs(t *testing.T) {
	tests := []struct {
		name  string
		point ForecastPoint
		want  bool
	}{
		{
			name:  "valid normal point",
			point: ForecastPoint{TempC: floatPtr(32.5), HumidityPct: floatPtr(60)},
			want:  true,
		},
		{
			name:  "zero temp and zero humidity are valid readings",
			point: ForecastPoint{TempC: floatPtr(0), HumidityPct: floatPtr(0)},
			want:  true,
		},
		{
			name:  "stale point is invalid",
			point: ForecastPoint{TempC: floatPtr(32.5), HumidityPct: floatPtr(60), IsStale: true},
			want:  false,
		},
		{
			name:  "missing temp",
			point: ForecastPoint{HumidityPct: floatPtr(60)},
			want:  false,
		},
		{
			name:  "missing humidity",
			point: ForecastPoint{TempC: floatPtr(32.5)},
			want:  false,
		},
		{
			name:  "humidity above 100",
			point: ForecastPoint{TempC: floatPtr(32.5), HumidityPct: floatPtr(101)},
			want:  false,
		},
		{
			name:  "humidity below 0",
			point: ForecastPoint{TempC: floatPtr(32.5), HumidityPct: floatPtr(-1)},
			want:  false,
		},
		{
			name:  "NaN temp",
			point: ForecastPoint{TempC: floatPtr(math.NaN()), HumidityPct: floatPtr(50)},
			want:  false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.point.HasValidInputs(); got != tc.want {
				t.Errorf("HasValidInputs() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestNewUnknownReading(t *testing.T) {
	hour := time.Date(2026, 12, 29, 4, 0, 0, 0, time.UTC)
	fetched := hour.Add(-2 * time.Minute)

	got := NewUnknownReading("loc-1", hour, "stub-fixture", fetched, "v1")
	if got.Level != RiskUnknown {
		t.Fatalf("Level = %q, want %q", got.Level, RiskUnknown)
	}
	if got.HeatIndexC != nil || got.TempC != nil || got.HumidityPct != nil {
		t.Fatalf("expected nil numeric readings on unknown fallback, got %+v", got)
	}
	if got.LocationID != "loc-1" || got.Source != "stub-fixture" || got.RuleVersion != "v1" {
		t.Fatalf("metadata mismatch: %+v", got)
	}
}
