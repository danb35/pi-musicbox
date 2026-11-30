package power

import (
	"math"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

func TestSoCCountsAndAnchors(t *testing.T) {
	b := DefaultBattery()
	var s SoC
	now := t0
	// Not anchored: no counting.
	s.Update(Reading{Volts: 13.2, Amps: 5}, now, b)
	if s.Known {
		t.Fatal("known before a full charge")
	}
	// Absorption at 14.2 V, charge current tapering below 0.4 A for 5 min.
	for i := 0; i <= 5*60; i++ {
		now = now.Add(time.Second)
		if s.Update(Reading{Volts: 14.2, Amps: -0.3}, now, b) {
			break
		}
	}
	if !s.Known || s.Fraction != 1 {
		t.Fatalf("not anchored: %+v", s)
	}
	// Discharge 5 A for 1 hour = 5 Ah = 25 % of 20 Ah.
	for i := 0; i < 3600; i++ {
		now = now.Add(time.Second)
		s.Update(Reading{Volts: 13.0, Amps: 5}, now, b)
	}
	if math.Abs(s.Fraction-0.75) > 0.001 {
		t.Errorf("after 5 Ah: %v", s.Fraction)
	}
	// Charge 2 A for 30 min = 1 Ah × 0.99.
	for i := 0; i < 1800; i++ {
		now = now.Add(time.Second)
		s.Update(Reading{Volts: 13.6, Amps: -2}, now, b)
	}
	if math.Abs(s.Fraction-(0.75+0.99/20)) > 0.001 {
		t.Errorf("after charging: %v", s.Fraction)
	}
	// A long gap (daemon down) isn't integrated.
	before := s.Fraction
	now = now.Add(3 * time.Hour)
	s.Update(Reading{Volts: 13.0, Amps: 5}, now, b)
	if s.Fraction != before {
		t.Errorf("gap integrated: %v → %v", before, s.Fraction)
	}
}

func TestSoCFloatAnchor(t *testing.T) {
	b := DefaultBattery()
	var s SoC
	now := t0
	for i := 0; i < 29; i++ {
		now = now.Add(time.Minute)
		s.Update(Reading{Volts: 13.55, Amps: 0.1}, now, b)
	}
	if s.Known {
		t.Fatal("anchored before 30 min at float")
	}
	now = now.Add(2 * time.Minute)
	s.Update(Reading{Volts: 13.55, Amps: 0.1}, now, b)
	if !s.Known {
		t.Error("not anchored after 30 min at float")
	}
}

func known(pct float64) SoC { return SoC{Fraction: pct / 100, Known: true} }

func TestPolicyLevelsWithHysteresis(t *testing.T) {
	s := DefaultPolicy()
	var p Policy
	ok := Reading{Volts: 13.2, Amps: 0.2}
	step := func(pct float64) Level {
		p.Update(ok, known(pct), t0, s)
		l, _, _ := p.Level()
		return l
	}
	for _, c := range []struct {
		pct  float64
		want Level
	}{
		{80, LevelNormal}, {40, LevelConserve}, {44, LevelConserve}, {46, LevelNormal},
		{19, LevelSkip}, {24, LevelSkip}, {26, LevelConserve}, {10, LevelShutdown},
		{14, LevelShutdown}, {30, LevelConserve}, {60, LevelNormal},
	} {
		if got := step(c.pct); got != c.want {
			t.Errorf("at %v%%: %v, want %v", c.pct, got, c.want)
		}
	}
	if _, reason, _ := p.Level(); reason != "" {
		t.Errorf("normal level has reason %q", reason)
	}
}

func TestPolicyVoltageFloorLatches(t *testing.T) {
	s := DefaultPolicy()
	var p Policy
	unknown := SoC{}
	// Under amp load, 11.9 V: at least Skip even with the charge unknown.
	p.Update(Reading{Volts: 11.9, Amps: 6}, unknown, t0, s)
	if l, reason, _ := p.Level(); l != LevelSkip || reason == "" {
		t.Fatalf("loaded floor: %v %q", l, reason)
	}
	// Show stops, load drops, voltage recovers to 12.9 V resting: still Skip.
	p.Update(Reading{Volts: 12.9, Amps: 0.2}, unknown, t0.Add(time.Minute), s)
	if l, _, _ := p.Level(); l != LevelSkip {
		t.Fatalf("floor released too early: %v", l)
	}
	// Solar brings it to 13.3 V resting: released.
	p.Update(Reading{Volts: 13.3, Amps: 0.2}, unknown, t0.Add(time.Hour), s)
	if l, _, _ := p.Level(); l != LevelNormal {
		t.Errorf("floor not released: %v", l)
	}
	// Resting below 12.8 V also trips it.
	p.Update(Reading{Volts: 12.7, Amps: 0.1}, unknown, t0.Add(2*time.Hour), s)
	if l, _, _ := p.Level(); l != LevelSkip {
		t.Errorf("resting floor: %v", l)
	}
}

func TestPolicyShutdownNeedsSustainedLowVoltage(t *testing.T) {
	s := DefaultPolicy()
	var p Policy
	low := Reading{Volts: 11.7, Amps: 4}
	p.Update(low, SoC{}, t0, s)
	p.Update(low, SoC{}, t0.Add(20*time.Second), s)
	if l, _, _ := p.Level(); l == LevelShutdown {
		t.Fatal("shut down after 20 s")
	}
	p.Update(Reading{Volts: 12.1, Amps: 4}, SoC{}, t0.Add(25*time.Second), s) // a dip, not sustained
	p.Update(low, SoC{}, t0.Add(40*time.Second), s)
	p.Update(low, SoC{}, t0.Add(65*time.Second), s)
	if l, _, _ := p.Level(); l == LevelShutdown {
		t.Fatal("hold not restarted after recovery")
	}
	p.Update(low, SoC{}, t0.Add(71*time.Second), s)
	if l, _, _ := p.Level(); l != LevelShutdown {
		t.Errorf("no shutdown after 31 s below 11.8 V: %v", l)
	}
}

func TestRestriction(t *testing.T) {
	s := DefaultPolicy()
	var p Policy
	p.Update(Reading{Volts: 13, Amps: 0}, known(35), t0, s)
	r := p.Restriction(s)
	if r == nil || r.SkipScheduled || r.VolumeScale != 0.7 || r.LengthScale != 0.5 || !r.Since.Equal(t0) {
		t.Errorf("conserve: %+v", r)
	}
	p.Update(Reading{Volts: 13, Amps: 0}, known(15), t0, s)
	if r := p.Restriction(s); r == nil || !r.SkipScheduled {
		t.Errorf("skip: %+v", r)
	}
	p.Update(Reading{Volts: 13.3, Amps: 0}, known(90), t0, s)
	if r := p.Restriction(s); r != nil {
		t.Errorf("normal: %+v", r)
	}
}
