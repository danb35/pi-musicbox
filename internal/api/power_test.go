package api

import (
	"context"
	"sync"
	"testing"
	"time"

	"forgejo.familybrown.org/dan/pi-musicbox/internal/power"
	"forgejo.familybrown.org/dan/pi-musicbox/internal/store"
)

type fakePower struct {
	mu  sync.Mutex
	st  power.Status
	set power.Settings
}

func (f *fakePower) Status() power.Status            { f.mu.Lock(); defer f.mu.Unlock(); return f.st }
func (f *fakePower) CurrentSettings() power.Settings { f.mu.Lock(); defer f.mu.Unlock(); return f.set }
func (f *fakePower) Reconfigure(s power.Settings)    { f.mu.Lock(); f.set = s; f.mu.Unlock() }

func TestPowerEndpoints(t *testing.T) {
	e := newEnv(t)
	pct := 62
	fp := &fakePower{set: power.DefaultSettings(),
		st: power.Status{Present: true, Volts: 13.1, Amps: 0.4, Percent: &pct, Level: power.LevelNormal, Warnings: []string{}}}
	e.srv.Power = fp
	on := true
	e.srv.AmpOn = func() bool { return on }

	var pj powerJSON
	if code := e.do("GET", "/api/power", nil, &pj); code != 200 || *pj.Percent != 62 || pj.AmpOn == nil || !*pj.AmpOn {
		t.Fatalf("power: %d %+v", code, pj)
	}
	set := power.DefaultSettings()
	set.Battery.CapacityAh = 50
	if code := e.do("PUT", "/api/power/settings", set, nil); code != 200 || fp.set.Battery.CapacityAh != 50 {
		t.Errorf("settings: %d %+v", code, fp.set.Battery)
	}
	var saved power.Settings
	if ok, _ := e.db.GetJSON(context.Background(), PowerSettingsKey, &saved); !ok || saved.Battery.CapacityAh != 50 {
		t.Error("settings not saved")
	}
	set.Policy.SkipPct = 60
	if code := e.do("PUT", "/api/power/settings", set, nil); code != 400 {
		t.Errorf("invalid thresholds: %d", code)
	}
	var st statusJSON
	e.do("GET", "/api/status", nil, &st)
	if st.Battery == nil || *st.Battery.Percent != 62 || st.BatteryReason != "" {
		t.Errorf("status battery %+v", st.Battery)
	}
}

func TestPowerHistoryShows(t *testing.T) {
	e := newEnv(t)
	e.srv.Power = &fakePower{}
	e.do("POST", "/api/schedules", evening("Evening", 17), nil) // 17:00–19:00 daily
	e.now = time.Date(2026, 12, 2, 12, 0, 0, 0, e.tz)
	ctx := context.Background()
	show := time.Date(2026, 12, 1, 17, 0, 0, 0, e.tz)
	for i := -30; i < 150; i++ { // 16:30–19:30
		at := show.Add(time.Duration(i) * time.Minute)
		soc := 0.9 - float64(max(0, i))*0.001
		amps := 0.1
		if i >= 0 && i < 120 {
			amps = 1.5 // amp on during the show
		}
		e.db.AddPowerMinute(ctx, store.PowerMinute{At: at, Volts: 13, Amps: amps, SoC: &soc})
	}
	var h historyJSON
	if code := e.do("GET", "/api/power/history?days=2", nil, &h); code != 200 {
		t.Fatal(code)
	}
	if len(h.Points) != 18 {
		t.Errorf("%d points, want 18 ten-minute buckets", len(h.Points))
	}
	if len(h.Shows) != 1 {
		t.Fatalf("shows %+v", h.Shows)
	}
	sh := h.Shows[0]
	// 120 min × 13 V × 1.5 A / 60 = 39 Wh.
	if sh.Name != "Evening" || sh.Wh != 39 || *sh.SoCStart != 90 || *sh.SoCEnd != 78.1 {
		t.Errorf("show %+v soc %v→%v", sh, *sh.SoCStart, *sh.SoCEnd)
	}
}
