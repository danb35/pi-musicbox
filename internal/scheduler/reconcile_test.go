package scheduler

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"reflect"
	"testing"
	"time"
)

type fakePlayer struct {
	playing  bool
	playlist string // what's playing, for PlayingPlaylist
	down     bool
	failPlay bool // Play "succeeds" but nothing plays (e.g. empty playlist)
	plays    []PlayRequest
	stops    []time.Duration
}

var errDown = errors.New("connection refused")

func (f *fakePlayer) Playing(context.Context) (bool, error) {
	if f.down {
		return false, errDown
	}
	return f.playing, nil
}

func (f *fakePlayer) Play(_ context.Context, req PlayRequest) error {
	if f.down {
		return errDown
	}
	f.plays = append(f.plays, req)
	f.playing = !f.failPlay
	f.playlist = req.Playlist
	return nil
}

func (f *fakePlayer) PlayingPlaylist(_ context.Context, name string) (bool, error) {
	if f.down {
		return false, errDown
	}
	return f.playing && f.playlist == name, nil
}

func (f *fakePlayer) Stop(_ context.Context, fade time.Duration) error {
	if f.down {
		return errDown
	}
	f.stops = append(f.stops, fade)
	f.playing = false
	return nil
}

type harness struct {
	t   *testing.T
	p   *fakePlayer
	r   *Reconciler
	loc Location
	now time.Time
}

