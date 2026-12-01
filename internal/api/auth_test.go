package api

import (
	"net/http"
	"net/http/cookiejar"
	"testing"

	"forgejo.familybrown.org/dan/pi-musicbox/internal/auth"
)

func TestPINGuard(t *testing.T) {
	e := newEnv(t)
	e.srv.Auth = &auth.Auth{DB: e.db}
	jar, _ := cookiejar.New(nil)
	e.http = &http.Client{Jar: jar}

	// No PIN: everything open.
	if code := e.do("GET", "/api/schedules", nil, nil); code != 200 {
		t.Fatalf("open: %d", code)
	}
	// Set a PIN: this client gets a session.
	if code := e.do("PUT", "/api/auth/pin", map[string]string{"pin": "2468"}, nil); code != 204 {
		t.Fatalf("set pin: %d", code)
	}
	if code := e.do("GET", "/api/schedules", nil, nil); code != 200 {
		t.Errorf("with session: %d", code)
	}
	// A different phone, no cookie.
	e.http = &http.Client{}
	var body map[string]any
	if code := e.do("GET", "/api/schedules", nil, &body); code != 401 || body["pin_required"] != true {
		t.Errorf("no session: %d %v", code, body)
	}
	if code := e.do("POST", "/api/stop", nil, nil); code != 401 {
		t.Errorf("stop without session: %d", code)
	}
	if code := e.do("GET", "/api/status", nil, nil); code != 200 {
		t.Errorf("status should stay public: %d", code)
	}
	var st map[string]bool
	e.do("GET", "/api/auth", nil, &st)
	if !st["pin_set"] || st["authorized"] {
		t.Errorf("auth status %v", st)
	}
	if code := e.do("PUT", "/api/auth/pin", map[string]string{"pin": ""}, nil); code != 401 {
		t.Errorf("removed PIN without a session: %d", code)
	}
	if code := e.do("POST", "/api/auth/login", map[string]string{"pin": "1111"}, nil); code != 401 {
		t.Errorf("wrong PIN: %d", code)
	}
	// Log in on this phone.
	jar2, _ := cookiejar.New(nil)
	e.http = &http.Client{Jar: jar2}
	if code := e.do("POST", "/api/auth/login", map[string]string{"pin": "2468"}, nil); code != 204 {
		t.Fatalf("login: %d", code)
	}
	if code := e.do("GET", "/api/schedules", nil, nil); code != 200 {
		t.Errorf("after login: %d", code)
	}
	e.do("POST", "/api/auth/logout", nil, nil)
	if code := e.do("GET", "/api/schedules", nil, nil); code != 401 {
		t.Errorf("after logout: %d", code)
	}
}

func TestPINBackoffOverHTTP(t *testing.T) {
	e := newEnv(t)
	e.srv.Auth = &auth.Auth{DB: e.db}
	e.do("PUT", "/api/auth/pin", map[string]string{"pin": "2468"}, nil)
	e.http = &http.Client{}
	for i := 0; i < 5; i++ {
		e.do("POST", "/api/auth/login", map[string]string{"pin": "0000"}, nil)
	}
	var body map[string]any
	if code := e.do("POST", "/api/auth/login", map[string]string{"pin": "2468"}, &body); code != 429 || body["retry_after"] == nil {
		t.Errorf("after 5 wrong: %d %v", code, body)
	}
}
