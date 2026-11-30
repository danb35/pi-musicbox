package scheduler

import (
	"errors"
	"fmt"
	"time"

	"github.com/sixdouglas/suncalc"
)

// Date is a calendar day in the configured time zone.
type Date struct {
	Year  int
	Month time.Month
	Day   int
}

// DateOf returns the calendar day of t in its own location.
func DateOf(t time.Time) Date {
	y, m, d := t.Date()
	return Date{y, m, d}
}

// AddDays returns the date n days later (n may be negative).
func (d Date) AddDays(n int) Date {
	return DateOf(time.Date(d.Year, d.Month, d.Day+n, 12, 0, 0, 0, time.UTC))
}

// At returns the wall-clock time c on day d in tz. A time skipped by a DST
// change is moved forward by the size of the gap (02:30 on a
// spring-forward night becomes 03:30), so a show never starts early; an
// ambiguous one (fall-back night) picks one of the two instants.
func (d Date) At(c ClockTime, tz *time.Location) time.Time {
	t := time.Date(d.Year, d.Month, d.Day, c.Hour, c.Minute, 0, 0, tz)
	if t.Hour() != c.Hour || t.Minute() != c.Minute {
		// Go doesn't promise which way it normalizes a skipped time.
		// Read the wall time with the pre-transition offset, which lands
		// the same distance past the transition.
		_, before := t.Zone()
		_, after := t.Add(6 * time.Hour).Zone()
		if before == after {
			_, before = t.Add(-6 * time.Hour).Zone()
		}
		t = time.Date(d.Year, d.Month, d.Day, c.Hour, c.Minute, 0, 0, time.UTC).
			Add(-time.Duration(before) * time.Second).In(tz)
	}
	return t
}

// Weekday returns the day of the week.
func (d Date) Weekday() time.Weekday {
	return time.Date(d.Year, d.Month, d.Day, 12, 0, 0, 0, time.UTC).Weekday()
}

func (d Date) String() string { return fmt.Sprintf("%04d-%02d-%02d", d.Year, int(d.Month), d.Day) }

// Location is where the device is: needed for solar triggers and for the
// wall-clock zone every schedule is evaluated in.
type Location struct {
	Lat, Lon float64
	TZ       *time.Location
	// NoCoords is set when the location isn't known yet; solar triggers
	// then fail with ErrNoLocation.
	NoCoords bool
}

// ErrNoSolarEvent means the sun never reaches the event's altitude that day
// (polar day or night). The schedule is skipped for that day (§6.3).
var ErrNoSolarEvent = errors.New("sun does not rise or set on this day")

var suncalcName = map[SolarEvent]suncalc.DayTimeName{
	Sunrise:   suncalc.Sunrise,
	Sunset:    suncalc.Sunset,
	CivilDawn: suncalc.Dawn,
	CivilDusk: suncalc.Dusk,
}

// SolarTime returns when ev happens on day d at loc, rounded to the second.
func SolarTime(d Date, ev SolarEvent, loc Location) (time.Time, error) {
	if loc.NoCoords {
		return time.Time{}, ErrNoLocation
	}
	name, ok := suncalcName[ev]
	if !ok {
		return time.Time{}, fmt.Errorf("unknown solar event %q", ev)
	}
	noon := d.At(ClockTime{Hour: 12}, loc.TZ)
	times := suncalc.GetTimesWithObserver(noon, suncalc.Observer{
		Latitude: loc.Lat, Longitude: loc.Lon, Location: loc.TZ,
	})
	t := times[name].Value
	// suncalc returns NaN-derived times (the Unix epoch) when the sun never
	// reaches the altitude. Anything not within half a day of solar noon is
	// treated the same way.
	sn := times[suncalc.SolarNoon].Value
	if diff := t.Sub(sn); t.Year() < 1971 || diff <= -12*time.Hour || diff >= 12*time.Hour {
		return time.Time{}, ErrNoSolarEvent
	}
	return t.Round(time.Second), nil
}