func newHarness(t *testing.T, schedules ...Schedule) *harness {
	h := &harness{t: t, p: &fakePlayer{}, loc: newYork(t)}
	h.r = NewReconciler(h.p, Config{Schedules: schedules, Location: h.loc}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	h.r.now = func() time.Time { return h.now }
	return h
}

// at runs one step at the given wall time on day d and returns the next wake.
func (h *harness) at(d Date, hh, mm int) time.Time {
	h.now = d.At(ClockTime{hh, mm}, h.loc.TZ)
	return h.r.step(context.Background(), h.now)
}

func (h *harness) wantCalls(plays, stops int) {
	h.t.Helper()
	if len(h.p.plays) != plays || len(h.p.stops) != stops {
		h.t.Fatalf("plays %d stops %d, want %d and %d", len(h.p.plays), len(h.p.stops), plays, stops)
	}
}

var day = Date{2026, 12, 1}

func show() Schedule {
	s := sched(1, timeTrig(17, 0), timeTrig(21, 0))
	s.Playlist, s.Shuffle, s.Volume = "Holiday Mix", true, 80
	s.FadeIn, s.FadeOut = Duration(30*time.Second), Duration(20*time.Second)
	return s
}

func TestReconcileShowLifecycle(t *testing.T) {
	h := newHarness(t, show())
	if next := h.at(day, 12, 0); !next.Equal(h.now.Add(MaxSleep)) {
		t.Errorf("idle next = %v, want MaxSleep", next)
	}
	h.wantCalls(0, 0)

	next := h.at(day, 17, 0)
	h.wantCalls(1, 0)
	want := PlayRequest{Playlist: "Holiday Mix", Shuffle: true, Repeat: true, Volume: 80, FadeIn: 30 * time.Second}
	if !reflect.DeepEqual(h.p.plays[0], want) {
		t.Errorf("play %+v, want %+v", h.p.plays[0], want)
	}
	if !next.Equal(h.now.Add(MaxSleep)) {
		t.Errorf("next = %v", next)
	}

	h.at(day, 18, 0)
	h.wantCalls(1, 0) // already playing: nothing to do

	if next := h.at(day, 20, 59); !next.Equal(day.At(ClockTime{21, 0}, h.loc.TZ)) {
		t.Errorf("next = %v, want the stop time", next)
	}
	h.at(day, 21, 0)
	h.wantCalls(1, 1)
	if h.p.stops[0] != 20*time.Second {
		t.Errorf("fade out %v", h.p.stops[0])
	}
}

func TestReconcileResumesAfterRestart(t *testing.T) {
	h := newHarness(t, show())
	h.at(day, 18, 30) // fresh daemon, player stopped, inside the window
	h.wantCalls(1, 0)
}

func TestReconcileEndOfPlaylistIsNotRestarted(t *testing.T) {
	s := show()
	s.Repeat = false
	h := newHarness(t, s)
	h.at(day, 17, 0)
	h.p.playing = false // playlist ran out
	h.at(day, 18, 0)
	h.at(day, 19, 0)
	h.wantCalls(1, 0)
	h.at(day.AddDays(1), 17, 0)
	h.wantCalls(2, 0)
}

func TestReconcileManualPlayUntilShow(t *testing.T) {
	h := newHarness(t, show())
	h.at(day, 12, 0)
	h.r.Play(PlayRequest{Playlist: "Test", Volume: 50})
	h.at(day, 12, 0)
	h.wantCalls(1, 0)
	if h.p.plays[0].Playlist != "Test" || h.r.State().Reason != ReasonManual {
		t.Fatalf("plays %+v state %+v", h.p.plays, h.r.State())
	}
	if until := h.r.State().Next; !until.Equal(day.At(ClockTime{17, 0}, h.loc.TZ)) {
		t.Errorf("override until %v, want show start", until)
	}
	h.at(day, 16, 0)
	h.wantCalls(1, 0)
	h.at(day, 17, 0) // show takes over
	h.wantCalls(2, 0)
	if h.p.plays[1].Playlist != "Holiday Mix" {
		t.Errorf("show didn't take over: %+v", h.p.plays[1])
	}
}

func TestReconcileNewManualPlayRestarts(t *testing.T) {
	h := newHarness(t)
	h.r.Play(PlayRequest{Playlist: "A"})
	h.at(day, 12, 0)
	h.r.Play(PlayRequest{Playlist: "B"})
	h.at(day, 12, 1)
	h.wantCalls(2, 0)
	// With no schedule the override is open-ended until playback ends.
	h.p.playing = false
	h.at(day, 12, 30)
	if st := h.r.State(); st.Reason != ReasonIdle {
		t.Errorf("state %+v, want idle after manual playlist ended", st)
	}
}

func TestReconcileManualStopAndResume(t *testing.T) {
	h := newHarness(t, show())
	h.at(day, 17, 0)
	h.r.Stop()
	h.at(day, 17, 30)
	h.wantCalls(1, 1)
	h.at(day, 18, 0)
	h.wantCalls(1, 1) // stays stopped
	h.r.Resume()
	h.at(day, 18, 5)
	h.wantCalls(2, 1) // window still open: resumes
}

func TestReconcileManualStopEndsAtShowEnd(t *testing.T) {
	h := newHarness(t, show())
	h.at(day, 17, 0)
	h.r.Stop()
	h.at(day, 17, 30)
	h.at(day, 21, 0)
	if h.r.State().Reason != ReasonIdle {
		t.Errorf("state %+v", h.r.State())
	}
	h.at(day.AddDays(1), 17, 0)
	h.wantCalls(2, 1)
}

func TestReconcilePlayerDown(t *testing.T) {
	h := newHarness(t, show())
	h.p.down = true
	if next := h.at(day, 17, 0); next.Sub(h.now) != retryDelay {
		t.Errorf("next in %v, want retry delay", next.Sub(h.now))
	}
	h.p.down = false
	h.at(day, 17, 0)
	h.wantCalls(1, 0)
}

func TestReconcilePlayFailureIsNotRetriedEveryTick(t *testing.T) {
	h := newHarness(t, show())
	h.p.failPlay = true
	h.at(day, 17, 0)
	h.at(day, 17, 1)
	h.at(day, 17, 2)
	h.wantCalls(1, 0)
}

func TestReconcileLeavesOtherPlaybackAlone(t *testing.T) {
	h := newHarness(t, show())
	h.p.playing = true // someone is using myMPD between shows
	h.at(day, 12, 0)
	h.wantCalls(0, 0)
	h.r.Stop() // an explicit Stop does stop it
	h.at(day, 12, 1)
	h.wantCalls(0, 1)
}

func TestReconcileMaxVolume(t *testing.T) {
	h := newHarness(t, show())
	h.r.SetConfig(Config{Schedules: []Schedule{show()}, Location: h.loc, MaxVolume: 60})
	h.at(day, 17, 0)
	if v := h.p.plays[0].Volume; v != 60 {
		t.Errorf("volume %d, want capped to 60", v)
	}
}

func TestRunWakesAndExits(t *testing.T) {
	h := newHarness(t)
	h.r.now = time.Now
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	go func() { done <- h.r.Run(ctx) }()
	h.r.Wake()
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Errorf("Run returned %v", err)
	}
}

func TestReconcileAdoptsPlaybackAfterRestart(t *testing.T) {
	h := newHarness(t, show())
	h.p.playing, h.p.playlist = true, "Holiday Mix" // left playing by the previous process
	h.at(day, 18, 0)
	h.wantCalls(0, 0)
	h.at(day, 21, 0) // and it's still ours to stop
	h.wantCalls(0, 1)
}

func TestReconcileDoesNotAdoptOtherPlayback(t *testing.T) {
	h := newHarness(t, show())
	h.p.playing, h.p.playlist = true, "Something else"
	h.at(day, 18, 0)
	h.wantCalls(1, 0)
	if h.p.plays[0].Playlist != "Holiday Mix" {
		t.Errorf("played %+v", h.p.plays[0])
	}
}

