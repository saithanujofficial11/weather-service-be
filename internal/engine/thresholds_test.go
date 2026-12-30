package engine

import (
	"math"
	"strings"
	"testing"

	"weather-service-be/internal/domain"
)

func TestLoadThresholds_V1(t *testing.T) {
	cfg, err := LoadThresholds("../../configs/thresholds/v1.json")
	if err != nil {
		t.Fatalf("expected v1 thresholds to load cleanly, got error: %v", err)
	}
	if cfg.Version != "v1" {
		t.Errorf("Version = %q, want %q", cfg.Version, "v1")
	}
	if cfg.Reviewed {
		t.Errorf("v1 placeholder thresholds should remain Reviewed=false until reviewed by a qualified person")
	}
	if len(cfg.Bands) != 4 {
		t.Fatalf("len(Bands) = %d, want 4", len(cfg.Bands))
	}
}

func TestThresholdConfigClassify(t *testing.T) {
	cfg, err := LoadThresholds("../../configs/thresholds/v1.json")
	if err != nil {
		t.Fatalf("load v1 thresholds: %v", err)
	}

	tests := []struct {
		name string
		hiC  float64
		want domain.RiskLevel
	}{
		{"cool", 20.0, domain.RiskLow},
		{"low upper bound", 27.0, domain.RiskLow},
		{"just above low", 27.1, domain.RiskModerate},
		{"moderate upper bound", 32.0, domain.RiskModerate},
		{"just above moderate", 32.1, domain.RiskHigh},
		{"high upper bound", 41.0, domain.RiskHigh},
		{"just above high", 41.1, domain.RiskExtreme},
		{"extreme", 52.0, domain.RiskExtreme},
		{"NaN maps to unknown", math.NaN(), domain.RiskUnknown},
		{"+Inf maps to unknown", math.Inf(1), domain.RiskUnknown},
		{"-Inf maps to unknown", math.Inf(-1), domain.RiskUnknown},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := cfg.Classify(tc.hiC); got != tc.want {
				t.Errorf("Classify(%v) = %q, want %q", tc.hiC, got, tc.want)
			}
		})
	}
}

func TestParseThresholds_ValidationErrors(t *testing.T) {
	tests := []struct {
		name    string
		json    string
		wantErr string
	}{
		{
			name:    "invalid json",
			json:    `{not-json}`,
			wantErr: "parse thresholds json",
		},
		{
			name:    "empty version",
			json:    `{"version":"","unit":"C","bands":[{"level":"low","max_c":27}]}`,
			wantErr: "version",
		},
		{
			name:    "unsupported unit",
			json:    `{"version":"v1","unit":"F","bands":[{"level":"low","max_c":80}]}`,
			wantErr: "unit",
		},
		{
			name:    "empty bands",
			json:    `{"version":"v1","unit":"C","bands":[]}`,
			wantErr: "at least one band",
		},
		{
			name:    "unknown level not allowed in config",
			json:    `{"version":"v1","unit":"C","bands":[{"level":"unknown","max_c":27}]}`,
			wantErr: "invalid level",
		},
		{
			name:    "duplicate level",
			json:    `{"version":"v1","unit":"C","bands":[{"level":"low","max_c":27},{"level":"low","max_c":32}]}`,
			wantErr: "duplicate level",
		},
		{
			name:    "non-ascending bounds",
			json:    `{"version":"v1","unit":"C","bands":[{"level":"low","max_c":32},{"level":"moderate","max_c":32}]}`,
			wantErr: "must be greater than previous",
		},
		{
			name:    "open upper bound before final band",
			json:    `{"version":"v1","unit":"C","bands":[{"level":"low","max_c":null},{"level":"high","max_c":40}]}`,
			wantErr: "nil max_c before the final band",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseThresholds([]byte(tc.json))
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got: %v", tc.wantErr, err)
			}
		})
	}
}
