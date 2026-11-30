package scheduler

import (
	"time"
)

// Input is everything Evaluate needs to decide what should be playing.
type Input struct {
	Now        time.Time
	Schedules  []Schedule
	Location   Location
	QuietHours *QuietHours
	Override   *Override

	// Battery is the low-battery policy's effect, if any (§9.4).
	Battery *Battery

	// Finished reports windows that ended early and must not restart:
	// the playlist ran out, or the reconciler stopped it for another reason.
	// May be nil.
	Finished func(Window) bool
}

// Reason says why State has the value it has.
type Reason string

const (
	ReasonIdle       Reason = "idle"        // no window is active
	ReasonSchedule   Reason = "schedule"    // a schedule window is active
	ReasonManual     Reason = "manual"      // a manual override is in force
	ReasonQuietHours Reason = "quiet_hours" // a window is active but suppressed
	ReasonBattery    Reason = "battery"     // a window is active but the battery is too low
)

// Battery is what the low-battery policy does to schedules (§9.4).
type Battery struct {
	// SkipScheduled stops scheduled shows (Skip and Shutdown levels).
	// Manual Play still works.
	SkipScheduled bool
	// VolumeScale and LengthScale (0 or 1 = unchanged) make shows quieter
	// and shorter (Conserve). They apply to windows starting at or after
	// Since, so a show already running isn't cut short.
	VolumeScale float64
	LengthScale float64
	Since       time.Time
	Reason      string // for the UI, e.g. "battery at 18%"
}

func (b *Battery) shortens(w Window) bool {
	return b != nil && b.LengthScale > 0 && b.LengthScale < 1 && !w.Start.Before(b.Since)
}

// State is the desired playback state at Input.Now.
type State struct {
	Playing bool
	Reason  Reason
	// Window is the schedule window in control (ReasonSchedule) or being
	// suppressed (ReasonQuietHours). Nil otherwise.
	Window *Window
	// Next is the earliest instant after Now at which the desired state may
	// change. Zero if nothing is known within the evaluated horizon; the
	// caller re-evaluates periodically anyway (§6.2).
	Next time.Time
	// NextWindowEdge is the next window start or stop after Now (not a
	// quiet-hours edge): the "next scheduled transition" a manual override
	// lasts until (§6.4). Zero if none within the evaluated horizon.
	NextWindowEdge time.Time
	Warnings       []Warning
}

// Override is a manual Play or Stop (§6.4). It holds until Until, which is
// normally the next scheduled transition; zero means until cleared.
type Override struct {
	Playing bool
	Until   time.Time
}

func (o *Override) active(now time.Time) bool {
	return o != nil && (o.Until.IsZero() || now.Before(o.Until))
}

// NewOverride returns a manual override that lasts until the next window
// start or stop after in.Now, ignoring any existing override. Quiet-hours
// edges don't count: quiet hours only suppress schedules. If no window edge
// is within the horizon yet, Until is zero; the reconciler fills it in
// once one comes into view (see Reconciler.step).
func NewOverride(playing bool, in Input) Override {
	in.Override = nil
	return Override{Playing: playing, Until: Evaluate(in).NextWindowEdge}
}

// Evaluate computes the desired state at in.Now (§6.2 steps 1–2).
//
// Windows are resolved for yesterday, today and tomorrow so windows that
// cross midnight are seen. When windows overlap, the one that started
// latest wins (ties: lowest schedule ID). Quiet hours suppress scheduled
// playback but not a manual Play.
func Evaluate(in Input) State {
	tz := in.Location.TZ
	now := in.Now.In(tz)
	today := DateOf(now)

	var all []Window
	var st State
	for i := -1; i <= 1; i++ {
		ws, warns := windowsOn(in.Schedules, in.Location, today.AddDays(i))
		all = append(all, ws...)
		st.Warnings = append(st.Warnings, warns...)
	}

	for i := range all {
		if w := &all[i]; in.Battery.shortens(*w) {
			w.Stop = w.Start.Add(time.Duration(float64(w.Stop.Sub(w.Start)) * in.Battery.LengthScale))
		}
	}

	// Next transition: any window edge or quiet-hours edge after now.
	earliest := func(dst *time.Time, t time.Time) {
		if t.After(now) && (dst.IsZero() || t.Before(*dst)) {
			*dst = t
		}
	}
	for _, w := range all {
		earliest(&st.NextWindowEdge, w.Start)
		earliest(&st.NextWindowEdge, w.Stop)
	}
	st.Next = st.NextWindowEdge
	if q := in.QuietHours; q != nil && q.From != q.To {
		for i := 0; i <= 1; i++ {
			earliest(&st.Next, today.AddDays(i).At(q.From, tz))
			earliest(&st.Next, today.AddDays(i).At(q.To, tz))
		}
	}

	if in.Override.active(now) {
		st.Playing = in.Override.Playing
		st.Reason = ReasonManual
		st.Next = in.Override.Until
		return st
	}

	var win *Window
	for i := range all {
		w := &all[i]
		if !w.Contains(now) || (in.Finished != nil && in.Finished(*w)) {
			continue
		}
		if win == nil || w.Start.After(win.Start) ||
			(w.Start.Equal(win.Start) && w.ScheduleID < win.ScheduleID) {
			win = w
		}
	}

	switch {
	case win == nil:
		st.Reason = ReasonIdle
	case in.Battery != nil && in.Battery.SkipScheduled:
		st.Reason = ReasonBattery
		st.Window = win
	case in.QuietHours != nil && in.QuietHours.contains(now):
		st.Reason = ReasonQuietHours
		st.Window = win
	default:
		st.Playing = true
		st.Reason = ReasonSchedule
		st.Window = win
	}
	return st
}

// ScheduleByID returns the schedule with the given ID, or nil.
func ScheduleByID(schedules []Schedule, id int64) *Schedule {
	for i := range schedules {
		if schedules[i].ID == id {
			return &schedules[i]
		}
	}
	return nil
}
