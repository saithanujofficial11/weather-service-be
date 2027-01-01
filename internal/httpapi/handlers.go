package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"weather-service-be/internal/domain"
	"weather-service-be/internal/service"
)

// LocationService is the subset of service.LocationService used by HTTP handlers.
type LocationService interface {
	CreateLocation(ctx context.Context, profileID string, in service.CreateLocationInput) (domain.Location, error)
	ListLocations(ctx context.Context, profileID string) ([]domain.Location, error)
}

// RiskService is the subset of service.RiskService used by HTTP handlers.
type RiskService interface {
	GetLocationRisk(ctx context.Context, profileID, locationID string) (domain.LocationRiskResponse, error)
}

type createLocationRequest struct {
	Name      string  `json:"name"`
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
	Consent   bool    `json:"consent"`
}

type riskUnavailablePayload struct {
	domain.LocationRiskResponse
	Error apiErrorBody `json:"error"`
}

func (s *Server) handleCreateLocation(w http.ResponseWriter, r *http.Request) {
	profileID := SubjectFromContext(r.Context())
	var req createLocationRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_input", "invalid location payload")
		return
	}

	loc, err := s.locations.CreateLocation(r.Context(), profileID, service.CreateLocationInput{
		Name:      req.Name,
		Latitude:  req.Latitude,
		Longitude: req.Longitude,
		Consent:   req.Consent,
	})
	if err != nil {
		status, code, msg := mapDomainError(err)
		writeError(w, status, code, msg)
		return
	}
	writeJSON(w, http.StatusCreated, loc)
}

func (s *Server) handleListLocations(w http.ResponseWriter, r *http.Request) {
	profileID := SubjectFromContext(r.Context())
	locs, err := s.locations.ListLocations(r.Context(), profileID)
	if err != nil {
		status, code, msg := mapDomainError(err)
		writeError(w, status, code, msg)
		return
	}
	if locs == nil {
		locs = []domain.Location{}
	}
	writeJSON(w, http.StatusOK, locs)
}

func (s *Server) handleGetLocationRisk(w http.ResponseWriter, r *http.Request) {
	profileID := SubjectFromContext(r.Context())
	locationID := strings.TrimSpace(r.PathValue("id"))
	if locationID == "" {
		writeError(w, http.StatusBadRequest, "invalid_input", "location id is required")
		return
	}

	resp, err := s.risks.GetLocationRisk(r.Context(), profileID, locationID)
	if err != nil {
		if errors.Is(err, domain.ErrProviderUnavailable) {
			resp.Current.Level = domain.RiskUnknown
			writeJSON(w, http.StatusServiceUnavailable, riskUnavailablePayload{
				LocationRiskResponse: resp,
				Error: apiErrorBody{
					Code:    "provider_unavailable",
					Message: err.Error(),
				},
			})
			return
		}
		status, code, msg := mapDomainError(err)
		writeError(w, status, code, msg)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}
