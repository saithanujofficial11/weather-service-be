package domain

import "errors"

// Sentinel domain errors shared across service and HTTP layers.
// Wrap them with fmt.Errorf("%w: details", domain.ErrInvalidInput) so callers
// can match with errors.Is without coupling to error text.
var (
	ErrInvalidInput        = errors.New("invalid input")
	ErrUnauthorized        = errors.New("unauthorized")
	ErrConsentRequired     = errors.New("location consent required")
	ErrNotFound            = errors.New("not found")
	ErrRateLimited         = errors.New("rate limit exceeded")
	ErrProviderUnavailable = errors.New("weather provider unavailable")
)
