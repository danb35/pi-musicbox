package netwatch

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// Driver is what the watcher needs from NetworkManager (*NM).
type Driver interface {
	Status(ctx context.Context) (Status, error)
	Known(ctx context.Context) ([]Known, error)
	EnsureHotspot(ctx context.Context, h HotspotConfig) error
	StartHotspot(ctx context.Context) error
	TryKnown(ctx context.Context, timeout time.Duration) error
	HotspotClients(ctx context.Context) (int, error)
}

// Timings (§8.2).
const (
	BootWait      = 45 * time.Second // at boot, wait this long for a known network
	LinkLossGrace = 5 * time.Minute  // a lost network gets this long to come back
	RetryEvery    = 5 * time.Minute  // in hotspot mode, retry known networks this often
	TryTimeout    = 45 * time.Second // per retry
	tick          = 10 * time.Second
)

// Watcher keeps the device reachable (§8.2): on a known network if it
// can, otherwise on the setup hotspot.
//
//   - At boot, wait BootWait for NM to join a known network; if none,
//     start the hotspot.
//   - If the network drops and doesn't come back within LinkLossGrace,
//     start the hotspot. Playback is unaffected either way.
//   - In hotspot mode, every RetryEvery, if no phone is connected and
//     there's a saved network, take the hotspot down and try. The single
//     radio can't scan without disrupting the hotspot, hence the
//     no-clients rule.
type Watcher struct {
	D        Driver
	Log      *slog.Logger
	Hotspot  func() HotspotConfig // current hotspot settings
	OnChange func()               // status changed (for the UI); may be nil
	// BeforeHotspot, if set, runs just before the hotspot comes up, while
	// the radio can still scan (e.g. to remember nearby networks for the
	// captive portal).
	BeforeHotspot func(ctx context.Context)

	mu           sync.Mutex
	status       Status
	started      time.Time
	lastOnline   time.Time // last time in client mode
	hotspotSince time.Time
	lastTry      time.Time
	paused       int
	force        bool
}

// Status returns the last observed Wi-Fi status.
func (w *Watcher) Status() Status {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.status
}

// Pause stops the watcher from acting until the returned func is called;
// used while joining a network from the UI, which handles its own fallback.
func (w *Watcher) Pause() (resume func()) {
	w.mu.Lock()
	w.paused++
	w.mu.Unlock()
	return func() {
		w.mu.Lock()
		w.paused--
		w.lastOnline = time.Now() // don't fall back the instant we resume
		w.mu.Unlock()
	}
}

// ForceHotspot starts the hotspot at the next tick, whatever the network
// state (button hold, §7.7; or "Start hotspot" in Settings).
func (w *Watcher) ForceHotspot() {
	w.mu.Lock()
	w.force = true
	w.mu.Unlock()
}

// Run watches until ctx is cancelled.
func (w *Watcher) Run(ctx context.Context) {
	w.mu.Lock()
	w.started = time.Now()
	w.mu.Unlock()
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		w.step(ctx, time.Now())
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (w *Watcher) setStatus(st Status) {
	w.mu.Lock()
	changed := st != w.status
	w.status = st
	w.mu.Unlock()
	if changed && w.OnChange != nil {
		w.OnChange()
	}
}

func (w *Watcher) step(ctx context.Context, now time.Time) {
	st, err := w.D.Status(ctx)
	if err != nil {
		w.Log.Warn("wifi status", "err", err)
		return
	}
	w.setStatus(st)

	w.mu.Lock()
	if w.started.IsZero() {
		w.started = now
	}
	paused, force := w.paused > 0, w.force
	w.force = false
	if st.Mode == ModeClient {
		w.lastOnline = now
	}
	if st.Mode != ModeHotspot {
		if !w.hotspotSince.IsZero() && st.Mode != ModeClient {
			// Just left the hotspot by other means (e.g. NM or someone
			// bringing a network up): give that attempt the full grace
			// period instead of measuring from before the hotspot.
			w.lastOnline = now
		}
		w.hotspotSince = time.Time{}
	} else if w.hotspotSince.IsZero() {
		w.hotspotSince = now
	}
	lastOnline, started, since, lastTry := w.lastOnline, w.started, w.hotspotSince, w.lastTry
	w.mu.Unlock()
	if paused {
		return
	}

	switch {
	case force:
		w.Log.Info("starting hotspot on request")
		w.startHotspot(ctx, now)

	case st.Mode == ModeHotspot:
		if now.Sub(since) < RetryEvery || now.Sub(lastTry) < RetryEvery {
			return
		}
		w.mu.Lock()
		w.lastTry = now
		w.mu.Unlock()
		if n, err := w.D.HotspotClients(ctx); err != nil || n > 0 {
			return // someone is using it (or we can't tell): leave it up
		}
		if k, err := w.D.Known(ctx); err != nil || len(k) == 0 {
			return // nothing to try
		}
		w.Log.Info("hotspot idle; trying known networks")
		err := w.D.TryKnown(ctx, TryTimeout)
		if err == nil {
			w.Log.Info("back on a known network")
			w.refresh(ctx)
			return
		}
		w.Log.Info("no known network reachable; hotspot again", "err", err)
		w.startHotspot(ctx, now)

	case st.Mode == ModeClient:
		// all good

	default: // disconnected or stuck connecting
		ref, grace := started, BootWait
		if !lastOnline.IsZero() {
			ref, grace = lastOnline, LinkLossGrace
		}
		if now.Sub(ref) >= grace {
			w.Log.Info("no network; starting hotspot", "offline_for", now.Sub(ref).Round(time.Second))
			w.startHotspot(ctx, now)
		}
	}
}

func (w *Watcher) startHotspot(ctx context.Context, now time.Time) {
	w.mu.Lock()
	w.lastTry = now
	w.hotspotSince = now
	w.mu.Unlock()
	if w.BeforeHotspot != nil {
		w.BeforeHotspot(ctx)
	}
	h := w.Hotspot()
	if err := w.D.EnsureHotspot(ctx, h); err != nil {
		w.Log.Error("configuring hotspot", "err", err)
		return
	}
	if err := w.D.StartHotspot(ctx); err != nil {
		w.Log.Error("starting hotspot", "err", err)
		return
	}
	w.Log.Info("hotspot up", "ssid", h.SSID)
	w.refresh(ctx)
}

func (w *Watcher) refresh(ctx context.Context) {
	if st, err := w.D.Status(ctx); err == nil {
		w.setStatus(st)
	}
}

// Refresh re-reads the status now (after a change made through the API).
func (w *Watcher) Refresh(ctx context.Context) { w.refresh(ctx) }
