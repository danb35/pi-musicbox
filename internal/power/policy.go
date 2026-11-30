package power

import (
	"fmt"
	"math"
	"time"

	"forgejo.familybrown.org/dan/pi-musicbox/internal/scheduler"
)

// Level is the low-battery policy level (§9.4).
type Level int

const (
	LevelNormal   Level = iota // schedules run as configured
	LevelConserve              // quieter, shorter shows
	LevelSkip                  // scheduled shows don't start; a running one stops
	LevelShutdown              // amp off, clean poweroff
)

func (l Level) String() string {
	return [...]string{"normal", "conserve", "skip", "shutdown"}[l]
}

func (l Level) MarshalText() ([]byte, error) { return []byte(l.String()), nil }

func (l *Level) UnmarshalText(b []byte) error {
	for i, n := range [...]string{"normal", "conserve", "skip", "shutdown"} {
		if string(b) == n {
			*l = Level(i)
			return nil
		}
	}
	return fmt.Errorf("unknown level %q", b)
}

// PolicySettings are the §9.4 thresholds.
type PolicySettings struct {
	ConservePct    int     `json:"conserve_pct"`    // ≤ this → Conserve
	SkipPct        int     `json:"skip_pct"`        // ≤ this → Skip
	ShutdownPct    int     `json:"shutdown_pct"`    // ≤ this → Shutdown
	HysteresisPct  int     `json:"hysteresis_pct"`  // must rise this far above a threshold to leave its level
	ConserveVolume float64 `json:"conserve_volume"` // scheduled volume × this
	ConserveLength float64 `json:"conserve_length"` // window length × this

	RestingAmps   float64            `json:"resting_amps"`    // |current| below this counts as resting
	RestingFloorV float64            `json:"resting_floor_v"` // resting below this → at least Skip
	LoadedFloorV  float64            `json:"loaded_floor_v"`  // under load below this → at least Skip
	FloorReleaseV float64            `json:"floor_release_v"` // resting at or above this releases the floor
	ShutdownV     float64            `json:"shutdown_v"`      // below this for ShutdownHold → Shutdown
	ShutdownHold  scheduler.Duration `json:"shutdown_hold"`

	ShutdownEnabled bool `json:"shutdown_enabled"` // actually power off at Shutdown
}

// DefaultPolicy returns the defaults from DESIGN §9.3–9.4.
func DefaultPolicy() PolicySettings {
	return PolicySettings{
		ConservePct: 40, SkipPct: 20, ShutdownPct: 10, HysteresisPct: 5,
		ConserveVolume: 0.7, ConserveLength: 0.5,
		RestingAmps: 0.5, RestingFloorV: 12.8, LoadedFloorV: 12.0, FloorReleaseV: 13.2,
		ShutdownV: 11.8, ShutdownHold: scheduler.Duration(30 * time.Second),
		ShutdownEnabled: true,
	}
}

// Policy turns readings and the charge estimate into a level, with
// hysteresis so it doesn't flap (§9.4).
type Policy struct {
	socLevel   Level
	floor      bool      // voltage floor latched
	lowVSince  time.Time // below ShutdownV since
	level      Level
	reason     string
	levelSince time.Time
}

// Level returns the current level, why, and since when.
func (p *Policy) Level() (Level, string, time.Time) { return p.level, p.reason, p.levelSince }

// Update applies one reading and reports whether the level changed.
func (p *Policy) Update(r Reading, soc SoC, now time.Time, s PolicySettings) (changed bool) {
	// Charge-based level, moving down at once and up only past the
	// threshold plus hysteresis.
	if soc.Known {
		pct := soc.Fraction * 100
		down := LevelNormal
		switch {
		case pct <= float64(s.ShutdownPct):
			down = LevelShutdown
		case pct <= float64(s.SkipPct):
			down = LevelSkip
		case pct <= float64(s.ConservePct):
			down = LevelConserve
		}
		if down >= p.socLevel {
			p.socLevel = down
		} else {
			thr := [...]int{0, s.ConservePct, s.SkipPct, s.ShutdownPct}
			for p.socLevel > down && pct > float64(thr[p.socLevel]+s.HysteresisPct) {
				p.socLevel--
			}
		}
	} else {
		p.socLevel = LevelNormal
	}

	// Voltage floor: catches counting drift and covers the time before
	// the first full charge (§9.3). Latched until the battery rests at
	// FloorReleaseV, so stopping a show (dropping the load) doesn't
	// immediately undo it.
	resting := math.Abs(r.Amps) < s.RestingAmps
	switch {
	case resting && r.Volts < s.RestingFloorV, !resting && r.Volts < s.LoadedFloorV:
		p.floor = true
	case resting && r.Volts >= s.FloorReleaseV:
		p.floor = false
	}

	// Critically low voltage for a sustained period: shut down.
	if r.Volts < s.ShutdownV {
		if p.lowVSince.IsZero() {
			p.lowVSince = now
		}
	} else {
		p.lowVSince = time.Time{}
	}
	lowV := !p.lowVSince.IsZero() && now.Sub(p.lowVSince) >= time.Duration(s.ShutdownHold)

	level, reason := p.socLevel, ""
	if soc.Known {
		reason = fmt.Sprintf("battery at %d%%", soc.Percent())
	}
	if p.floor && level < LevelSkip {
		level, reason = LevelSkip, fmt.Sprintf("battery voltage low (%.1f V)", r.Volts)
	}
	if lowV {
		level, reason = LevelShutdown, fmt.Sprintf("battery voltage critically low (%.1f V)", r.Volts)
	}
	if level == LevelNormal {
		reason = ""
	}
	changed = level != p.level || reason != p.reason && (level != LevelNormal)
	if level != p.level {
		p.levelSince = now
	}
	p.level, p.reason = level, reason
	return changed
}

// Restriction is what a level means for the scheduler.
func (p *Policy) Restriction(s PolicySettings) *scheduler.Battery {
	switch p.level {
	case LevelConserve:
		return &scheduler.Battery{VolumeScale: s.ConserveVolume, LengthScale: s.ConserveLength, Since: p.levelSince, Reason: p.reason}
	case LevelSkip, LevelShutdown:
		return &scheduler.Battery{SkipScheduled: true, Since: p.levelSince, Reason: p.reason}
	}
	return nil
}
