package scheduler

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func mustTZ(t *testing.T, name string) *time.Location {
	t.Helper()
	tz, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return tz
}

func newYork(t *testing.T) Location {
	return Location{Lat: 40.7128, Lon: -74.0060, TZ: mustTZ(t, "America/New_York")}
}

func at(h, m int) *ClockTime { return &ClockTime{h, m} }

func timeTrig(h, m int) Trigger { return Trigger{Kind: KindTime, At: at(h, m)} }

func sched(id int64, start, stop Trigger) Schedule {
	return Schedule{ID: id, Name: "s", Enabled: true, Start: start, Stop: stop, Playlist: "p", Repeat: true, Volume: 70}
}

func near(t *testing.T, what string, got, want time.Time, tol time.Duration) {
	t.Helper()
	if d := got.Sub(want); d < -tol || d > tol {
		t.Errorf("%s = %v, want %v ±%v", what, got, want, tol)
	}
}

// NOAA Solar Calculator, London, 2024-06-21: sunrise 04:43, sunset 21:21 BST.
// New York, 2026-12-21: sunrise 07:17, sunset 16:32 EST.
func TestSolarAgainstNOAA(t *testing.T) {
	london := Location{Lat: 51.5074, Lon: -0.1278, TZ: mustTZ(t, "Europe/London")}
	ny := newYork(t)
	for _, c := range []struct {
		loc  Location
		d    Date
		ev   SolarEvent
		h, m int
	}{
		{london, Date{2024, 6, 21}, Sunrise, 4, 43},
		{london, Date{2024, 6, 21}, Sunset, 21, 21},
		{ny, Date{2026, 12, 21}, Sunrise, 7, 17},
		{ny, Date{2026, 12, 21}, Sunset, 16, 32},
	} {
		got, err := SolarTime(c.d, c.ev, c.loc)
		if err != nil {
			t.Fatal(err)
		}
		near(t, string(c.ev)+" "+c.d.String(), got, c.d.At(ClockTime{c.h, c.m}, c.loc.TZ), 2*time.Minute)
	}
}

