package auth

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

type memStore map[string][]byte

func (m memStore) GetJSON(_ context.Context, k string, v any) (bool, error) {
	b, ok := m[k]
	if !ok {
		return false, nil
	}
	return true, json.Unmarshal(b, v)
}
func (m memStore) SetJSON(_ context.Context, k string, v any) error {
	b, err := json.Marshal(v)
	m[k] = b
	return err
}

func newAuth() (*Auth, *time.Time) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	a := &Auth{DB: memStore{}, Now: func() time.Time { return now }, cost: 4}
	return a, &now
}

func TestPINLifecycle(t *testing.T) {
	a, now := newAuth()
	ctx := context.Background()
	if a.PINSet(ctx) {
		t.Fatal("PIN set by default")
	}
	if _, err := a.SetPIN(ctx, "12a4"); !errors.Is(err, ErrBadPIN) {
		t.Errorf("letters accepted: %v", err)
	}
	if _, err := a.SetPIN(ctx, "123"); !errors.Is(err, ErrBadPIN) {
		t.Errorf("3 digits accepted: %v", err)
	}
	mine, err := a.SetPIN(ctx, "2468")
	if err != nil || mine == "" || !a.PINSet(ctx) || !a.Valid(ctx, mine) {
		t.Fatalf("set: %q %v", mine, err)
	}
	other, err := a.Login(ctx, "2468")
	if err != nil || !a.Valid(ctx, other) || a.Valid(ctx, "forged") || a.Valid(ctx, "") {
		t.Fatalf("login: %v", err)
	}
	if _, err := a.Login(ctx, "0000"); !errors.Is(err, ErrWrongPIN) {
		t.Errorf("wrong PIN: %v", err)
	}
	// Changing the PIN logs everyone else out.
	mine, _ = a.SetPIN(ctx, "13579")
	if a.Valid(ctx, other) || !a.Valid(ctx, mine) {
		t.Error("sessions not reset on PIN change")
	}
	a.Logout(ctx, mine)
	if a.Valid(ctx, mine) {
		t.Error("logout didn't end the session")
	}
	// Sessions expire.
	tok, _ := a.Login(ctx, "13579")
	*now = now.Add(SessionLife + time.Minute)
	if a.Valid(ctx, tok) {
		t.Error("expired session still valid")
	}
	// Turning it off.
	a.SetPIN(ctx, "")
	if a.PINSet(ctx) {
		t.Error("PIN still set after removal")
	}
}

func TestBackoff(t *testing.T) {
	a, now := newAuth()
	ctx := context.Background()
	a.SetPIN(ctx, "2468")
	for i := 0; i < freeTries; i++ {
		if _, err := a.Login(ctx, "0000"); !errors.Is(err, ErrWrongPIN) {
			t.Fatalf("try %d: %v", i, err)
		}
	}
	var tm TooMany
	if _, err := a.Login(ctx, "2468"); !errors.As(err, &tm) || tm.Wait != time.Second {
		t.Fatalf("after 5 wrong: %v", err)
	}
	*now = now.Add(time.Second)
	a.Login(ctx, "0000") // 6th wrong → 2 s
	*now = now.Add(time.Second)
	if _, err := a.Login(ctx, "2468"); !errors.As(err, &tm) {
		t.Fatalf("backoff didn't grow: %v", err)
	}
	*now = now.Add(time.Second)
	if _, err := a.Login(ctx, "2468"); err != nil {
		t.Fatalf("right PIN after the wait: %v", err)
	}
	// Success resets the count.
	for i := 0; i < freeTries-1; i++ {
		a.Login(ctx, "0000")
	}
	if _, err := a.Login(ctx, "2468"); err != nil {
		t.Errorf("count not reset after success: %v", err)
	}
}

func TestReset(t *testing.T) {
	a, _ := newAuth()
	ctx := context.Background()
	tok, _ := a.SetPIN(ctx, "2468")
	a.Reset(ctx)
	if a.PINSet(ctx) || a.Valid(ctx, tok) {
		t.Error("reset left the PIN or a session")
	}
}
