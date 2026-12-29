package domain

import (
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	MaxLocationNameLen = 120
	MinLatitude        = -90.0
	MaxLatitude        = 90.0
	MinLongitude       = -180.0
	MaxLongitude       = 180.0
)

// Profile represents the single user's preferences and consent state.
type Profile struct {
	ID                string     `json:"id"`
	Language          string     `json:"language"`
	LocationConsentAt *time.Time `json:"location_consent_at,omitempty"`
	CreatedAt         time.Time  `json:"created_at"`
	UpdatedAt         time.Time  `json:"updated_at"`
}

// HasLocationConsent reports whether the user has recorded location consent.
func (p Profile) HasLocationConsent() bool {
	return p.LocationConsentAt != nil && !p.LocationConsentAt.IsZero()
}

// Location represents a saved place whose heat risk the user monitors.
type Location struct {
	ID        string    `json:"id"`
	ProfileID string    `json:"profile_id"`
	Name      string    `json:"name"`
	Latitude  float64   `json:"latitude"`
	Longitude float64   `json:"longitude"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Validate checks name length and geographic coordinate bounds.
func (l Location) Validate() error {
	name := strings.TrimSpace(l.Name)
	runeCount := utf8.RuneCountInString(name)
	if runeCount == 0 {
		return fmt.Errorf("%w: location name must not be empty", ErrInvalidInput)
	}
	if runeCount > MaxLocationNameLen {
		return fmt.Errorf("%w: location name must be at most %d characters", ErrInvalidInput, MaxLocationNameLen)
	}

	if math.IsNaN(l.Latitude) || math.IsInf(l.Latitude, 0) || l.Latitude < MinLatitude || l.Latitude > MaxLatitude {
		return fmt.Errorf("%w: latitude must be between %.0f and %.0f", ErrInvalidInput, MinLatitude, MaxLatitude)
	}
	if math.IsNaN(l.Longitude) || math.IsInf(l.Longitude, 0) || l.Longitude < MinLongitude || l.Longitude > MaxLongitude {
		return fmt.Errorf("%w: longitude must be between %.0f and %.0f", ErrInvalidInput, MinLongitude, MaxLongitude)
	}

	return nil
}
