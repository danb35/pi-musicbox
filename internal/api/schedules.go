package api

import (
	"net/http"
	"slices"
	"strconv"
	"time"

	"forgejo.familybrown.org/dan/pi-musicbox/internal/scheduler"
)

func (s *Server) schedules(w http.ResponseWriter, r *http.Request) {
	scs, err := s.DB.Schedules(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, scs)
}

func (s *Server) schedule(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sc, err := s.DB.Schedule(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, sc)
}

func (s *Server) createSchedule(w http.ResponseWriter, r *http.Request) {
	var sc scheduler.Schedule
	if err := decode(r, &sc); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := sc.Validate(); err != nil {
		s.fail(w, r, badRequest{err})
		return
	}
	sc, err := s.DB.CreateSchedule(r.Context(), sc)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.reload(r.Context()); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, sc)
}

func (s *Server) updateSchedule(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var sc scheduler.Schedule
	if err := decode(r, &sc); err != nil {
		s.fail(w, r, err)
		return
	}
	sc.ID = id
	if err := sc.Validate(); err != nil {
		s.fail(w, r, badRequest{err})
		return
	}
	if err := s.DB.UpdateSchedule(r.Context(), sc); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.reload(r.Context()); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, sc)
}

func (s *Server) deleteSchedule(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.DB.DeleteSchedule(r.Context(), id); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.reload(r.Context()); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// runSchedule plays a schedule's playlist now, as a manual Play (§7.5).
func (s *Server) runSchedule(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sc, err := s.DB.Schedule(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.Control.Play(scheduler.PlayRequest{
		Playlist: sc.Playlist, Shuffle: sc.Shuffle, Repeat: sc.Repeat,
		Volume: sc.Volume, FadeIn: time.Duration(sc.FadeIn),
		Output: sc.Output, Fallback: sc.FallbackOutput,
	})
	s.Notify()
	w.WriteHeader(http.StatusNoContent)
}

// windowJSON is a resolved window as the UI sees it.
type windowJSON struct {
	ScheduleID        int64     `json:"schedule_id"`
	Name              string    `json:"name"`
	Playlist          string    `json:"playlist"`
	Start             time.Time `json:"start"`
	Stop              time.Time `json:"stop"`
	OpenEnded         bool      `json:"open_ended"`           // stops at end of playlist (Stop is the cap)
	StopAtPlaylistEnd bool      `json:"stop_at_playlist_end"` // may stop early
	Overlaps          bool      `json:"overlaps,omitempty"`   // overlaps another window
	QuietHours        bool      `json:"quiet_hours,omitempty"`
}

type warningJSON struct {
	ScheduleID int64  `json:"schedule_id"`
	Date       string `json:"date"`
	Message    string `json:"message"`
}

func toWindow(cfg scheduler.Config, w scheduler.Window) windowJSON {
	out := windowJSON{
		ScheduleID: w.ScheduleID, Start: w.Start, Stop: w.Stop,
		OpenEnded: w.OpenEnded, StopAtPlaylistEnd: w.StopAtPlaylistEnd,
	}
	if sc := scheduler.ScheduleByID(cfg.Schedules, w.ScheduleID); sc != nil {
		out.Name, out.Playlist = sc.Name, sc.Playlist
	}
	return out
}

func toWarnings(ws []scheduler.Warning) []warningJSON {
	out := []warningJSON{}
	for _, w := range ws {
		out = append(out, warningJSON{ScheduleID: w.ScheduleID, Date: w.Day.String(), Message: w.Err.Error()})
	}
	return out
}

type previewDay struct {
	Date     string        `json:"date"`
	Windows  []windowJSON  `json:"windows"`
	Warnings []warningJSON `json:"warnings"`
}

// preview returns each day's resolved windows (§7.5), flagging overlaps
// and windows that touch quiet hours. ?days= (1–31, default 7) and
// ?from=YYYY-MM-DD (default today).
func (s *Server) preview(w http.ResponseWriter, r *http.Request) {
	cfg := s.Control.Config()
	days := 7
	if v := r.URL.Query().Get("days"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 31 {
			s.fail(w, r, bad("days must be 1–31"))
			return
		}
		days = n
	}
	from := scheduler.DateOf(s.now().In(cfg.Location.TZ))
	if v := r.URL.Query().Get("from"); v != "" {
		t, err := time.ParseInLocation(time.DateOnly, v, cfg.Location.TZ)
		if err != nil {
			s.fail(w, r, bad("from must be YYYY-MM-DD"))
			return
		}
		from = scheduler.DateOf(t)
	}
	pd := scheduler.Preview(cfg.Schedules, cfg.Location, from, days)
	writeJSON(w, http.StatusOK, buildPreview(cfg, pd))
}

func buildPreview(cfg scheduler.Config, pd []scheduler.PreviewDay) []previewDay {
	var all []scheduler.Window
	for _, d := range pd {
		all = append(all, d.Windows...)
	}
	out := make([]previewDay, 0, len(pd))
	for _, d := range pd {
		day := previewDay{Date: d.Date.String(), Windows: []windowJSON{}, Warnings: toWarnings(d.Warnings)}
		for _, w := range d.Windows {
			wj := toWindow(cfg, w)
			wj.Overlaps = slices.ContainsFunc(all, func(o scheduler.Window) bool {
				return o.Key() != w.Key() && o.Start.Before(w.Stop) && w.Start.Before(o.Stop)
			})
			wj.QuietHours = touchesQuiet(cfg, w)
			day.Windows = append(day.Windows, wj)
		}
		out = append(out, day)
	}
	return out
}

// touchesQuiet reports whether any minute of w falls in quiet hours.
func touchesQuiet(cfg scheduler.Config, w scheduler.Window) bool {
	q := cfg.QuietHours
	if q == nil || q.From == q.To {
		return false
	}
	for t := w.Start; t.Before(w.Stop); t = t.Add(time.Minute) {
		if scheduler.InQuietHours(*q, t.In(cfg.Location.TZ)) {
			return true
		}
	}
	return false
}

// previewDraft resolves one unsaved schedule, so the editor can show real
// times while it's being built (§7.5). Body: {"schedule": {...}, "days": 7}.
func (s *Server) previewDraft(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Schedule scheduler.Schedule `json:"schedule"`
		Days     int                `json:"days"`
	}
	if err := decode(r, &b); err != nil {
		s.fail(w, r, err)
		return
	}
	if b.Days == 0 {
		b.Days = 7
	}
	if b.Days < 1 || b.Days > 31 {
		s.fail(w, r, bad("days must be 1–31"))
		return
	}
	sc := b.Schedule
	sc.Enabled = true // preview what it would do
	if err := sc.Validate(); err != nil {
		s.fail(w, r, badRequest{err})
		return
	}
	cfg := s.Control.Config()
	cfg.Schedules = []scheduler.Schedule{sc}
	from := scheduler.DateOf(s.now().In(cfg.Location.TZ))
	writeJSON(w, http.StatusOK, buildPreview(cfg, scheduler.Preview(cfg.Schedules, cfg.Location, from, b.Days)))
}
