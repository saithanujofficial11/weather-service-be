package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"weather-service-be/internal/domain"
)

// ProfileStore is the subset of store.ProfileRepo required by LocationService.
type ProfileStore interface {
	Get(ctx context.Context, id string) (domain.Profile, error)
	SetLocationConsent(ctx context.Context, id string, at *time.Time) error
}

// LocationStore is the subset of store.LocationRepo required by LocationService.
type LocationStore interface {
	Create(ctx context.Context, l domain.Location) (domain.Location, error)
	Get(ctx context.Context, profileID, id string) (domain.Location, error)
	ListByProfile(ctx context.Context, profileID string) ([]domain.Location, error)
}

// CreateLocationInput carries user input for POST /v1/locations.
type CreateLocationInput struct {
	Name      string
	Latitude  float64
	Longitude float64
	Consent   bool
}

// LocationService enforces location consent rules before persisting saved locations.
type LocationService struct {
	profiles  ProfileStore
	locations LocationStore
	now       func() time.Time
}

// NewLocationService constructs a LocationService.
func NewLocationService(profiles ProfileStore, locations LocationStore) *LocationService {
	return &LocationService{
		profiles:  profiles,
		locations: locations,
		now:       time.Now,
	}
}

// CreateLocation validates input, ensures location consent is recorded, and saves the location.
func (s *LocationService) CreateLocation(ctx context.Context, profileID string, in CreateLocationInput) (domain.Location, error) {
	loc := domain.Location{
		ProfileID: profileID,
		Name:      strings.TrimSpace(in.Name),
		Latitude:  in.Latitude,
		Longitude: in.Longitude,
	}
	if err := loc.Validate(); err != nil {
		return domain.Location{}, err
	}

	profile, err := s.profiles.Get(ctx, profileID)
	if err != nil {
		return domain.Location{}, err
	}
	if !profile.HasLocationConsent() {
		if !in.Consent {
			return domain.Location{}, fmt.Errorf("%w: accept location consent before saving locations", domain.ErrConsentRequired)
		}
		now := s.now().UTC()
		if err := s.profiles.SetLocationConsent(ctx, profileID, &now); err != nil {
			return domain.Location{}, err
		}
	}

	return s.locations.Create(ctx, loc)
}

// ListLocations returns all saved locations owned by profileID.
func (s *LocationService) ListLocations(ctx context.Context, profileID string) ([]domain.Location, error) {
	return s.locations.ListByProfile(ctx, profileID)
}

// GetLocation returns a single saved location owned by profileID.
func (s *LocationService) GetLocation(ctx context.Context, profileID, locationID string) (domain.Location, error) {
	return s.locations.Get(ctx, profileID, locationID)
}
