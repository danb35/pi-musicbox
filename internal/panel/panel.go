// Package panel drives the optional physical controls (DESIGN.md §7.7):
// a button (short press = play/stop, 10 s hold = recovery) and a status
// LED (solid = playing, slow blink = idle, fast blink = hotspot).
package panel

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// Button timings.
const (
	DefaultHold = 10 * time.Second        // hold this long for recovery
	shortMax    = 1500 * time.Millisecond // a press longer than this (but shorter than Hold) does nothing
)

// Button turns press/release edges into actions.
type Button struct {
	Toggle  func() // short press: play/stop
	Recover func() // held for Hold: PIN off + setup hotspot (§7.7, §8.3)
	Hold    time.Duration
	Log     *slog.Logger

	mu     sync.Mutex
	downAt time.Time
	timer  *time.Timer
	fired  bool
	gen    int
}

// Edge reports the button going down (pressed) or up.
func (b *Button) Edge(pressed bool, now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	hold := b.Hold
	if hold == 0 {
		hold = DefaultHold
	}
	if pressed {
		if !b.downAt.IsZero() {
			return // already down (bounce)
		}
		b.downAt, b.fired = now, false
		b.gen++
		gen := b.gen
		b.timer = time.AfterFunc(hold, func() {
			b.mu.Lock()
			if b.gen != gen || b.downAt.IsZero() {
				b.mu.Unlock()
				return
			}
			b.fired = true
			b.mu.Unlock()
			b.Log.Warn("button held: recovery (PIN off, setup hotspot)")
			if b.Recover != nil {
				b.Recover()
			}
		})
		return
	}
	if b.downAt.IsZero() {
		return
	}
	held := now.Sub(b.downAt)
	b.downAt = time.Time{}
	if b.timer != nil {
		b.timer.Stop()
	}
	if !b.fired && held < shortMax && b.Toggle != nil {
		go b.Toggle()
	}
}

// Mode is what the LED shows.
type Mode int

const (
	Idle    Mode = iota // slow blip
	Playing             // solid
	Hotspot             // fast blink
)

// LED blinks a pattern for the current mode.
type LED struct {
	Set  func(on bool) error
	Mode func() Mode

	mu     sync.Mutex
	ackTil time.Time
}

// Ack flashes rapidly for a couple of seconds (confirms the button hold).
func (l *LED) Ack(now time.Time) {
	l.mu.Lock()
	l.ackTil = now.Add(2 * time.Second)
	l.mu.Unlock()
}

// on reports whether the LED is lit at time t in mode m (t from the
// start of the run; patterns repeat).
func (l *LED) on(m Mode, t time.Duration, now time.Time) bool {
	l.mu.Lock()
	ack := now.Before(l.ackTil)
	l.mu.Unlock()
	switch {
	case ack:
		return t%(100*time.Millisecond) < 50*time.Millisecond
	case m == Playing:
		return true
	case m == Hotspot:
		return t%(250*time.Millisecond) < 125*time.Millisecond
	default: // idle: a short blip every 3 s, to spare the battery
		return t%(3*time.Second) < 80*time.Millisecond
	}
}

// Run drives the LED until ctx is cancelled, then turns it off.
func (l *LED) Run(ctx context.Context) {
	start := time.Now()
	t := time.NewTicker(25 * time.Millisecond)
	defer t.Stop()
	mode, lastMode := Idle, time.Time{}
	last := false
	l.Set(false)
	for {
		select {
		case <-ctx.Done():
			l.Set(false)
			return
		case now := <-t.C:
			if now.Sub(lastMode) >= 500*time.Millisecond {
				mode, lastMode = l.Mode(), now
			}
			if on := l.on(mode, now.Sub(start), now); on != last {
				l.Set(on)
				last = on
			}
		}
	}
}
