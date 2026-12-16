package api

import (
	"math"
	"net/http"
	"strconv"
	"time"

	"forgejo.familybrown.org/dan/pi-musicbox/internal/power"
	"forgejo.familybrown.org/dan/pi-musicbox/internal/scheduler"
)

// Power is the battery side of the API (*power.Service).
type Power interface {
	Status() power.Status
	CurrentSettings() power.Settings
	Reconfigure(power.Settings)
}

// PowerSettingsKey is where power settings live in the database.
const PowerSettingsKey = "power"

type powerJSON struct {
	power.Status
	AmpOn *bool `json:"amp_on,omitempty"`
}

func (s *Server) powerStatus(w http.ResponseWriter, r *http.Request) {
	if s.Power == nil {
		httpError(w, http.StatusNotImplemented, "battery monitoring is off on this device")
		return
	}
	out := powerJSON{Status: s.Power.Status()}
	if s.AmpOn != nil {
		on := s.AmpOn()
		out.AmpOn = &on
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) powerSettings(w http.ResponseWriter, r *http.Request) {
	if s.Power == nil {
		httpError(w, http.StatusNotImplemented, "battery monitoring is off on this device")
		return
	}
	writeJSON(w, http.StatusOK, s.Power.CurrentSettings())
}

func (s *Server) updatePowerSettings(w http.ResponseWriter, r *http.Request) {
	if s.Power == nil {
		httpError(w, http.StatusNotImplemented, "battery monitoring is off on this device")
		return
	}
	set := power.DefaultSettings()
	if err := decode(r, &set); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := set.Validate(); err != nil {
		s.fail(w, r, badRequest{err})
		return
	}
	if err := s.DB.SetJSON(r.Context(), PowerSettingsKey, set); err != nil {
		s.fail(w, r, err)
		return
	}
	s.Power.Reconfigure(set)
	s.Notify()
	writeJSON(w, http.StatusOK, set)
}

// historyPoint is a downsampled history point.
type historyPoint struct {
	At    time.Time `json:"t"`
	Volts float64   `json:"v"`
	Amps  float64   `json:"a"`
	SoC   *float64  `json:"soc,omitempty"` // 0–100
}

// showEnergy is one past show's battery use (§7.6).
type showEnergy struct {
	ScheduleID int64     `json:"schedule_id"`
	Name       string    `json:"name"`
	Start      time.Time `json:"start"`
	Stop       time.Time `json:"stop"`
	SoCStart   *float64  `json:"soc_start,omitempty"` // 0–100
	SoCEnd     *float64  `json:"soc_end,omitempty"`
	Wh         float64   `json:"wh"` // energy drawn from the battery during the show
}

type historyJSON struct {
	Points []historyPoint `json:"points"`
	Shows  []showEnergy   `json:"shows"`
}

// historyBucket is the history chart's resolution.
const historyBucket = 10 * time.Minute

// powerHistory returns ?days= (1–30, default 7) of battery history in
// 10-minute averages, and energy per show (§7.6).
func (s *Server) powerHistory(w http.ResponseWriter, r *http.Request) {
	days := 7
	if v := r.URL.Query().Get("days"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 30 {
			s.fail(w, r, bad("days must be 1–30"))
			return
		}
		days = n
	}
	now := s.now()
	from := now.Add(-time.Duration(days) * 24 * time.Hour)
	mins, err := s.DB.PowerHistory(r.Context(), from, now)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := historyJSON{Points: []historyPoint{}, Shows: []showEnergy{}}

	// Downsample.
	var cur historyPoint
	var n, nSoC int
	var socSum float64
	flush := func() {
		if n == 0 {
			return
		}
		p := historyPoint{At: cur.At, Volts: round(cur.Volts/float64(n), 2), Amps: round(cur.Amps/float64(n), 2)}
		if nSoC > 0 {
			v := round(socSum/float64(nSoC)*100, 1)
			p.SoC = &v
		}
		out.Points = append(out.Points, p)
		cur, n, nSoC, socSum = historyPoint{}, 0, 0, 0
	}
	for _, m := range mins {
		b := m.At.Truncate(historyBucket)
		if n > 0 && !b.Equal(cur.At) {
			flush()
		}
		cur.At = b
		cur.Volts += m.Volts
		cur.Amps += m.Amps
		n++
		if m.SoC != nil {
			socSum += *m.SoC
			nSoC++
		}
	}
	flush()

	// Shows: past windows of the current schedules.
	cfg := s.Control.Config()
	start := scheduler.DateOf(from.In(cfg.Location.TZ))
	for _, d := range scheduler.Preview(cfg.Schedules, cfg.Location, start, days+1) {
		for _, win := range d.Windows {
			if !win.Start.Before(now) || win.Start.Before(from) {
				continue
			}
			end := win.Stop
			if end.After(now) {
				end = now
			}
			sh := showEnergy{ScheduleID: win.ScheduleID, Start: win.Start, Stop: end}
			if sc := scheduler.ScheduleByID(cfg.Schedules, win.ScheduleID); sc != nil {
				sh.Name = sc.Name
			}
			found := false
			for _, m := range mins {
				if m.At.Before(win.Start) || !m.At.Before(end) {
					continue
				}
				found = true
				if m.Amps > 0 {
					sh.Wh += m.Volts * m.Amps / 60
				}
				if m.SoC != nil {
					v := round(*m.SoC*100, 1)
					if sh.SoCStart == nil {
						sh.SoCStart = &v
					}
					sh.SoCEnd = &v
				}
			}
			if found {
				sh.Wh = round(sh.Wh, 1)
				out.Shows = append(out.Shows, sh)
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func round(x float64, places int) float64 {
	p := math.Pow(10, float64(places))
	return math.Round(x*p) / p
}

// MissingMonitor is shown when the battery sensor has gone.
const MissingMonitor = "The battery sensor isn't answering, so low-battery protection is off. " +
	"Check its wiring. If it was removed on purpose, set Battery monitor to None on the Battery page."

// batteryJSON is the battery summary on the home screen.
type batteryJSON struct {
	Percent    *int        `json:"percent,omitempty"`
	Estimating bool        `json:"estimating"`
	Charging   bool        `json:"charging"`
	Volts      float64     `json:"volts"`
	Level      power.Level `json:"level"`
	Missing    bool        `json:"missing,omitempty"` // see power.Status
	Reason     string      `json:"reason,omitempty"`
	Warnings   []string    `json:"warnings"`
}

func (s *Server) battery() *batteryJSON {
	if s.Power == nil {
		return nil
	}
	st := s.Power.Status()
	if st.Missing {
		return &batteryJSON{Missing: true, Warnings: []string{MissingMonitor}}
	}
	if !st.Present {
		return nil
	}
	return &batteryJSON{Percent: st.Percent, Estimating: st.Estimating, Charging: st.Charging,
		Volts: st.Volts, Level: st.Level, Reason: st.Reason, Warnings: st.Warnings}
}
