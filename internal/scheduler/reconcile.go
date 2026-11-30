package scheduler

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"sync"
	"time"
)

// PlayRequest is what to play and how to start it.
type PlayRequest struct {
	Playlist string
	Files    []string // play these instead of Playlist (e.g. the test sound)
	Shuffle  bool
	Repeat   bool
	Volume   int
	FadeIn   time.Duration
	// Output is the output to play on (outputs package IDs, e.g. "dac",
	// "bt:AA:BB:…"); "" leaves MPD's outputs as they are. Before playing,
	// the reconciler resolves it (with Fallback) to one that's available.
	Output   string
	Fallback string
}

// Player is the playback engine the reconciler drives (MPD in production).
type Player interface {
	// Playing reports whether the player is currently playing (not
	// stopped or paused).
	Playing(ctx context.Context) (bool, error)
	// Play replaces whatever is queued with req's playlist and starts it.
	Play(ctx context.Context, req PlayRequest) error
	// Stop fades out over fadeOut and stops.
	Stop(ctx context.Context, fadeOut time.Duration) error
	// PlayingPlaylist reports whether the player is playing exactly the
	// stored playlist name (e.g. one a previous daemon process started).
	PlayingPlaylist(ctx context.Context, name string) (bool, error)
}

// Config is the scheduler's share of the device settings.
type Config struct {
	Schedules  []Schedule
	Location   Location
	QuietHours *QuietHours
	MaxVolume  int // 0 = no cap
}

const (
	// MaxSleep bounds how long the loop sleeps between evaluations, so
	// clock corrections and missed wake-ups are caught (§6.2).
	MaxSleep = 60 * time.Second
	// retryDelay is used when the player can't be reached.
	retryDelay = 5 * time.Second
	// DefaultManualFadeOut is the fade when stopping manual playback.
	DefaultManualFadeOut = 3 * time.Second
)

// Reconciler owns the schedule state and keeps the player in the desired
// state (§6.2): evaluate, compare with what the player is doing, act,
// sleep until the next transition or MaxSleep, repeat.
//
// It only stops playback it started (or a manual Stop asks for), so a
// client like myMPD can still be used between shows.
//
// Player calls run on the Run goroutine; a fade blocks the loop, so a
// manual action during a fade takes effect when the fade finishes.
type Reconciler struct {
	player Player
	log    *slog.Logger
	now    func() time.Time
	wake   chan struct{}

	mu       sync.Mutex
	cfg      Config
	override *Override
	manual   PlayRequest          // what a manual Play override plays
	manualN  int                  // bumped on each manual Play, so a new request restarts
	finished map[string]time.Time // window key → window stop, for pruning
	battery  *Battery
	state    State

	// ResolveOutput, if set, picks the output to use from a request's
	// Output and Fallback (§6.3) and says why if it had to fall back.
	ResolveOutput func(ctx context.Context, want, fallback string) (id, note string)

	// OnFinished, if set, is called when a window ends early, so it can
	// be persisted across reboots; it runs with the reconciler locked and
	// must not call back into it. OnState, if set, is called (unlocked)
	// after every evaluation. Set both before Run.
	OnFinished func(key string, stop time.Time)
	OnState    func(State)

	// Touched only by the Run goroutine.
	current *playing // what we started and believe is playing; nil if none
}

type playing struct {
	key     string // Window.Key(), or "manual#N"
	manual  bool
	stop    time.Time
	fadeOut time.Duration
}

// NewReconciler returns a reconciler; call Run to start it.
func NewReconciler(p Player, cfg Config, log *slog.Logger) *Reconciler {
	return &Reconciler{
		player:   p,
		log:      log,
		now:      time.Now,
		wake:     make(chan struct{}, 1),
		cfg:      cfg,
		finished: map[string]time.Time{},
	}
}

// Wake makes the loop re-evaluate now (player event, clock change, edit).
func (r *Reconciler) Wake() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// SetConfig replaces the schedules and settings and re-evaluates.
func (r *Reconciler) SetConfig(cfg Config) {
	r.mu.Lock()
	r.cfg = cfg
	r.mu.Unlock()
	r.Wake()
}

