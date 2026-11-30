package scheduler

import (
	"fmt"
	"sort"
	"time"
)

// MaxOpenWindow caps a window whose only stop condition is end of
// playlist, so a repeating playlist (or one that never reports its end)
// can't play forever.
const MaxOpenWindow = 12 * time.Hour

// Window is one resolved occurrence of a schedule.
type Window struct {
	ScheduleID int64
	Day        Date      // the day the window starts on
	Start      time.Time // inclusive
	Stop       time.Time // exclusive; for open-ended windows, Start+MaxOpenWindow

	// StopAtPlaylistEnd is true when the window also ends as soon as the
	// playlist finishes: the stop kind is end_of_playlist, or the playlist
	// doesn't repeat (§6.3: "stops at whichever comes first").
	StopAtPlaylistEnd bool
	// OpenEnded is true when the stop kind is end_of_playlist, i.e. Stop is
	// only the safety cap.
	OpenEnded bool
}

// Key identifies a window across evaluations.
func (w Window) Key() string {
	return fmt.Sprintf("%d@%s", w.ScheduleID, w.Start.UTC().Format(time.RFC3339))
}

// Contains reports whether t is inside [Start, Stop).
func (w Window) Contains(t time.Time) bool { return !t.Before(w.Start) && t.Before(w.Stop) }

// WindowOn resolves s for a window starting on day d. ok is false when the
// schedule doesn't run that day (disabled, weekday or date range). err is
// non-nil when it should run but can't be resolved (e.g. no sunset).
func (s Schedule) WindowOn(d Date, loc Location) (w Window, ok bool, err error) {
	if !s.Enabled || !s.Days.Has(d.Weekday()) {
		return Window{}, false, nil
	}
	if s.DateRange != nil && !s.DateRange.Contains(d) {
		return Window{}, false, nil
	}
	if err := s.Validate(); err != nil {
		return Window{}, false, err
	}

	start, err := resolveAt(s.Start, d, loc)
	if err != nil {
		return Window{}, false, fmt.Errorf("start: %w", err)
	}
	w = Window{
		ScheduleID:        s.ID,
		Day:               d,
		Start:             start,
		StopAtPlaylistEnd: !s.Repeat,
	}

	switch s.Stop.Kind {
	case KindDuration:
		// Elapsed time, so a DST change during the window doesn't alter it.
		w.Stop = start.Add(time.Duration(s.Stop.Value))
	case KindEndOfPlaylist:
		w.Stop = start.Add(MaxOpenWindow)
		w.StopAtPlaylistEnd = true
		w.OpenEnded = true
	default:
		stop, err := resolveAt(s.Stop, d, loc)
		if err == nil && !stop.After(start) {
			// Stop before start (sunset → 01:00): stop is the next day.
			stop, err = resolveAt(s.Stop, d.AddDays(1), loc)
		}
		if err != nil {
			return Window{}, false, fmt.Errorf("stop: %w", err)
		}
		if !stop.After(start) {
			return Window{}, false, fmt.Errorf("stop %v is not after start %v", stop, start)
		}
		w.Stop = stop
	}
	return w, true, nil
}

// resolveAt resolves a time or solar trigger on day d.
func resolveAt(t Trigger, d Date, loc Location) (time.Time, error) {
	switch t.Kind {
	case KindTime:
		return d.At(*t.At, loc.TZ), nil
	case KindSolar:
		st, err := SolarTime(d, t.Event, loc)
		if err != nil {
			return time.Time{}, fmt.Errorf("%s: %w", t.Event, err)
		}
		return st.Add(time.Duration(t.Offset)), nil
	}
	return time.Time{}, fmt.Errorf("kind %q has no fixed time", t.Kind)
}

// Warning is a schedule that should have run on a day but couldn't be
// resolved; the UI shows it on the schedule (§6.3).
type Warning struct {
	ScheduleID int64
	Day        Date
	Err        error
}

func (w Warning) Error() string {
	return fmt.Sprintf("schedule %d on %s: %v", w.ScheduleID, w.Day, w.Err)
}

// PreviewDay is one day of resolved windows, for the 7-day preview (§7.5).
type PreviewDay struct {
	Date     Date
	Windows  []Window
	Warnings []Warning
}

// Preview resolves every schedule for each of the days starting at from.
// Overlaps and quiet hours aren't applied: it shows what each schedule
// would do on its own.
func Preview(schedules []Schedule, loc Location, from Date, days int) []PreviewDay {
	out := make([]PreviewDay, 0, days)
	for i := range days {
		d := from.AddDays(i)
		ws, warns := windowsOn(schedules, loc, d)
		out = append(out, PreviewDay{Date: d, Windows: ws, Warnings: warns})
	}
	return out
}

func windowsOn(schedules []Schedule, loc Location, d Date) ([]Window, []Warning) {
	var ws []Window
	var warns []Warning
	for i := range schedules {
		w, ok, err := schedules[i].WindowOn(d, loc)
		switch {
		case err != nil:
			warns = append(warns, Warning{schedules[i].ID, d, err})
		case ok:
			ws = append(ws, w)
		}
	}
	sort.SliceStable(ws, func(a, b int) bool { return ws[a].Start.Before(ws[b].Start) })
	return ws, warns
}
