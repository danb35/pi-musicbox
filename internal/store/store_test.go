package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"forgejo.familybrown.org/dan/pi-musicbox/internal/scheduler"
)

func open(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "musicbox.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, path
}

func sample() scheduler.Schedule {
	at := scheduler.ClockTime{Hour: 17}
	return scheduler.Schedule{
		Name: "Evening", Enabled: true, Playlist: "Mix", Volume: 70,
		Start: scheduler.Trigger{Kind: scheduler.KindTime, At: &at},
		Stop:  scheduler.Trigger{Kind: scheduler.KindDuration, Value: scheduler.Duration(time.Hour)},
	}
}

func TestScheduleCRUD(t *testing.T) {
	s, _ := open(t)
	ctx := context.Background()
	a, err := s.CreateSchedule(ctx, sample())
	if err != nil || a.ID == 0 {
		t.Fatalf("create: %+v %v", a, err)
	}
	b, _ := s.CreateSchedule(ctx, sample())
	a.Name = "Renamed"
	if err := s.UpdateSchedule(ctx, a); err != nil {
		t.Fatal(err)
	}
	got, err := s.Schedule(ctx, a.ID)
	if err != nil || got.Name != "Renamed" || *got.Start.At != *a.Start.At {
		t.Fatalf("get: %+v %v", got, err)
	}
	if err := s.DeleteSchedule(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	all, _ := s.Schedules(ctx)
	if len(all) != 1 || all[0].ID != a.ID {
		t.Fatalf("list: %+v", all)
	}
	if err := s.DeleteSchedule(ctx, b.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete missing: %v", err)
	}
	if _, err := s.Schedule(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Errorf("get missing: %v", err)
	}
	bad := sample()
	bad.Playlist = ""
	if _, err := s.CreateSchedule(ctx, bad); err == nil {
		t.Error("invalid schedule stored")
	}
}

func TestSettingsAndConfig(t *testing.T) {
	s, _ := open(t)
	ctx := context.Background()
	if empty, _ := s.Empty(ctx); !empty {
		t.Fatal("new database not empty")
	}
	cfg, err := s.Config(ctx)
	if err != nil || !cfg.Location.NoCoords {
		t.Fatalf("default config: %+v %v", cfg, err)
	}
	set := scheduler.Settings{
		Location:  &scheduler.LocationSettings{Lat: 40.7, Lon: -74, Timezone: "America/New_York"},
		MaxVolume: 80,
	}
	if err := s.SaveSettings(ctx, set); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveSettings(ctx, scheduler.Settings{Location: &scheduler.LocationSettings{Timezone: "Mars/Olympus"}}); err == nil {
		t.Error("bad timezone saved")
	}
	cfg, err = s.Config(ctx)
	if err != nil || cfg.Location.NoCoords || cfg.Location.TZ.String() != "America/New_York" || cfg.MaxVolume != 80 {
		t.Fatalf("config: %+v %v", cfg, err)
	}
}

func TestImportKeepsIDsAndReopen(t *testing.T) {
	s, path := open(t)
	ctx := context.Background()
	sc := sample()
	sc.ID = 3
	f := scheduler.File{Schedules: []scheduler.Schedule{sc}}
	f.Location = &scheduler.LocationSettings{Lat: 51.5, Lon: 0, Timezone: "Europe/London"}
	if err := s.Import(ctx, f); err != nil {
		t.Fatal(err)
	}
	next, _ := s.CreateSchedule(ctx, sample())
	if next.ID != 4 {
		t.Errorf("next id %d, want 4", next.ID)
	}
	s.Close()

	s2, err := Open(path) // migrations are idempotent
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	all, _ := s2.Schedules(ctx)
	if len(all) != 2 || all[0].ID != 3 {
		t.Errorf("after reopen: %+v", all)
	}
}

func TestFinishedWindows(t *testing.T) {
	s, _ := open(t)
	ctx := context.Background()
	now := time.Now().Truncate(time.Second)
	if err := s.MarkFinished(ctx, "old", now.Add(-72*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkFinished(ctx, "1@x", now); err != nil {
		t.Fatal(err)
	}
	m, err := s.FinishedWindows(ctx)
	if err != nil || len(m) != 1 || !m["1@x"].Equal(now) {
		t.Errorf("finished: %v %v", m, err)
	}
}

func TestJSONSettings(t *testing.T) {
	s, _ := open(t)
	ctx := context.Background()
	var v struct{ SSID string }
	if ok, err := s.GetJSON(ctx, "hotspot", &v); ok || err != nil {
		t.Fatalf("unset: %v %v", ok, err)
	}
	if err := s.SetJSON(ctx, "hotspot", map[string]string{"SSID": "MusicBox-1"}); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.GetJSON(ctx, "hotspot", &v); !ok || v.SSID != "MusicBox-1" {
		t.Errorf("got %v %+v", ok, v)
	}
	if empty, _ := s.Empty(ctx); !empty {
		t.Error("hotspot setting made the database non-empty for import")
	}
	if err := s.SetJSON(ctx, settingsKey, 1); err == nil {
		t.Error("SetJSON overwrote scheduler settings")
	}
}

func TestPowerHistory(t *testing.T) {
	s, _ := open(t)
	ctx := context.Background()
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	soc := 0.8
	for i := 0; i < 3; i++ {
		m := PowerMinute{At: base.Add(time.Duration(i) * time.Minute), Volts: 13.1, Amps: 2}
		if i == 1 {
			m.SoC = &soc
		}
		if err := s.AddPowerMinute(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.PowerHistory(ctx, base, base.Add(2*time.Minute))
	if err != nil || len(got) != 2 || got[0].SoC != nil || got[1].SoC == nil || *got[1].SoC != 0.8 {
		t.Fatalf("history %+v %v", got, err)
	}
	// A minute 31 days later prunes the old ones.
	s.AddPowerMinute(ctx, PowerMinute{At: base.Add(31 * 24 * time.Hour), Volts: 13, Amps: 1})
	if got, _ := s.PowerHistory(ctx, base, base.Add(time.Hour)); len(got) != 0 {
		t.Errorf("not pruned: %d", len(got))
	}
}
