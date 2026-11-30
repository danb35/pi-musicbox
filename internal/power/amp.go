// Package power handles the amplifier switch (DESIGN.md §9.2). Battery
// monitoring and the low-battery policy will live here too (§9.3–9.4).
package power

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"forgejo.familybrown.org/dan/pi-musicbox/internal/scheduler"
)

// Switch turns the amplifier on or off.
type Switch interface {
	Set(on bool) error
}

// Default timings (§9.2).
const (
	DefaultLead = 1500 * time.Millisecond
	DefaultHold = 30 * time.Second
	// rampUp restores the volume after the amp comes on under playback
	// that's already running.
	rampUp = 2 * time.Second
)

// Mixer is a player whose volume the amp can control (mpd.Client). With
// it, the amp never comes on into full-volume audio.
type Mixer interface {
	Volume(ctx context.Context) (int, error)
	SetVolume(ctx context.Context, v int) error
	FadeTo(ctx context.Context, v int, d time.Duration) error
}

// AmpPlayer wraps a Player so the amp follows playback: on Lead before
// a scheduled or manual start (the amp settles, then the fade-in starts
// from silence), and off Hold after playback stops, so short gaps don't
// cycle it. Playing() is polled by the reconciler on every pass and every
// MPD player event, so playback that ends on its own, or is started by
// another client, also switches the amp.
type AmpPlayer struct {
	scheduler.Player
	sw   Switch
	lead time.Duration
	hold time.Duration
	log  *slog.Logger

	mu    sync.Mutex
	on    bool
	timer *time.Timer
	gen   int  // invalidates a pending off timer
	other bool // the last Play chose an output other than the DAC
}

// toDAC reports whether a request plays through the DAC, the amp's only
// input. Bluetooth, USB and HDMI outputs don't need the amp (§12).
func toDAC(output string) bool { return output == "" || output == "dac" }

var _ scheduler.Player = (*AmpPlayer)(nil)

// NewAmpPlayer switches the amp off and returns the wrapper.
func NewAmpPlayer(p scheduler.Player, sw Switch, lead, hold time.Duration, log *slog.Logger) *AmpPlayer {
	a := &AmpPlayer{Player: p, sw: sw, lead: lead, hold: hold, log: log}
	a.set(false)
	return a
}

// set switches the amp; a.mu must be held (or a not yet shared).
func (a *AmpPlayer) set(on bool) {
	if err := a.sw.Set(on); err != nil {
		a.log.Error("amp switch failed", "on", on, "err", err)
		return
	}
	if on != a.on {
		a.log.Info("amp", "on", on)
	}
	a.on = on
}

// cancelOff stops a pending off timer; a.mu must be held.
func (a *AmpPlayer) cancelOff() {
	a.gen++
	if a.timer != nil {
		a.timer.Stop()
		a.timer = nil
	}
}

// armOff schedules the amp off after Hold, unless one is pending; a.mu
// must be held.
func (a *AmpPlayer) armOff() {
	if !a.on || a.timer != nil {
		return
	}
	gen := a.gen
	a.timer = time.AfterFunc(a.hold, func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.gen == gen {
			a.timer = nil
			a.set(false)
		}
	})
}

// Play switches the amp on, waits Lead if it was off, then plays. For an
// output other than the DAC it leaves the amp off.
func (a *AmpPlayer) Play(ctx context.Context, req scheduler.PlayRequest) error {
	a.mu.Lock()
	a.other = !toDAC(req.Output)
	if a.other {
		a.armOff()
		a.mu.Unlock()
		return a.Player.Play(ctx, req)
	}
	a.cancelOff()
	wasOn := a.on
	a.set(true)
	a.mu.Unlock()
	if !wasOn && a.lead > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(a.lead):
		}
	}
	return a.Player.Play(ctx, req)
}

// Stop stops playback and schedules the amp off.
func (a *AmpPlayer) Stop(ctx context.Context, fadeOut time.Duration) error {
	err := a.Player.Stop(ctx, fadeOut)
	a.mu.Lock()
	a.armOff()
	a.mu.Unlock()
	return err
}

// Playing reports the player state and brings the amp in line with it.
func (a *AmpPlayer) Playing(ctx context.Context) (bool, error) {
	playing, err := a.Player.Playing(ctx)
	if err != nil {
		return playing, err
	}
	a.mu.Lock()
	switchOn := false
	if playing && a.other {
		a.armOff() // playing elsewhere: the amp isn't needed
	} else if playing {
		a.cancelOff()
		switchOn = !a.on
	} else {
		a.armOff()
	}
	a.mu.Unlock()
	if switchOn {
		// Something is playing with the amp off: another client started
		// it, or a previous musicboxd process did and switched the amp off
		// as it exited (#4).
		a.onUnderPlayback(ctx)
	}
	return playing, nil
}

// onUnderPlayback switches the amp on while audio is already playing:
// mute, amp on, wait for it to settle, then ramp the volume back.
func (a *AmpPlayer) onUnderPlayback(ctx context.Context) {
	m, ok := a.Player.(Mixer)
	vol := 0
	if ok {
		var err error
		if vol, err = m.Volume(ctx); err != nil || vol <= 0 || m.SetVolume(ctx, 0) != nil {
			ok = false
		}
	}
	a.mu.Lock()
	a.set(true)
	a.mu.Unlock()
	if !ok {
		return
	}
	select {
	case <-ctx.Done():
	case <-time.After(a.lead):
	}
	if err := m.FadeTo(ctx, vol, rampUp); err != nil {
		a.log.Warn("restoring volume after amp on", "err", err)
	}
}

// Off switches the amp off now, cancelling any pending timer.
func (a *AmpPlayer) Off() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cancelOff()
	a.set(false)
}

// On reports whether the amp is switched on.
func (a *AmpPlayer) On() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.on
}
