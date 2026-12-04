package api

import (
	"errors"
	"testing"
	"time"
)

func shortFade(t *testing.T) {
	w, p := fadeWait, fadePoll
	fadeWait, fadePoll = 100*time.Millisecond, 5*time.Millisecond
	t.Cleanup(func() { fadeWait, fadePoll = w, p })
}

func (f *fakeMusic) setState(s string) { f.mu.Lock(); f.state = s; f.mu.Unlock() }

func (e *env) goingDown() string {
	var st struct {
		GoingDown string `json:"going_down"`
	}
	e.do("GET", "/api/status", nil, &st)
	return st.GoingDown
}

func waitFor(t *testing.T, ch <-chan string) string {
	t.Helper()
	select {
	case s := <-ch:
		return s
	case <-time.After(5 * time.Second):
		t.Fatal("never went down")
		return ""
	}
}

func TestShutdownFadesFirst(t *testing.T) {
	shortFade(t)
	e := newEnv(t)
	if code := e.do("POST", "/api/system/shutdown", nil, nil); code != 501 {
		t.Errorf("without PowerOff: %d", code)
	}
	did := make(chan string, 2)
	e.srv.PowerOff = func() error {
		st, _ := e.mus.Status(t.Context())
		did <- "off while " + st.State
		return nil
	}
	e.srv.Reboot = func() error { did <- "reboot"; return nil }
	e.mus.setState("play")
	e.ctl.onStop = func() { time.AfterFunc(20*time.Millisecond, func() { e.mus.setState("stop") }) }

	if code := e.do("POST", "/api/system/shutdown", nil, nil); code != 202 {
		t.Fatalf("shutdown: %d", code)
	}
	if g := e.goingDown(); g != "shutdown" {
		t.Errorf("going_down = %q", g)
	}
	// Only one at a time.
	if code := e.do("POST", "/api/system/reboot", nil, nil); code != 409 {
		t.Errorf("reboot while shutting down: %d", code)
	}
	if got := waitFor(t, did); got != "off while stop" {
		t.Errorf("got %q", got)
	}
}

// A player that never stops doesn't keep the box on.
func TestShutdownDoesNotWaitForever(t *testing.T) {
	shortFade(t)
	e := newEnv(t)
	did := make(chan string, 1)
	e.srv.PowerOff = func() error { did <- "off"; return nil }
	e.mus.setState("play")
	e.do("POST", "/api/system/shutdown", nil, nil)
	waitFor(t, did)
}

// If systemd refuses, the music box carries on as before.
func TestRebootFails(t *testing.T) {
	shortFade(t)
	e := newEnv(t)
	e.srv.Reboot = func() error { return errors.New("denied") }
	e.mus.setState("play")
	e.ctl.onStop = func() { e.mus.setState("stop") }
	if code := e.do("POST", "/api/system/reboot", nil, nil); code != 202 {
		t.Fatalf("reboot: %d", code)
	}
	deadline := time.Now().Add(5 * time.Second)
	for e.goingDown() != "" {
		if time.Now().After(deadline) {
			t.Fatal("still going down")
		}
		time.Sleep(5 * time.Millisecond)
	}
	for {
		e.ctl.mu.Lock()
		n := e.ctl.resumed
		e.ctl.mu.Unlock()
		if n == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("schedule not resumed")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