func TestCivilTwilightOrdering(t *testing.T) {
	loc := newYork(t)
	d := Date{2026, 12, 1}
	get := func(ev SolarEvent) time.Time {
		v, err := SolarTime(d, ev, loc)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	dawn, rise, set, dusk := get(CivilDawn), get(Sunrise), get(Sunset), get(CivilDusk)
	if !(dawn.Before(rise) && rise.Before(set) && set.Before(dusk)) {
		t.Fatalf("order wrong: dawn %v rise %v set %v dusk %v", dawn, rise, set, dusk)
	}
	if g := dusk.Sub(set); g < 20*time.Minute || g > 40*time.Minute {
		t.Errorf("civil twilight %v, want ~30m at 40°N", g)
	}
}

func TestPolarNightSkipsWithWarning(t *testing.T) {
	tromso := Location{Lat: 69.65, Lon: 18.96, TZ: mustTZ(t, "Europe/Oslo")}
	d := Date{2026, 12, 21}
	if _, err := SolarTime(d, Sunset, tromso); !errors.Is(err, ErrNoSolarEvent) {
		t.Fatalf("err = %v, want ErrNoSolarEvent", err)
	}
	// Civil dusk still happens there in midwinter.
	if _, err := SolarTime(d, CivilDusk, tromso); err != nil {
		t.Errorf("civil dusk: %v", err)
	}
	s := sched(1, Trigger{Kind: KindSolar, Event: Sunset}, Trigger{Kind: KindDuration, Value: Duration(time.Hour)})
	st := Evaluate(Input{Now: d.At(ClockTime{15, 0}, tromso.TZ), Schedules: []Schedule{s}, Location: tromso})
	if st.Playing || len(st.Warnings) != 3 {
		t.Fatalf("state %+v, want idle with a warning per evaluated day", st)
	}
}

func TestDateRangeContains(t *testing.T) {
	wrap := DateRange{MonthDay{11, 25}, MonthDay{1, 6}}
	plain := DateRange{MonthDay{3, 1}, MonthDay{3, 31}}
	for _, c := range []struct {
		r    DateRange
		d    Date
		want bool
	}{
		{wrap, Date{2026, 11, 24}, false},
		{wrap, Date{2026, 11, 25}, true},
		{wrap, Date{2026, 12, 31}, true},
		{wrap, Date{2027, 1, 1}, true},
		{wrap, Date{2027, 1, 6}, true},
		{wrap, Date{2027, 1, 7}, false},
		{wrap, Date{2027, 6, 1}, false},
		{plain, Date{2026, 2, 28}, false},
		{plain, Date{2026, 3, 1}, true},
		{plain, Date{2026, 3, 31}, true},
		{plain, Date{2026, 4, 1}, false},
	} {
		if got := c.r.Contains(c.d); got != c.want {
			t.Errorf("%v.Contains(%v) = %v", c.r, c.d, got)
		}
	}
}

func TestStopBeforeStartIsNextDay(t *testing.T) {
	loc := newYork(t)
	s := sched(1, Trigger{Kind: KindSolar, Event: Sunset, Offset: Duration(-15 * time.Minute)}, timeTrig(1, 0))
	d := Date{2026, 12, 1}
	w, ok, err := s.WindowOn(d, loc)
	if !ok || err != nil {
		t.Fatal(ok, err)
	}
	if want := d.AddDays(1).At(ClockTime{1, 0}, loc.TZ); !w.Stop.Equal(want) {
		t.Errorf("stop = %v, want %v", w.Stop, want)
	}
	// At 00:30 the next day, yesterday's window is still playing.
	st := Evaluate(Input{Now: d.AddDays(1).At(ClockTime{0, 30}, loc.TZ), Schedules: []Schedule{s}, Location: loc})
	if !st.Playing || st.Window.Day != d {
		t.Errorf("state %+v, want playing yesterday's window", st)
	}
}

func TestDateRangeAppliesToStartDay(t *testing.T) {
	loc := newYork(t)
	s := sched(1, timeTrig(20, 0), timeTrig(1, 0))
	s.DateRange = &DateRange{MonthDay{11, 25}, MonthDay{1, 6}}
	ev := func(d Date, h int) State {
		return Evaluate(Input{Now: d.At(ClockTime{h, 30}, loc.TZ), Schedules: []Schedule{s}, Location: loc})
	}
	if !ev(Date{2027, 1, 7}, 0).Playing {
		t.Error("window starting on the last day should run past midnight")
	}
	if ev(Date{2027, 1, 7}, 20).Playing {
		t.Error("no window should start the day after the range")
	}
	if !ev(Date{2026, 11, 25}, 20).Playing {
		t.Error("first day of range should play")
	}
	if ev(Date{2026, 11, 25}, 0).Playing {
		t.Error("window from the day before the range should not exist")
	}
}

func TestWeekdays(t *testing.T) {
	loc := newYork(t)
	s := sched(1, timeTrig(18, 0), timeTrig(20, 0))
	if err := json.Unmarshal([]byte(`["fri","sat"]`), &s.Days); err != nil {
		t.Fatal(err)
	}
	for d, want := range map[Date]bool{
		{2026, 12, 3}: false, // Thu
		{2026, 12, 4}: true,  // Fri
		{2026, 12, 5}: true,  // Sat
		{2026, 12, 6}: false, // Sun
	} {
		if _, ok, _ := s.WindowOn(d, loc); ok != want {
			t.Errorf("%v (%v): ok = %v", d, d.Weekday(), ok)
		}
	}
}

func TestDST(t *testing.T) {
	loc := newYork(t)
	tz := loc.TZ

	// Fall back, 2026-11-01 02:00 EDT → 01:00 EST.
	// Fixed stop: 23:00 → 02:00 is four real hours that night.
	w, _, err := sched(1, timeTrig(23, 0), timeTrig(2, 0)).WindowOn(Date{2026, 10, 31}, loc)
	if err != nil {
		t.Fatal(err)
	}
	if got := w.Stop.Sub(w.Start); got != 4*time.Hour {
		t.Errorf("fall-back fixed window = %v, want 4h", got)
	}
	// Duration stop is elapsed time: 00:30 EDT + 3h = 02:30 EST.
	w, _, _ = sched(1, timeTrig(0, 30), Trigger{Kind: KindDuration, Value: Duration(3 * time.Hour)}).WindowOn(Date{2026, 11, 1}, loc)
	if got, want := w.Stop, time.Date(2026, 11, 1, 2, 30, 0, 0, tz); !got.Equal(want) {
		t.Errorf("fall-back duration stop = %v, want %v", got, want)
	}

	// Spring forward, 2026-03-08 02:00 EST → 03:00 EDT. 02:30 doesn't
	// exist and is normalized to 03:30 EDT.
	w, _, _ = sched(1, timeTrig(2, 30), timeTrig(5, 0)).WindowOn(Date{2026, 3, 8}, loc)
	if got := w.Start.Format("15:04 MST"); got != "03:30 EDT" {
		t.Errorf("spring-forward start = %s, want 03:30 EDT", got)
	}
	// Sunset is computed in the right offset on both sides of the change.
	before, _ := SolarTime(Date{2026, 3, 7}, Sunset, loc)
	after, _ := SolarTime(Date{2026, 3, 8}, Sunset, loc)
	if d := after.Sub(before); d < 24*time.Hour-5*time.Minute || d > 24*time.Hour+5*time.Minute {
		t.Errorf("sunset moved by %v across spring-forward, want ~24h of real time", d)
	}
	if after.Hour() != 18 {
		t.Errorf("sunset after spring-forward = %v, want ~18:xx EDT", after)
	}
}

func TestPowerLossResume(t *testing.T) {
	loc := newYork(t)
	s := sched(1, timeTrig(16, 15), Trigger{Kind: KindDuration, Value: Duration(4 * time.Hour)})
	d := Date{2026, 12, 1}
	st := Evaluate(Input{Now: d.At(ClockTime{18, 30}, loc.TZ), Schedules: []Schedule{s}, Location: loc})
	if !st.Playing || st.Reason != ReasonSchedule {
		t.Fatalf("state %+v, want playing", st)
	}
	if want := d.At(ClockTime{20, 15}, loc.TZ); !st.Next.Equal(want) {
		t.Errorf("next = %v, want %v", st.Next, want)
	}
	st = Evaluate(Input{Now: d.At(ClockTime{20, 15}, loc.TZ), Schedules: []Schedule{s}, Location: loc})
	if st.Playing {
		t.Error("stop is exclusive")
	}
	if want := d.AddDays(1).At(ClockTime{16, 15}, loc.TZ); !st.Next.Equal(want) {
		t.Errorf("next = %v, want tomorrow's start %v", st.Next, want)
	}
}

func TestOverlapLaterStartWins(t *testing.T) {
	loc := newYork(t)
	a := sched(1, timeTrig(17, 0), timeTrig(21, 0))
	b := sched(2, timeTrig(18, 0), timeTrig(19, 0))
	d := Date{2026, 12, 1}
	ev := func(h int) State {
		return Evaluate(Input{Now: d.At(ClockTime{h, 30}, loc.TZ), Schedules: []Schedule{a, b}, Location: loc})
	}
	for h, want := range map[int]int64{17: 1, 18: 2, 19: 1, 20: 1} {
		if st := ev(h); st.Window == nil || st.Window.ScheduleID != want {
			t.Errorf("%d:30 window %+v, want schedule %d", h, st.Window, want)
		}
	}
}

func TestQuietHours(t *testing.T) {
	loc := newYork(t)
	s := sched(1, timeTrig(20, 0), timeTrig(23, 30))
	q := &QuietHours{From: ClockTime{22, 0}, To: ClockTime{7, 0}}
	d := Date{2026, 12, 1}
	in := Input{Now: d.At(ClockTime{21, 0}, loc.TZ), Schedules: []Schedule{s}, Location: loc, QuietHours: q}
	st := Evaluate(in)
	if !st.Playing {
		t.Fatal("should play before quiet hours")
	}
	if want := d.At(ClockTime{22, 0}, loc.TZ); !st.Next.Equal(want) {
		t.Errorf("next = %v, want quiet start %v", st.Next, want)
	}
	in.Now = d.At(ClockTime{22, 30}, loc.TZ)
	if st = Evaluate(in); st.Playing || st.Reason != ReasonQuietHours || st.Window == nil {
		t.Errorf("state %+v, want suppressed by quiet hours", st)
	}
	// Manual play is still allowed.
	in.Override = &Override{Playing: true}
	if st = Evaluate(in); !st.Playing || st.Reason != ReasonManual {
		t.Errorf("state %+v, want manual play", st)
	}
}

func TestFinishedWindowDoesNotRestart(t *testing.T) {
	loc := newYork(t)
	s := sched(1, timeTrig(17, 0), Trigger{Kind: KindEndOfPlaylist})
	d := Date{2026, 12, 1}
	w, _, _ := s.WindowOn(d, loc)
	if !w.OpenEnded || !w.StopAtPlaylistEnd || w.Stop.Sub(w.Start) != MaxOpenWindow {
		t.Fatalf("window %+v", w)
	}
	done := map[string]bool{w.Key(): true}
	st := Evaluate(Input{
		Now: d.At(ClockTime{18, 0}, loc.TZ), Schedules: []Schedule{s}, Location: loc,
		Finished: func(w Window) bool { return done[w.Key()] },
	})
	if st.Playing {
		t.Error("finished window restarted")
	}
}

func TestDurationWithoutRepeatAlsoStopsAtPlaylistEnd(t *testing.T) {
	loc := newYork(t)
	s := sched(1, timeTrig(17, 0), Trigger{Kind: KindDuration, Value: Duration(time.Hour)})
	s.Repeat = false
	w, _, _ := s.WindowOn(Date{2026, 12, 1}, loc)
	if !w.StopAtPlaylistEnd || w.OpenEnded {
		t.Errorf("window %+v", w)
	}
}

func TestManualOverrideLastsUntilNextTransition(t *testing.T) {
	loc := newYork(t)
	s := sched(1, timeTrig(17, 0), timeTrig(19, 0))
	d := Date{2026, 12, 1}
	in := Input{Now: d.At(ClockTime{12, 0}, loc.TZ), Schedules: []Schedule{s}, Location: loc}
	o := NewOverride(true, in)
	if want := d.At(ClockTime{17, 0}, loc.TZ); !o.Until.Equal(want) {
		t.Fatalf("until = %v, want %v", o.Until, want)
	}
	in.Override = &o
	if st := Evaluate(in); !st.Playing || st.Reason != ReasonManual || !st.Next.Equal(o.Until) {
		t.Errorf("state %+v", st)
	}
	in.Now = o.Until
	if st := Evaluate(in); st.Reason != ReasonSchedule {
		t.Errorf("state %+v, want schedule back in control", st)
	}
	// Manual stop during a show lasts until the show's stop.
	in.Override = nil
	in.Now = d.At(ClockTime{17, 30}, loc.TZ)
	o = NewOverride(false, in)
	if want := d.At(ClockTime{19, 0}, loc.TZ); !o.Until.Equal(want) {
		t.Errorf("stop override until %v, want %v", o.Until, want)
	}
}

func TestPreview(t *testing.T) {
	loc := newYork(t)
	s := sched(1, Trigger{Kind: KindSolar, Event: Sunset, Offset: Duration(-15 * time.Minute)},
		Trigger{Kind: KindDuration, Value: Duration(4 * time.Hour)})
	days := Preview([]Schedule{s}, loc, Date{2026, 12, 1}, 7)
	if len(days) != 7 {
		t.Fatalf("%d days", len(days))
	}
	for _, pd := range days {
		if len(pd.Windows) != 1 {
			t.Fatalf("%v: %d windows", pd.Date, len(pd.Windows))
		}
		w := pd.Windows[0]
		if w.Start.Hour() != 16 || w.Stop.Sub(w.Start) != 4*time.Hour {
			t.Errorf("%v: window %v–%v", pd.Date, w.Start, w.Stop)
		}
	}
}

func TestJSONMatchesDesignExample(t *testing.T) {
	src := `{
	  "id": 3, "name": "Holiday evening", "enabled": true,
	  "days": ["mon","tue","wed","thu","fri","sat","sun"],
	  "date_range": {"from": "11-25", "to": "01-06"},
	  "start": {"kind": "solar", "event": "sunset", "offset": "-15m"},
	  "stop": {"kind": "duration", "value": "4h"},
	  "playlist": "Holiday Mix", "shuffle": true, "repeat": true, "volume": 70,
	  "fade_in": "30s", "fade_out": "30s", "output": "dac", "fallback_output": "dac"
	}`
	var s Schedule
	if err := json.Unmarshal([]byte(src), &s); err != nil {
		t.Fatal(err)
	}
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	if s.Days != EveryDay || time.Duration(s.Start.Offset) != -15*time.Minute ||
		time.Duration(s.Stop.Value) != 4*time.Hour || s.DateRange.From != (MonthDay{11, 25}) {
		t.Errorf("decoded %+v", s)
	}
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var s2 Schedule
	if err := json.Unmarshal(b, &s2); err != nil {
		t.Fatal(err)
	}
	if s2.Days != s.Days || s2.Start != s.Start || *s2.DateRange != *s.DateRange {
		t.Errorf("round trip changed it:\n%s", b)
	}
}

func TestValidateRejects(t *testing.T) {
	for name, s := range map[string]Schedule{
		"duration start":  sched(1, Trigger{Kind: KindDuration, Value: Duration(time.Hour)}, timeTrig(1, 0)),
		"time without at": sched(1, Trigger{Kind: KindTime}, timeTrig(1, 0)),
		"bad event":       sched(1, Trigger{Kind: KindSolar, Event: "noon"}, timeTrig(1, 0)),
		"zero duration":   sched(1, timeTrig(1, 0), Trigger{Kind: KindDuration}),
	} {
		if err := s.Validate(); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	var md MonthDay
	if err := json.Unmarshal([]byte(`"02-30"`), &md); err == nil {
		t.Error("02-30 accepted")
	}
}

func TestDurationString(t *testing.T) {
	for d, want := range map[time.Duration]string{
		2 * time.Hour: "2h", -15 * time.Minute: "-15m", 90 * time.Minute: "1h30m",
		30 * time.Second: "30s", 0: "0s", time.Hour + 5*time.Second: "1h0m5s",
	} {
		if got := Duration(d).String(); got != want {
			t.Errorf("%v → %q, want %q", d, got, want)
		}
	}
}
