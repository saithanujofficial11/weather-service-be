package httpapi

import (
	"encoding/json"
	"net/http"

	"weather-service-be/internal/store"
)

// Authenticator verifies single-user credentials and issues signed bearer tokens.
type Authenticator interface {
	TokenVerifier
	CheckCredentials(username, password string) bool
	IssueToken(subject string) (string, int64, error)
}

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type loginResponse struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	ExpiresIn   int64  `json:"expires_in"`
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if s.auth == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "authentication unavailable")
		return
	}
	var req loginRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_input", "invalid login payload")
		return
	}
	if !s.auth.CheckCredentials(req.Username, req.Password) {
		writeError(w, http.StatusUnauthorized, "unauthorized", "invalid username or password")
		return
	}
	token, expiresIn, err := s.auth.IssueToken(store.DefaultProfileID)
	if err != nil {
		s.logger.ErrorContext(r.Context(), "failed to issue jwt", "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to issue token")
		return
	}
	writeJSON(w, http.StatusOK, loginResponse{
		AccessToken: token,
		TokenType:   "Bearer",
		ExpiresIn:   expiresIn,
	})
}
