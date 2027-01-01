package auth

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"weather-service-be/internal/config"
	"weather-service-be/internal/domain"
)

func testAuthConfig() config.AuthConfig {
	return config.AuthConfig{
		JWTSecret: strings.Repeat("s", 32),
		JWTTTL:    time.Hour,
		JWTIssuer: "weather-service-be",
		Username:  "admin",
		Password:  "correct-horse-battery",
	}
}

func TestManager_Credentials(t *testing.T) {
	m, err := NewManager(testAuthConfig())
	if err != nil {
		t.Fatal(err)
	}
	if !m.CheckCredentials("admin", "correct-horse-battery") {
		t.Error("expected valid credentials to pass")
	}
	if m.CheckCredentials("admin", "wrong") {
		t.Error("expected wrong password to fail")
	}
	if m.CheckCredentials("other", "correct-horse-battery") {
		t.Error("expected wrong username to fail")
	}
}

func TestManager_IssueAndVerify(t *testing.T) {
	fixed := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	m, err := NewManager(testAuthConfig())
	if err != nil {
		t.Fatal(err)
	}
	m.now = func() time.Time { return fixed }

	token, expiresIn, err := m.IssueToken("profile-1")
	if err != nil {
		t.Fatalf("IssueToken: %v", err)
	}
	if expiresIn != 3600 {
		t.Errorf("expiresIn = %d, want 3600", expiresIn)
	}

	sub, err := m.VerifyToken(token)
	if err != nil || sub != "profile-1" {
		t.Fatalf("VerifyToken: sub=%q err=%v", sub, err)
	}

	// Expired token
	m.now = func() time.Time { return fixed.Add(2 * time.Hour) }
	if _, err := m.VerifyToken(token); !errors.Is(err, domain.ErrUnauthorized) {
		t.Errorf("expired: want ErrUnauthorized, got %v", err)
	}

	// Wrong secret
	otherCfg := testAuthConfig()
	otherCfg.JWTSecret = strings.Repeat("x", 32)
	other, _ := NewManager(otherCfg)
	other.now = func() time.Time { return fixed }
	if _, err := other.VerifyToken(token); !errors.Is(err, domain.ErrUnauthorized) {
		t.Errorf("wrong secret: want ErrUnauthorized, got %v", err)
	}

	// Wrong algorithm (HS384)
	m.now = func() time.Time { return fixed }
	hs384 := jwt.NewWithClaims(jwt.SigningMethodHS384, jwt.RegisteredClaims{
		Issuer:    "weather-service-be",
		Subject:   "profile-1",
		ExpiresAt: jwt.NewNumericDate(fixed.Add(time.Hour)),
	})
	badAlg, _ := hs384.SignedString([]byte(testAuthConfig().JWTSecret))
	if _, err := m.VerifyToken(badAlg); !errors.Is(err, domain.ErrUnauthorized) {
		t.Errorf("HS384: want ErrUnauthorized, got %v", err)
	}

	// Wrong issuer
	wrongIssCfg := testAuthConfig()
	wrongIssCfg.JWTIssuer = "other-issuer"
	wrongIss, _ := NewManager(wrongIssCfg)
	wrongIss.now = func() time.Time { return fixed }
	if _, err := wrongIss.VerifyToken(token); !errors.Is(err, domain.ErrUnauthorized) {
		t.Errorf("wrong issuer: want ErrUnauthorized, got %v", err)
	}
}
