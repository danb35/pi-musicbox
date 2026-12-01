package panel

import (
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"
)

func newButton() (*Button, *atomic.Int32, *atomic.Int32) {
	var toggles, recovers atomic.Int32
	b := &Button{Hold: 80 * time.Millisecond, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Toggle: func() { toggles.Add(1) }, Recover: func() { recovers.Add(1) }}
	return b, &toggles, &recovers
}

func TestShortPressToggles(t *testing.T) {
	b, toggles, recovers := newButton()
	t0 := time.Now()
	b.Edge(true, t0)
	b.Edge(true, t0.Add(5*time.Millisecond)) // bounce while down
	b.Edge(false, t0.Add(200*time.Millisecond))
	b.Edge(false, t0.Add(210*time.Millisecond)) // bounce while up
	time.Sleep(120 * time.Millisecond)
	if toggles.Load() != 1 || recovers.Load() != 0 {
		t.Errorf("toggles %d recovers %d", toggles.Load(), recovers.Load())
	}
}

func TestHoldRecoversWithoutToggling(t *testing.T) {
	b, toggles, recovers := newButton()
	b.Edge(true, time.Now())
	time.Sleep(150 * time.Millisecond) // past Hold
	b.Edge(false, time.Now())
	time.Sleep(20 * time.Millisecond)
	if recovers.Load() != 1 || toggles.Load() != 0 {
		t.Errorf("toggles %d recovers %d", toggles.Load(), recovers.Load())
	}
}

func TestMediumPressDoesNothing(t *testing.T) {
	b, toggles, recovers := newButton()
	b.Hold = time.Hour
	t0 := time.Now()
	b.Edge(true, t0)
	b.Edge(false, t0.Add(3*time.Second))
	time.Sleep(20 * time.Millisecond)
	if toggles.Load() != 0 || recovers.Load() != 0 {
		t.Errorf("toggles %d recovers %d", toggles.Load(), recovers.Load())
	}
}

func TestLEDPatterns(t *testing.T) {
	l := &LED{}
	now := time.Now()
	lit := func(m Mode, period time.Duration) (n int) {
		for t := time.Duration(0); t < period; t += 5 * time.Millisecond {
			if l.on(m, t, now) {
				n++
			}
		}
		return n
	}
	if lit(Playing, time.Second) != 200 {
		t.Error("playing should be solid")
	}
	if n := lit(Hotspot, time.Second); n < 90 || n > 110 {
		t.Errorf("hotspot lit %d/200 samples, want about half", n)
	}
	if n := lit(Idle, 3*time.Second); n != 16 {
		t.Errorf("idle lit %d/600 samples, want an 80 ms blip", n)
	}
	l.Ack(now)
	if n := lit(Idle, time.Second); n < 90 || n > 110 {
		t.Errorf("ack lit %d/200", n)
	}
}
