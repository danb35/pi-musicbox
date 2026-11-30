// Package scheduler resolves schedules (fixed-time, solar-relative,
// duration and end-of-playlist triggers, weekday and yearly date-range
// filters) into concrete playback windows, and decides what should be
// playing at a given instant. See DESIGN.md §6.
//
// Everything here is pure: no MPD, no clock, no I/O. The daemon's
// reconcile loop feeds it the current time and acts on the result.
package scheduler

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Schedule is one user-defined schedule (DESIGN.md §6.1).
type Schedule struct {
	ID             int64      `json:"id"`
	Name           string     `json:"name"`
	Enabled        bool       `json:"enabled"`
	Days           Days       `json:"days,omitempty"`
	DateRange      *DateRange `json:"date_range,omitempty"`
	Start          Trigger    `json:"start"`
	Stop           Trigger    `json:"stop"`
	Playlist       string     `json:"playlist"`
	Shuffle        bool       `json:"shuffle"`
	Repeat         bool       `json:"repeat"`
	Volume         int        `json:"volume"`
	FadeIn         Duration   `json:"fade_in,omitempty"`
	FadeOut        Duration   `json:"fade_out,omitempty"`
	Output         string     `json:"output,omitempty"`
	FallbackOutput string     `json:"fallback_output,omitempty"`
}

// Validate reports the first problem that would stop the schedule from
// resolving.
func (s Schedule) Validate() error {
	if err := s.Start.validate(); err != nil {
		return fmt.Errorf("start: %w", err)
	}
	switch s.Start.Kind {
	case KindTime, KindSolar:
	default:
		return fmt.Errorf("start: kind %q is only valid for stop", s.Start.Kind)
	}
	if err := s.Stop.validate(); err != nil {
		return fmt.Errorf("stop: %w", err)
	}
	if s.DateRange != nil {
		if err := s.DateRange.validate(); err != nil {
			return fmt.Errorf("date_range: %w", err)
		}
	}
	if s.Volume < 0 || s.Volume > 100 {
		return fmt.Errorf("volume %d out of range 0–100", s.Volume)
	}
	if s.Playlist == "" {
		return errors.New("playlist is required")
	}
	return nil
}

// TriggerKind says how a start or stop time is determined.
type TriggerKind string

const (
	KindTime          TriggerKind = "time"            // fixed clock time
	KindSolar         TriggerKind = "solar"           // solar event ± offset
	KindDuration      TriggerKind = "duration"        // stop only: start + value
	KindEndOfPlaylist TriggerKind = "end_of_playlist" // stop only
)

// SolarEvent names a daily solar event.
type SolarEvent string

const (
	Sunrise   SolarEvent = "sunrise"
	Sunset    SolarEvent = "sunset"
	CivilDawn SolarEvent = "civil_dawn"
	CivilDusk SolarEvent = "civil_dusk"
)

// Trigger is a start or stop condition.
type Trigger struct {
	Kind   TriggerKind `json:"kind"`
	At     *ClockTime  `json:"at,omitempty"`     // KindTime
	Event  SolarEvent  `json:"event,omitempty"`  // KindSolar
	Offset Duration    `json:"offset,omitempty"` // KindSolar; negative = before
	Value  Duration    `json:"value,omitempty"`  // KindDuration
}

func (t Trigger) validate() error {
	switch t.Kind {
	case KindTime:
		if t.At == nil {
			return errors.New(`kind "time" needs "at"`)
		}
		return t.At.validate()
	case KindSolar:
		switch t.Event {
		case Sunrise, Sunset, CivilDawn, CivilDusk:
		default:
			return fmt.Errorf("unknown solar event %q", t.Event)
		}
		if d := time.Duration(t.Offset); d <= -12*time.Hour || d >= 12*time.Hour {
			return fmt.Errorf("offset %v out of range ±12h", d)
		}
	case KindDuration:
		if d := time.Duration(t.Value); d <= 0 || d > 24*time.Hour {
			return fmt.Errorf("duration %v out of range (0, 24h]", d)
		}
	case KindEndOfPlaylist:
	default:
		return fmt.Errorf("unknown kind %q", t.Kind)
	}
	return nil
}

// Days is a set of weekdays; bit i is time.Weekday(i). The zero value means
// every day.
type Days uint8

// EveryDay contains all seven weekdays.
const EveryDay Days = 0x7f

// Has reports whether w is in the set.
func (d Days) Has(w time.Weekday) bool { return d == 0 || d&(1<<w) != 0 }

var dayNames = [7]string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}

func (d Days) MarshalJSON() ([]byte, error) {
	if d == 0 {
		d = EveryDay
	}
	names := []string{}
	for _, w := range []time.Weekday{1, 2, 3, 4, 5, 6, 0} {
		if d.Has(w) {
			names = append(names, dayNames[w])
		}
	}
	return json.Marshal(names)
}

