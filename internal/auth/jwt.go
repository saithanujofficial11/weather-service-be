package auth

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"weather-service-be/internal/config"
	"weather-service-be/internal/domain"
)

const minSecretLen = 32

// Manager validates single-user credentials and signs/verifies HS256 JWTs.
type Manager struct {
	secret   []byte
	issuer   string
	ttl      time.Duration
	username string
	password string
	now      func() time.Time
}

// NewManager constructs a Manager from AuthConfig.
func NewManager(cfg config.AuthConfig) (*Manager, error) {
	if len(cfg.JWTSecret) < minSecretLen {
		return nil, fmt.Errorf("%w: JWT secret must be at least %d characters", domain.ErrInvalidInput, minSecretLen)
	}
	if cfg.JWTTTL <= 0 {
		return nil, fmt.Errorf("%w: JWT TTL must be positive", domain.ErrInvalidInput)
	}
	if cfg.JWTIssuer == "" {
		return nil, fmt.Errorf("%w: JWT issuer must not be empty", domain.ErrInvalidInput)
	}
	if cfg.Username == "" || cfg.Password == "" {
		return nil, fmt.Errorf("%w: auth username and password must not be empty", domain.ErrInvalidInput)
	}
	return &Manager{
		secret:   []byte(cfg.JWTSecret),
		issuer:   cfg.JWTIssuer,
		ttl:      cfg.JWTTTL,
		username: cfg.Username,
		password: cfg.Password,
		now:      time.Now,
	}, nil
}

// CheckCredentials verifies username and password in constant time.
func (m *Manager) CheckCredentials(username, password string) bool {
	uOK := subtle.ConstantTimeCompare([]byte(username), []byte(m.username)) == 1
	pOK := subtle.ConstantTimeCompare([]byte(password), []byte(m.password)) == 1
	return uOK && pOK
}

// IssueToken signs a new HS256 JWT for subject and returns the token and its TTL in seconds.
func (m *Manager) IssueToken(subject string) (string, int64, error) {
	if subject == "" {
		return "", 0, fmt.Errorf("%w: token subject must not be empty", domain.ErrInvalidInput)
	}
	now := m.now().UTC()
	claims := jwt.RegisteredClaims{
		Issuer:    m.issuer,
		Subject:   subject,
		IssuedAt:  jwt.NewNumericDate(now),
		NotBefore: jwt.NewNumericDate(now),
		ExpiresAt: jwt.NewNumericDate(now.Add(m.ttl)),
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := tok.SignedString(m.secret)
	if err != nil {
		return "", 0, fmt.Errorf("sign jwt: %w", err)
	}
	return signed, int64(m.ttl.Seconds()), nil
}

// VerifyToken parses and validates an HS256 JWT, returning its subject or domain.ErrUnauthorized.
func (m *Manager) VerifyToken(tokenString string) (string, error) {
	if tokenString == "" {
		return "", fmt.Errorf("%w: missing token", domain.ErrUnauthorized)
	}
	var claims jwt.RegisteredClaims
	parsed, err := jwt.ParseWithClaims(
		tokenString,
		&claims,
		func(t *jwt.Token) (any, error) {
			if t.Method.Alg() != jwt.SigningMethodHS256.Alg() {
				return nil, fmt.Errorf("unexpected signing method %q", t.Method.Alg())
			}
			return m.secret, nil
		},
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithIssuer(m.issuer),
		jwt.WithExpirationRequired(),
		jwt.WithTimeFunc(m.now),
	)
	if err != nil || !parsed.Valid {
		if err == nil {
			err = errors.New("invalid token")
		}
		return "", fmt.Errorf("%w: %v", domain.ErrUnauthorized, err)
	}
	if claims.Subject == "" {
		return "", fmt.Errorf("%w: missing subject", domain.ErrUnauthorized)
	}
	return claims.Subject, nil
}