func TestReconcileOverrideEndsAtShowDaysAway(t *testing.T) {
	s := show()
	s.DateRange = &DateRange{MonthDay{12, 4}, MonthDay{1, 6}} // day is Dec 1
	h := newHarness(t, s)
	h.at(day, 12, 0)
	h.r.Stop() // manual Stop with the next show three days away
	h.at(day, 12, 1)
	if o := h.r.override; o == nil || !o.Until.IsZero() {
		t.Fatalf("override %+v, want open-ended for now", o)
	}
	h.at(day.AddDays(2), 23, 0) // show (Dec 4 17:00) now within the horizon
	want := day.AddDays(3).At(ClockTime{17, 0}, h.loc.TZ)
	if o := h.r.override; o == nil || !o.Until.Equal(want) {
		t.Fatalf("override %+v, want until %v", o, want)
	}
	h.at(day.AddDays(3), 17, 0)
	if h.r.State().Reason != ReasonSchedule || len(h.p.plays) != 1 {
		t.Errorf("show didn't start after manual Stop: %+v, plays %d", h.r.State(), len(h.p.plays))
	}
}

func TestReconcileManualPlayIgnoresQuietHours(t *testing.T) {
	h := newHarness(t, show()) // 17:00–21:00 daily
	h.r.SetConfig(Config{Schedules: []Schedule{show()}, Location: h.loc,
		QuietHours: &QuietHours{From: ClockTime{22, 0}, To: ClockTime{7, 0}}})
	h.at(day, 21, 30)
	h.r.Play(PlayRequest{Playlist: "Test"})
	h.at(day, 21, 30)
	want := day.AddDays(1).At(ClockTime{17, 0}, h.loc.TZ)
	if o := h.r.override; o == nil || !o.Until.Equal(want) {
		t.Fatalf("override %+v, want until tomorrow's show %v (not quiet-hours start)", o, want)
	}
	h.at(day, 22, 30)
	h.wantCalls(1, 0) // still playing through quiet hours
	if st := h.r.State(); st.Reason != ReasonManual || !st.Playing {
		t.Errorf("state %+v", st)
	}
}

func TestReconcileBatterySkipStopsShowButAllowsManual(t *testing.T) {
	h := newHarness(t, show())
	h.at(day, 17, 0)
	h.r.SetBattery(&Battery{SkipScheduled: true, Since: h.now, Reason: "battery at 18%"})
	h.at(day, 17, 30)
	h.wantCalls(1, 1)
	if st := h.r.State(); st.Reason != ReasonBattery || st.Playing || st.Window == nil {
		t.Errorf("state %+v", st)
	}
	h.at(day.AddDays(1), 17, 0)
	h.wantCalls(1, 1) // next day's show doesn't start
	h.r.Play(PlayRequest{Playlist: "Test"})
	h.at(day.AddDays(1), 17, 1)
	h.wantCalls(2, 1) // manual play still allowed
}

func TestReconcileConserveAffectsOnlyLaterShows(t *testing.T) {
	h := newHarness(t, show()) // 17:00–21:00, volume 80
	h.at(day, 17, 0)
	h.r.SetBattery(&Battery{VolumeScale: 0.7, LengthScale: 0.5, Since: day.At(ClockTime{18, 0}, h.loc.TZ)})
	h.at(day, 19, 30) // tonight's show keeps its full length
	h.wantCalls(1, 0)
	h.at(day, 21, 0)
	h.wantCalls(1, 1)
	h.at(day.AddDays(1), 17, 0)
	if v := h.p.plays[1].Volume; v != 56 {
		t.Errorf("tomorrow's volume %d, want 80 × 0.7 = 56", v)
	}
	if next := h.at(day.AddDays(1), 18, 59); !next.Equal(day.AddDays(1).At(ClockTime{19, 0}, h.loc.TZ)) {
		t.Errorf("tomorrow's show should stop at 19:00 (half of 4 h), next = %v", next)
	}
	h.at(day.AddDays(1), 19, 0)
	h.wantCalls(2, 2)
}

func TestReconcileResolvesScheduleOutput(t *testing.T) {
	s := show()
	s.Output, s.FallbackOutput = "bt:AA:BB:CC:DD:EE:FF", "dac"
	h := newHarness(t, s)
	var asked []string
	h.r.ResolveOutput = func(_ context.Context, want, fallback string) (string, string) {
		asked = append(asked, want+"|"+fallback)
		return "dac", "speaker off"
	}
	h.at(day, 17, 0)
	if len(asked) != 1 || asked[0] != "bt:AA:BB:CC:DD:EE:FF|dac" || h.p.plays[0].Output != "dac" {
		t.Errorf("asked %v, played on %q", asked, h.p.plays[0].Output)
	}
}