// Play starts manual playback, suspending the schedule until its next
// transition (§6.4).
func (r *Reconciler) Play(req PlayRequest) { r.setOverride(true, req) }

// Stop stops playback, suspending the schedule until its next transition.
func (r *Reconciler) Stop() { r.setOverride(false, PlayRequest{}) }

// Resume clears a manual override so the schedule is back in control.
func (r *Reconciler) Resume() {
	r.mu.Lock()
	r.override = nil
	r.mu.Unlock()
	r.Wake()
}

func (r *Reconciler) setOverride(play bool, req PlayRequest) {
	r.mu.Lock()
	o := NewOverride(play, r.input(r.now()))
	r.override, r.manual = &o, req
	r.manualN++
	r.mu.Unlock()
	r.Wake()
}

// State returns the desired state from the latest evaluation.
func (r *Reconciler) State() State {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state
}

// Run evaluates and reconciles until ctx is cancelled. It leaves the
// player as it is on return, so restarting the daemon doesn't cut a show.
func (r *Reconciler) Run(ctx context.Context) error {
	t := time.NewTimer(0)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		case <-r.wake:
		}
		now := r.now()
		next := r.step(ctx, now)
		t.Reset(next.Sub(now))
	}
}

// input builds an evaluation input; r.mu must be held.
func (r *Reconciler) input(now time.Time) Input {
	return Input{
		Now:        now,
		Schedules:  r.cfg.Schedules,
		Location:   r.cfg.Location,
		QuietHours: r.cfg.QuietHours,
		Override:   r.override,
		Battery:    r.battery,
		Finished:   func(w Window) bool { _, ok := r.finished[w.Key()]; return ok },
	}
}

// step runs one evaluate-and-reconcile pass and returns when to run next.
func (r *Reconciler) step(ctx context.Context, now time.Time) time.Time {
	isPlaying, err := r.player.Playing(ctx)
	if err != nil {
		r.log.Warn("player unavailable", "err", err)
		return now.Add(retryDelay)
	}

	r.mu.Lock()
	if r.override != nil && !r.override.active(now) {
		r.override = nil
	}
	if r.override != nil && r.override.Until.IsZero() {
		// The override was set with no window edge in view (next show more
		// than a day away). The horizon reaches at least a day ahead and we
		// run at least every MaxSleep, so the first edge to appear is the
		// next one after the override began (#13).
		in := r.input(now)
		in.Override = nil
		r.override.Until = Evaluate(in).NextWindowEdge
	}
	if c := r.current; c != nil && !isPlaying {
		// It stopped without us: end of playlist, a playback error, or
		// another client. Don't fight it; that window (or the manual
		// play) is over.
		r.log.Info("playback ended", "what", c.key)
		if c.manual {
			if r.override != nil && r.override.Playing {
				r.override = nil
			}
		} else {
			r.markFinished(c.key, c.stop)
		}
		r.current = nil
	}
	for k, stop := range r.finished {
		if now.Sub(stop) > 48*time.Hour {
			delete(r.finished, k)
		}
	}
	st := Evaluate(r.input(now))
	r.state = st
	cfg, manual, battery := r.cfg, r.manual, r.battery
	manualKey := fmt.Sprintf("manual#%d", r.manualN)
	r.mu.Unlock()
	if r.OnState != nil {
		r.OnState(st)
	}

	switch {
	case st.Playing && st.Reason == ReasonManual:
		if r.current == nil || r.current.key != manualKey {
			manual.Volume = capVolume(manual.Volume, cfg.MaxVolume)
			r.start(ctx, playing{key: manualKey, manual: true, fadeOut: DefaultManualFadeOut}, manual)
		}

	case st.Playing:
		w := *st.Window
		if r.current == nil || r.current.key != w.Key() {
			s := ScheduleByID(cfg.Schedules, w.ScheduleID)
			p := playing{key: w.Key(), stop: w.Stop, fadeOut: time.Duration(s.FadeOut)}
			if r.current == nil && isPlaying {
				// Already playing this window's playlist, e.g. after a
				// daemon restart: carry on rather than restart it (#4).
				if ok, err := r.player.PlayingPlaylist(ctx, s.Playlist); err == nil && ok {
					r.log.Info("adopting playback", "what", p.key, "playlist", s.Playlist)
					r.current = &p
					break
				}
			}
			r.start(ctx, p, PlayRequest{
				Playlist: s.Playlist,
				Shuffle:  s.Shuffle,
				Repeat:   s.Repeat,
				Volume:   battery.scaleVolume(capVolume(s.Volume, cfg.MaxVolume)),
				FadeIn:   time.Duration(s.FadeIn),
				Output:   s.Output,
				Fallback: s.FallbackOutput,
			})
		}

	case r.current != nil:
		r.log.Info("stopping", "what", r.current.key, "reason", st.Reason)
		if err := r.player.Stop(ctx, r.current.fadeOut); err != nil {
			r.log.Warn("stop failed", "err", err)
			return now.Add(retryDelay)
		}
		r.current = nil

	case st.Reason == ReasonManual && isPlaying:
		// Manual Stop of something we didn't start.
		if err := r.player.Stop(ctx, DefaultManualFadeOut); err != nil {
			r.log.Warn("stop failed", "err", err)
			return now.Add(retryDelay)
		}
	}

	next := now.Add(MaxSleep)
	if !st.Next.IsZero() && st.Next.Before(next) {
		next = st.Next
	}
	return next
}

