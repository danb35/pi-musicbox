package api

import (
	"errors"
	"math"
	"net/http"
	"strconv"

	"forgejo.familybrown.org/dan/pi-musicbox/internal/auth"
)

// SessionCookie holds the login session (§8.3).
const SessionCookie = "musicbox_session"

// public routes need no PIN: seeing what's playing and what's next stays
// open (§8.3), and logging in has to be possible.
func public(r *http.Request) bool {
	switch r.Method + " " + r.URL.Path {
	case "GET /api/status", "GET /api/events", "GET /api/auth", "POST /api/auth/login", "POST /api/auth/logout":
		return true
	}
	return false
}

func token(r *http.Request) string {
	if c, err := r.Cookie(SessionCookie); err == nil {
		return c.Value
	}
	return ""
}

// guard requires a session for everything except public routes once a PIN
// is set.
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.Auth == nil || public(r) || !s.Auth.PINSet(r.Context()) || s.Auth.Valid(r.Context(), token(r)) {
			next.ServeHTTP(w, r)
			return
		}
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "Enter the PIN to do that.", "pin_required": true})
	})
}

func setSession(w http.ResponseWriter, tok string) {
	http.SetCookie(w, &http.Cookie{
		Name: SessionCookie, Value: tok, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, MaxAge: int(auth.SessionLife.Seconds()),
	})
}

func clearSession(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: SessionCookie, Value: "", Path: "/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, MaxAge: -1})
}

func (s *Server) authStatus(w http.ResponseWriter, r *http.Request) {
	if s.Auth == nil {
		writeJSON(w, http.StatusOK, map[string]bool{"pin_set": false, "authorized": true})
		return
	}
	set := s.Auth.PINSet(r.Context())
	writeJSON(w, http.StatusOK, map[string]bool{"pin_set": set, "authorized": !set || s.Auth.Valid(r.Context(), token(r))})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if s.Auth == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	var b struct {
		PIN string `json:"pin"`
	}
	if err := decode(r, &b); err != nil {
		s.fail(w, r, err)
		return
	}
	tok, err := s.Auth.Login(r.Context(), b.PIN)
	var tm auth.TooMany
	switch {
	case errors.As(err, &tm):
		secs := int(math.Ceil(tm.Wait.Seconds()))
		w.Header().Set("Retry-After", strconv.Itoa(secs))
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": tm.Error(), "retry_after": secs})
	case errors.Is(err, auth.ErrWrongPIN):
		httpError(w, http.StatusUnauthorized, "Wrong PIN.")
	case err != nil:
		s.fail(w, r, err)
	default:
		setSession(w, tok)
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if s.Auth != nil {
		s.Auth.Logout(r.Context(), token(r))
	}
	clearSession(w)
	w.WriteHeader(http.StatusNoContent)
}

// setPIN sets, changes or (with "") removes the PIN. Guarded: once a PIN
// is set, only a logged-in phone can change it.
func (s *Server) setPIN(w http.ResponseWriter, r *http.Request) {
	if s.Auth == nil {
		httpError(w, http.StatusNotImplemented, "the PIN is off on this device")
		return
	}
	var b struct {
		PIN string `json:"pin"`
	}
	if err := decode(r, &b); err != nil {
		s.fail(w, r, err)
		return
	}
	tok, err := s.Auth.SetPIN(r.Context(), b.PIN)
	if errors.Is(err, auth.ErrBadPIN) {
		s.fail(w, r, badRequest{err})
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if tok != "" {
		setSession(w, tok)
	} else {
		clearSession(w)
	}
	w.WriteHeader(http.StatusNoContent)
}
