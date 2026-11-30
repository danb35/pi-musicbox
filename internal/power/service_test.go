package power

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"forgejo.familybrown.org/dan/pi-musicbox/internal/scheduler"
)

type fakeMeter struct {
	mu sync.Mutex
	r  Reading
}

func (m *fakeMeter) Read() (Reading, error) { m.mu.Lock(); defer m.mu.Unlock(); return m.r, nil }
func (m *fakeMeter) Close() error           { return nil }
func (m *fakeMeter) set(r Reading)          { m.mu.Lock(); m.r = r; m.mu.Unlock() }

type recorder struct {
	mu       sync.Mutex
	minutes  []Minute
	policies []*scheduler.Battery
	off      int
	saved    []SoC
}

func newService(m Meter, rec *recorder) *Service {
	set := DefaultSettings()
	return &Service{
		Log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		Settings: set,
		Open: func(Settings) (Meter, error) {
			if m == nil {
				return nil, ErrNoMeter
			}
			return m, nil
		},
		ReadTemp: func() (float64, bool) { return 21.5, true },
		Record: func(_ context.Context, mi Minute) error {
			rec.mu.Lock()
			rec.minutes = append(rec.minutes, mi)
			rec.mu.Unlock()
			return nil
		},
		OnPolicy: func(b *scheduler.Battery) { rec.mu.Lock(); rec.policies = append(rec.policies, b); rec.mu.Unlock() },
		PowerOff: func() error { rec.mu.Lock(); rec.off++; rec.mu.Unlock(); return nil },
		SaveSoC: func(_ context.Context, s SoC) error {
			rec.mu.Lock()
			rec.saved = append(rec.saved, s)
			rec.mu.Unlock()
			return nil
		},
	}
}

func TestServiceWithoutMonitor(t *testing.T) {
	rec := &recorder{}
	s := newService(nil, rec)
	l := &loop{set: s.Settings}
	s.step(context.Background(), l, t0)
	if st := s.Status(); st.Present || st.Error != "" {
		t.Errorf("auto with no device: %+v", st)
	}
	l.set.Monitor = "ina226"
	l.lastOpen = time.Time{}
	s.step(context.Background(), l, t0.Add(time.Minute))
	if st := s.Status(); st.Present || !errors.Is(l.openErr, ErrNoMeter) || st.Error == "" {
		t.Errorf("ina226 with no device should report an error: %+v", st)
	}
}

func TestServiceRecordsMinutesAndAppliesPolicy(t *testing.T) {
	rec := &recorder{}
	m := &fakeMeter{r: Reading{Volts: 13.1, Amps: 2}}
	s := newService(m, rec)
	l := &loop{set: s.Settings}
	ctx := context.Background()
	for i := 0; i < 125; i++ {
		s.step(ctx, l, t0.Add(time.Duration(i)*time.Second))
	}
	if len(rec.minutes) != 2 || rec.minutes[0].Volts != 13.1 || rec.minutes[0].SoC != nil || *rec.minutes[0].Temp != 21.5 {
		t.Fatalf("minutes %+v", rec.minutes)
	}
	st := s.Status()
	if !st.Present || !st.Estimating || st.Percent != nil || st.Watts != 26.2 || st.Charging {
		t.Errorf("status %+v", st)
	}
	// Voltage floor under load → Skip handed to the scheduler.
	m.set(Reading{Volts: 11.95, Amps: 5})
	s.step(ctx, l, t0.Add(130*time.Second))
	if last := rec.policies[len(rec.policies)-1]; last == nil || !last.SkipScheduled {
		t.Errorf("policy %+v", rec.policies)
	}
	if s.Status().Level != LevelSkip {
		t.Errorf("level %v", s.Status().Level)
	}
}

func TestServiceShutsDown(t *testing.T) {
	old := shutdownDelay
	shutdownDelay = 10 * time.Millisecond
	defer func() { shutdownDelay = old }()
	ctx := context.Background()
	run := func(enabled bool) int {
		rec := &recorder{}
		s := newService(&fakeMeter{r: Reading{Volts: 11.6, Amps: 3}}, rec)
		s.Settings.Policy.ShutdownEnabled = enabled
		l := &loop{set: s.Settings}
		for i := 0; i <= 31; i++ {
			s.step(ctx, l, t0.Add(time.Duration(i)*time.Second))
		}
		time.Sleep(50 * time.Millisecond)
		rec.mu.Lock()
		defer rec.mu.Unlock()
		return rec.off
	}
	if n := run(true); n != 1 {
		t.Errorf("power off called %d times, want 1", n)
	}
	if n := run(false); n != 0 {
		t.Errorf("powered off %d times with shutdown disabled", n)
	}
}

func TestSettingsValidate(t *testing.T) {
	if err := DefaultSettings().Validate(); err != nil {
		t.Fatal(err)
	}
	bad := DefaultSettings()
	bad.Policy.SkipPct = 50
	if bad.Validate() == nil {
		t.Error("skip above conserve accepted")
	}
	bad = DefaultSettings()
	bad.Battery.AbsorptionV = 13
	if bad.Validate() == nil {
		t.Error("absorption below float accepted")
	}
}