func (d *Days) UnmarshalJSON(b []byte) error {
	var names []string
	if err := json.Unmarshal(b, &names); err != nil {
		return err
	}
	if len(names) == 0 {
		return errors.New("days: empty list (omit it for every day)")
	}
	var out Days
outer:
	for _, n := range names {
		for i, dn := range dayNames {
			if strings.EqualFold(n, dn) {
				out |= 1 << i
				continue outer
			}
		}
		return fmt.Errorf("days: unknown day %q", n)
	}
	*d = out
	return nil
}

// MonthDay is a day of the year without a year, "MM-DD".
type MonthDay struct {
	Month time.Month
	Day   int
}

func (m MonthDay) ordinal() int { return int(m.Month)*100 + m.Day }

func (m MonthDay) validate() error {
	if m.Month < 1 || m.Month > 12 || m.Day < 1 || m.Day > 31 {
		return fmt.Errorf("invalid date %02d-%02d", int(m.Month), m.Day)
	}
	// Reject days that never exist (Feb 30, Apr 31); Feb 29 is allowed.
	if t := time.Date(2024, m.Month, m.Day, 0, 0, 0, 0, time.UTC); t.Day() != m.Day {
		return fmt.Errorf("invalid date %02d-%02d", int(m.Month), m.Day)
	}
	return nil
}

func (m MonthDay) String() string { return fmt.Sprintf("%02d-%02d", int(m.Month), m.Day) }

func (m MonthDay) MarshalJSON() ([]byte, error) { return json.Marshal(m.String()) }

func (m *MonthDay) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	var mo, d int
	if _, err := fmt.Sscanf(s, "%d-%d", &mo, &d); err != nil || len(s) != 5 {
		return fmt.Errorf("date %q: want MM-DD", s)
	}
	*m = MonthDay{time.Month(mo), d}
	return m.validate()
}

// DateRange is an inclusive yearly range. From after To wraps the new year
// (e.g. 11-25 → 01-06).
type DateRange struct {
	From MonthDay `json:"from"`
	To   MonthDay `json:"to"`
}

func (r DateRange) validate() error {
	if err := r.From.validate(); err != nil {
		return err
	}
	return r.To.validate()
}

// Contains reports whether the calendar day d falls in the range.
func (r DateRange) Contains(d Date) bool {
	x, f, t := MonthDay{d.Month, d.Day}.ordinal(), r.From.ordinal(), r.To.ordinal()
	if f <= t {
		return f <= x && x <= t
	}
	return x >= f || x <= t
}

// ClockTime is a wall-clock time of day, "HH:MM".
type ClockTime struct {
	Hour, Minute int
}

func (c ClockTime) validate() error {
	if c.Hour < 0 || c.Hour > 23 || c.Minute < 0 || c.Minute > 59 {
		return fmt.Errorf("invalid time %02d:%02d", c.Hour, c.Minute)
	}
	return nil
}

func (c ClockTime) minutes() int { return c.Hour*60 + c.Minute }

func (c ClockTime) String() string { return fmt.Sprintf("%02d:%02d", c.Hour, c.Minute) }

func (c ClockTime) MarshalJSON() ([]byte, error) { return json.Marshal(c.String()) }

func (c *ClockTime) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	t, err := time.Parse("15:04", s)
	if err != nil {
		return fmt.Errorf("time %q: want HH:MM", s)
	}
	*c = ClockTime{t.Hour(), t.Minute()}
	return nil
}

// Duration is a time.Duration that encodes to JSON as "4h", "-15m", "30s".
type Duration time.Duration

func (d Duration) MarshalJSON() ([]byte, error) { return json.Marshal(d.String()) }

// String is time.Duration's form without zero trailing units: "2h", not
// "2h0m0s"; "-15m", not "-15m0s".
func (d Duration) String() string {
	s := time.Duration(d).String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

func (d *Duration) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	v, err := time.ParseDuration(s)
	if err != nil {
		return err
	}
	*d = Duration(v)
	return nil
}

// QuietHours is a daily window, possibly wrapping midnight, during which
// schedules never play (DESIGN.md §6.1). From == To means no quiet hours.
type QuietHours struct {
	From ClockTime `json:"from"`
	To   ClockTime `json:"to"`
}

// contains reports whether wall-clock time t is inside the quiet window.
func (q QuietHours) contains(t time.Time) bool {
	x, f, e := t.Hour()*60+t.Minute(), q.From.minutes(), q.To.minutes()
	if f <= e {
		return f <= x && x < e
	}
	return x >= f || x < e
}

// InQuietHours reports whether wall-clock time t is inside q.
func InQuietHours(q QuietHours, t time.Time) bool { return q.contains(t) }
