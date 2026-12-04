package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"forgejo.familybrown.org/dan/pi-musicbox/internal/mpd"
	"forgejo.familybrown.org/dan/pi-musicbox/internal/netwatch"
	"forgejo.familybrown.org/dan/pi-musicbox/internal/scheduler"
)

// statusJSON is everything the home screen shows (§7.2).
type statusJSON struct {
	Time     time.Time `json:"time"`
	Timezone string    `json:"timezone"`

	// What the scheduler wants and why.
	Playing     bool        `json:"playing"`
	Reason      string      `json:"reason"` // idle, schedule, manual, quiet_hours
	Window      *windowJSON `json:"window,omitempty"`
	ManualUntil *time.Time  `json:"manual_until,omitempty"` // when reason is manual; absent = until cleared
	Next        *time.Time  `json:"next,omitempty"`         // next scheduled transition
	NextShow    *windowJSON `json:"next_show,omitempty"`    // next window to start, within 8 days

	// What MPD is actually doing; absent if MPD can't be reached.
	Player      *mpd.Status `json:"player,omitempty"`
	PlayerError string      `json:"player_error,omitempty"`

	LocationSet bool          `json:"location_set"`
	Warnings    []warningJSON `json:"warnings"`

	Hostname string           `json:"hostname,omitempty"`
	Wifi     *netwatch.Status `json:"wifi,omitempty"`
	Battery  *batteryJSON     `json:"battery,omitempty"` // absent without a monitor
	// BatteryReason explains a battery restriction on schedules.
	BatteryReason string `json:"battery_reason,omitempty"`
	// AmpFault: the amplifier has shut itself down (FAULTZ low, §9.2).
	AmpFault bool `json:"amp_fault,omitempty"`
	// GoingDown is "reboot" or "shutdown" once one has been asked for.
	GoingDown string `json:"going_down,omitempty"`
}

func (s *Server) status(ctx context.Context) statusJSON {
	cfg := s.Control.Config()
	st := s.Control.State()
	now := s.now().In(cfg.Location.TZ)
	out := statusJSON{
		Time:        now,
		Timezone:    cfg.Location.TZ.String(),
		Playing:     st.Playing,
		Reason:      string(st.Reason),
		LocationSet: !cfg.Location.NoCoords,
		Warnings:    toWarnings(dedupe(st.Warnings)),
	}
	if st.Window != nil {
		w := toWindow(cfg, *st.Window)
		out.Window = &w
	}
	if !st.Next.IsZero() {
		out.Next = &st.Next
	}
	if o := s.Control.Override(); o != nil && st.Reason == scheduler.ReasonManual && !o.Until.IsZero() {
		out.ManualUntil = &o.Until
	}
	for _, d := range scheduler.Preview(cfg.Schedules, cfg.Location, scheduler.DateOf(now), 8) {
		for _, w := range d.Windows {
			if w.Start.After(now) {
				nw := toWindow(cfg, w)
				out.NextShow = &nw
				break
			}
		}
		if out.NextShow != nil {
			break
		}
	}
	out.Hostname = s.hostname()
	if g := s.goingDown.Load(); g != nil {
		out.GoingDown = *g
	}
	out.Battery = s.battery()
	if s.AmpFault != nil {
		out.AmpFault = s.AmpFault()
	}
	if out.Battery != nil && out.Battery.Level.String() != "normal" {
		out.BatteryReason = out.Battery.Reason
	}
	if s.Net != nil {
		ws := s.Net.Status()
		out.Wifi = &ws
	}
	if ps, err := s.Music.Status(ctx); err != nil {
		out.PlayerError = err.Error()
	} else {
		out.Player = &ps
	}
	return out
}

// dedupe keeps one warning per schedule (the same problem tends to repeat
// for yesterday, today and tomorrow).
func dedupe(ws []scheduler.Warning) []scheduler.Warning {
	seen := map[int64]bool{}
	var out []scheduler.Warning
	for _, w := range ws {
		if !seen[w.ScheduleID] {
			seen[w.ScheduleID] = true
			out = append(out, w)
		}
	}
	return out
}

func (s *Server) getStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.status(r.Context()))
}

// broker fans change notifications out to SSE clients. Each subscriber
// has a one-slot channel, so bursts of changes coalesce.
type broker struct {
	mu   sync.Mutex
	subs map[chan struct{}]bool
}

func (b *broker) subscribe() chan struct{} {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.subs == nil {
		b.subs = map[chan struct{}]bool{}
	}
	ch := make(chan struct{}, 1)
	b.subs[ch] = true
	return ch
}

func (b *broker) unsubscribe(ch chan struct{}) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.subs, ch)
}

func (b *broker) publish() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for ch := range b.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// heartbeat keeps proxies and phones from dropping an idle stream.
const heartbeat = 25 * time.Second

// events streams "status" events: one on connect, then one after each
// change (§5.4).
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		httpError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	ch := s.broker.subscribe()
	defer s.broker.unsubscribe(ch)
	ctx := r.Context()
	send := func() bool {
		b, _ := json.Marshal(s.status(ctx))
		_, err := fmt.Fprintf(w, "event: status\ndata: %s\n\n", b)
		fl.Flush()
		return err == nil
	}
	if !send() {
		return
	}
	t := time.NewTicker(heartbeat)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ch:
			// Let a burst settle (e.g. a fade's volume steps).
			select {
			case <-ctx.Done():
				return
			case <-time.After(150 * time.Millisecond):
			}
			if !send() {
				return
			}
		case <-t.C:
			// An event, not a comment, so the page can tell a quiet stream
			// from a dead one. Without data it wouldn't be delivered.
			if _, err := fmt.Fprint(w, "event: ping\ndata: 1\n\n"); err != nil {
				return
			}
			fl.Flush()
		}
	}
}
