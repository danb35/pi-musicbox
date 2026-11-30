package power

import (
	"math"
	"time"

	"forgejo.familybrown.org/dan/pi-musicbox/internal/scheduler"
)

// Battery describes the battery and charger for the charge estimate
// (§9.3). Defaults are for the ABKpower 12 V 20 Ah LiFePO4.
type Battery struct {
	CapacityAh       float64            `json:"capacity_ah"`
	ChargeEfficiency float64            `json:"charge_efficiency"` // fraction of charge current that's stored
	AbsorptionV      float64            `json:"absorption_v"`      // controller's absorption voltage
	FloatV           float64            `json:"float_v"`           // controller's float voltage
	TaperFraction    float64            `json:"taper_fraction"`    // "full" when charge current < this × capacity
	AbsorptionHold   scheduler.Duration `json:"absorption_hold"`
	FloatHold        scheduler.Duration `json:"float_hold"`
}

// DefaultBattery returns the defaults from DESIGN §9.3.
func DefaultBattery() Battery {
	return Battery{
		CapacityAh:       20,
		ChargeEfficiency: 0.99,
		AbsorptionV:      14.0, // conservative until the controller's value is known
		FloatV:           13.5,
		TaperFraction:    0.02,
		AbsorptionHold:   scheduler.Duration(5 * time.Minute),
		FloatHold:        scheduler.Duration(30 * time.Minute),
	}
}

// maxGap is the longest interval integrated as one step. A longer gap
// (the daemon wasn't running) isn't integrated: the loads it would have
// measured were mostly off too.
const maxGap = 2 * time.Minute

// SoC is the coulomb-counted state of charge.
type SoC struct {
	Fraction float64   `json:"fraction"` // 0–1
	Known    bool      `json:"known"`    // anchored to a full charge at least once
	At       time.Time `json:"at"`       // last update

	absSince   time.Time
	floatSince time.Time
}

// Percent is Fraction as 0–100, rounded.
func (s SoC) Percent() int { return int(math.Round(s.Fraction * 100)) }

// Update integrates r since the last update and re-anchors to 100% when
// the battery is evidently full. It reports whether it re-anchored.
func (s *SoC) Update(r Reading, now time.Time, b Battery) (anchored bool) {
	if !s.At.IsZero() && s.Known {
		dt := now.Sub(s.At)
		if dt > 0 && dt <= maxGap {
			ah := r.Amps * dt.Hours()
			if ah < 0 {
				ah *= b.ChargeEfficiency
			}
			s.Fraction = math.Min(1, math.Max(0, s.Fraction-ah/b.CapacityAh))
		}
	}
	s.At = now

	taper := b.TaperFraction * b.CapacityAh
	charge := -r.Amps // > 0 while charging
	// Held at absorption with the charge current tapered off.
	if r.Volts >= b.AbsorptionV && charge < taper {
		if s.absSince.IsZero() {
			s.absSince = now
		}
	} else {
		s.absSince = time.Time{}
	}
	// Or held at float with (almost) no current either way, e.g. when the
	// controller dropped to float before we saw the taper.
	if r.Volts >= b.FloatV && math.Abs(r.Amps) < taper {
		if s.floatSince.IsZero() {
			s.floatSince = now
		}
	} else {
		s.floatSince = time.Time{}
	}
	if (!s.absSince.IsZero() && now.Sub(s.absSince) >= time.Duration(b.AbsorptionHold)) ||
		(!s.floatSince.IsZero() && now.Sub(s.floatSince) >= time.Duration(b.FloatHold)) {
		wasFull := s.Known && s.Fraction == 1
		s.Fraction, s.Known = 1, true
		return !wasFull
	}
	return false
}
