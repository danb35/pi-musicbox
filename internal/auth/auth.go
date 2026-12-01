// Package auth is the optional PIN (DESIGN.md §8.3). Off by default; when
// a PIN is set, logging in with it issues a long-lived session cookie, and
// the API requires one for everything except viewing the status.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"regexp"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// Store persists the auth state (the database's JSON settings).
type Store interface {
	GetJSON(ctx context.Context, key string, v any) (bool, error)
	SetJSON(ctx context.Context, key string, v any) error
}

const (
	key = "auth"
	// SessionLife is how long a login lasts.
	SessionLife = 365 * 24 * time.Hour
	maxSessions = 50
	freeTries   = 5 // wrong PINs before the backoff starts
	maxBackoff  = 15 * time.Minute
)

type session struct {
	Hash    string    `json:"hash"` // SHA-256 of the token: the token itself isn't stored
	Expires time.Time `json:"expires"`
}

type state struct {
	PINHash  string    `json:"pin_hash,omitempty"`
	Sessions []session `json:"sessions,omitempty"`
}

// Errors from Login and SetPIN.
var (
	ErrWrongPIN = errors.New("wrong PIN")
	ErrBadPIN   = errors.New("the PIN must be 4–8 digits")
)

// TooMany means too many wrong PINs; try again after Wait.
type TooMany struct{ Wait time.Duration }

func (e TooMany) Error() string {
	return fmt.Sprintf("too many wrong PINs; try again in %s", e.Wait.Round(time.Second))
}

var pinRE = regexp.MustCompile(`^[0-9]{4,8}$`)

// Auth checks PINs and sessions.
type Auth struct {
	DB  Store
	Now func() time.Time // for tests

	mu       sync.Mutex
	failures int
	notUntil time.Time
	cost     int // bcrypt cost; tests lower it
}

func (a *Auth) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

func (a *Auth) load(ctx context.Context) (state, error) {
	var s state
	_, err := a.DB.GetJSON(ctx, key, &s)
	return s, err
}

// PINSet reports whether a PIN is set. On a read error it says yes, so a
// broken database fails closed.
func (a *Auth) PINSet(ctx context.Context) bool {
	s, err := a.load(ctx)
	return err != nil || s.PINHash != ""
}

func hashToken(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

// Valid reports whether token is a live session.
func (a *Auth) Valid(ctx context.Context, token string) bool {
	if token == "" {
		return false
	}
	s, err := a.load(ctx)
	if err != nil {
		return false
	}
	h, now := hashToken(token), a.now()
	for _, ss := range s.Sessions {
		if subtle.ConstantTimeCompare([]byte(ss.Hash), []byte(h)) == 1 && now.Before(ss.Expires) {
			return true
		}
	}
	return false
}

// Login checks pin and returns a new session token. Wrong PINs count
// toward an exponential backoff after the first few.
func (a *Auth) Login(ctx context.Context, pin string) (string, error) {
	a.mu.Lock()
	if wait := a.notUntil.Sub(a.now()); wait > 0 {
		a.mu.Unlock()
		return "", TooMany{wait}
	}
	a.mu.Unlock()

	s, err := a.load(ctx)
	if err != nil {
		return "", err
	}
	if s.PINHash == "" || bcrypt.CompareHashAndPassword([]byte(s.PINHash), []byte(pin)) != nil {
		a.mu.Lock()
		a.failures++
		if a.failures >= freeTries {
			d := time.Duration(math.Pow(2, float64(a.failures-freeTries))) * time.Second
			a.notUntil = a.now().Add(min(d, maxBackoff))
		}
		a.mu.Unlock()
		return "", ErrWrongPIN
	}
	a.mu.Lock()
	a.failures, a.notUntil = 0, time.Time{}
	a.mu.Unlock()

	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	token := hex.EncodeToString(b)
	now := a.now()
	live := s.Sessions[:0]
	for _, ss := range s.Sessions {
		if now.Before(ss.Expires) {
			live = append(live, ss)
		}
	}
	live = append(live, session{Hash: hashToken(token), Expires: now.Add(SessionLife)})
	if len(live) > maxSessions {
		live = live[len(live)-maxSessions:]
	}
	s.Sessions = live
	return token, a.DB.SetJSON(ctx, key, s)
}

// Logout ends one session.
func (a *Auth) Logout(ctx context.Context, token string) error {
	s, err := a.load(ctx)
	if err != nil {
		return err
	}
	h := hashToken(token)
	keep := s.Sessions[:0]
	for _, ss := range s.Sessions {
		if ss.Hash != h {
			keep = append(keep, ss)
		}
	}
	s.Sessions = keep
	return a.DB.SetJSON(ctx, key, s)
}

// SetPIN sets a new PIN ("" turns the PIN off) and ends every session, so
// other phones have to log in again. It returns a fresh session for the
// caller when a PIN is set.
func (a *Auth) SetPIN(ctx context.Context, pin string) (token string, err error) {
	var s state
	if pin != "" {
		if !pinRE.MatchString(pin) {
			return "", ErrBadPIN
		}
		cost := a.cost
		if cost == 0 {
			cost = bcrypt.DefaultCost
		}
		h, err := bcrypt.GenerateFromPassword([]byte(pin), cost)
		if err != nil {
			return "", err
		}
		s.PINHash = string(h)
	}
	if err := a.DB.SetJSON(ctx, key, s); err != nil {
		return "", err
	}
	if pin == "" {
		return "", nil
	}
	return a.Login(ctx, pin)
}

// Reset turns the PIN off (the recovery path: button hold or a file on the
// boot partition).
func (a *Auth) Reset(ctx context.Context) error {
	a.mu.Lock()
	a.failures, a.notUntil = 0, time.Time{}
	a.mu.Unlock()
	return a.DB.SetJSON(ctx, key, state{})
}