// start plays req and records it as current if the player is then
// playing. If it isn't (missing or empty playlist), the window is marked
// finished so the loop doesn't retry every tick. If the player can't be
// reached at all, nothing is recorded and the next pass retries.
func (r *Reconciler) start(ctx context.Context, p playing, req PlayRequest) {
	if r.ResolveOutput != nil {
		id, note := r.ResolveOutput(ctx, req.Output, req.Fallback)
		if note != "" {
			r.log.Warn("output", "what", p.key, "note", note)
		}
		req.Output = id
	}
	r.log.Info("starting", "what", p.key, "playlist", req.Playlist, "volume", req.Volume, "output", req.Output)
	err := r.player.Play(ctx, req)
	ok, perr := r.player.Playing(ctx)
	switch {
	case perr != nil:
		r.log.Warn("play failed; will retry", "err", err, "status_err", perr)
	case ok:
		if err != nil {
			r.log.Warn("playing, with errors", "err", err)
		}
		r.current = &p
	default:
		r.log.Warn("play failed; giving up on this window", "what", p.key, "err", err)
		r.mu.Lock()
		if p.manual {
			r.override = nil
		} else {
			r.markFinished(p.key, p.stop)
		}
		r.mu.Unlock()
	}
}

// SetBattery applies the low-battery policy (nil for none) and
// re-evaluates (§9.4).
func (r *Reconciler) SetBattery(b *Battery) {
	r.mu.Lock()
	r.battery = b
	r.mu.Unlock()
	r.Wake()
}

// RestoreFinished loads windows that ended early before a restart, so
// they don't start again (e.g. a playlist that ran out). Call before Run.
func (r *Reconciler) RestoreFinished(m map[string]time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for k, v := range m {
		r.finished[k] = v
	}
}

// markFinished records a window that ended early; r.mu must be held.
func (r *Reconciler) markFinished(key string, stop time.Time) {
	r.finished[key] = stop
	if r.OnFinished != nil {
		r.OnFinished(key, stop)
	}
}

// Override returns the manual override in force, if any.
func (r *Reconciler) Override() *Override {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.override == nil {
		return nil
	}
	o := *r.override
	return &o
}

// Config returns the current configuration.
func (r *Reconciler) Config() Config {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

func capVolume(v, max int) int {
	if max > 0 && v > max {
		return max
	}
	return v
}

// scaleVolume applies Conserve's volume scale to a scheduled show.
func (b *Battery) scaleVolume(v int) int {
	if b == nil || b.VolumeScale <= 0 || b.VolumeScale >= 1 {
		return v
	}
	return int(math.Round(float64(v) * b.VolumeScale))
}
