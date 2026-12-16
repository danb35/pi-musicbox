package power

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sync"
	"time"

	"forgejo.familybrown.org/dan/pi-musicbox/internal/scheduler"
)

// Settings configure the battery monitor and policy (§7.6 "Power").
type Settings struct {
	// Monitor is "auto" (use an INA226 if one answers), "ina226", or
	// "none" (battery features off; schedules run as configured).
	Monitor       string         `json:"monitor"`
	I2CBus        int            `json:"i2c_bus"`
	Address       int            `json:"address"`
	ShuntOhms     float64        `json:"shunt_ohms"`
	InvertCurrent bool           `json:"invert_current"`
	Battery       Battery        `json:"battery"`
	Policy        PolicySettings `json:"policy"`
}

// DefaultSettings returns the DESIGN §3 and §9 defaults.
func DefaultSettings() Settings {
	return Settings{
		Monitor: "auto", I2CBus: 1, Address: DefaultINA226Addr, ShuntOhms: DefaultShuntOhms,
		Battery: DefaultBattery(), Policy: DefaultPolicy(),
	}
}

// Validate checks the settings.
func (s Settings) Validate() error {
	switch s.Monitor {
	case "auto", "ina226", "none":
	default:
		return fmt.Errorf("monitor must be auto, ina226 or none")
	}
	p, b := s.Policy, s.Battery
	switch {
	case s.Address < 0x40 || s.Address > 0x4f:
		return errors.New("INA226 address must be 0x40–0x4f")
	case s.ShuntOhms <= 0 || s.ShuntOhms > 1:
		return errors.New("shunt resistance out of range")
	case b.CapacityAh <= 0 || b.CapacityAh > 1000:
		return errors.New("battery capacity out of range")
	case b.ChargeEfficiency <= 0.5 || b.ChargeEfficiency > 1:
		return errors.New("charge efficiency must be 0.5–1")
	case b.FloatV <= 10 || b.AbsorptionV < b.FloatV || b.AbsorptionV > 16:
		return errors.New("absorption must be ≥ float voltage, both 10–16 V")
	case !(p.ShutdownPct < p.SkipPct && p.SkipPct < p.ConservePct && p.ConservePct < 100 && p.ShutdownPct >= 0):
		return errors.New("thresholds must be shutdown < skip < conserve < 100")
	case p.ConserveVolume <= 0 || p.ConserveVolume > 1 || p.ConserveLength <= 0 || p.ConserveLength > 1:
		return errors.New("conserve volume and length must be 0–100%")
	case !(p.ShutdownV < p.LoadedFloorV && p.LoadedFloorV <= p.RestingFloorV && p.RestingFloorV < p.FloorReleaseV):
		return errors.New("voltages must be shutdown < loaded floor ≤ resting floor < release")
	}
	return nil
}

// Status is the battery as the UI shows it.
type Status struct {
	Monitor string `json:"monitor"`
	Present bool   `json:"present"` // a monitor is answering
	// Missing: none is answering, but one is expected (set to "ina226",
	// or seen before on "auto"), so low-battery protection is off.
	Missing    bool      `json:"missing,omitempty"`
	Error      string    `json:"error,omitempty"`
	Volts      float64   `json:"volts"`
	Amps       float64   `json:"amps"` // > 0 discharging
	Watts      float64   `json:"watts"`
	Percent    *int      `json:"percent,omitempty"` // absent while estimating
	Estimating bool      `json:"estimating"`
	Charging   bool      `json:"charging"`
	TempC      *float64  `json:"temp_c,omitempty"`
	Level      Level     `json:"level"`
	Reason     string    `json:"reason,omitempty"`
	LevelSince time.Time `json:"level_since,omitzero"`
	Warnings   []string  `json:"warnings"`
	UpdatedAt  time.Time `json:"updated_at,omitzero"`
}

// Minute is one minute of averaged readings, for the history.
type Minute struct {
	At    time.Time
	Volts float64
	Amps  float64
	SoC   *float64
	Temp  *float64
}

// Service runs the battery monitor and policy (§9.3–9.5).
type Service struct {
	Log      *slog.Logger
	Settings Settings
	// Load and Save persist the charge estimate across restarts.
	LoadSoC func(ctx context.Context) (SoC, bool)
	SaveSoC func(ctx context.Context, s SoC) error
	// Seen and MarkSeen remember that a monitor has been found once, so
	// on "auto" a missing one is reported, not taken as "none fitted".
	Seen     func(ctx context.Context) bool
	MarkSeen func(ctx context.Context) error
	// Record stores a minute of history.
	Record func(ctx context.Context, m Minute) error
	// OnPolicy hands the scheduler the policy's restriction (nil = none).
	OnPolicy func(*scheduler.Battery)
	// OnChange is called when Status changes (for the UI).
	OnChange func()
	// PowerOff shuts the Pi down cleanly.
	PowerOff func() error

	// Open opens the meter; tests replace it.
	Open func(Settings) (Meter, error)
	// ReadTemp reads the battery temperature; tests replace it.
	ReadTemp func() (float64, bool)

	mu       sync.Mutex
	status   Status
	reconfig chan Settings
}

// Status returns the latest status.
func (s *Service) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.status
	st.Warnings = append([]string{}, st.Warnings...)
	return st
}

// CurrentSettings returns the settings in use.
func (s *Service) CurrentSettings() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Settings
}

// Reconfigure applies new settings (reopening the meter if needed).
func (s *Service) Reconfigure(set Settings) {
	s.mu.Lock()
	s.Settings = set
	ch := s.reconfig
	s.mu.Unlock()
	if ch != nil {
		select {
		case ch <- set:
		default:
		}
	}
}

func openINA(set Settings) (Meter, error) {
	return OpenINA226(set.I2CBus, uint16(set.Address), set.ShuntOhms, set.InvertCurrent)
}

const (
	sampleEvery  = time.Second
	publishEvery = 10 * time.Second
	tempEvery    = 30 * time.Second
	saveSoCEvery = 5 * time.Minute
	reopenEvery  = time.Minute
	hotC         = 50
	// minPackV is less than a 12 V battery can give and still run the Pi:
	// anything lower means the sensor isn't connected to one.
	minPackV = 8
)

// shutdownDelay lets the show fade and stop before powering off; a
// variable so tests can shorten it.
var shutdownDelay = 20 * time.Second

// run-loop state, kept off the Service so the loop owns it.
type loop struct {
	set          Settings
	meter        Meter
	lastOpen     time.Time
	openErr      error
	soc          SoC
	policy       Policy
	lastRead     Reading
	readErrs     int
	temp         *float64
	lastTemp     time.Time
	lastPublish  time.Time
	lastSave     time.Time
	minute       time.Time
	sumV, sumA   float64
	n            int
	shuttingDown bool
	noPack       bool // the last reading was below minPackV
	seen         bool // a monitor has been found, now or before
}

// Run monitors until ctx is cancelled.
func (s *Service) Run(ctx context.Context) {
	if s.Open == nil {
		s.Open = openINA
	}
	if s.ReadTemp == nil {
		s.ReadTemp = ReadBatteryTemp
	}
	s.mu.Lock()
	s.reconfig = make(chan Settings, 1)
	l := &loop{set: s.Settings}
	s.mu.Unlock()
	if s.LoadSoC != nil {
		if soc, ok := s.LoadSoC(ctx); ok {
			l.soc = soc
		}
	}
	if s.Seen != nil {
		l.seen = s.Seen(ctx)
	}
	if s.OnPolicy != nil {
		s.OnPolicy(nil)
	}
	t := time.NewTicker(sampleEvery)
	defer t.Stop()
	defer func() {
		if l.meter != nil {
			l.meter.Close()
		}
		if s.SaveSoC != nil && l.soc.Known {
			s.SaveSoC(context.Background(), l.soc)
		}
	}()
	for {
		s.step(ctx, l, time.Now())
		select {
		case <-ctx.Done():
			return
		case set := <-s.reconfig:
			if l.meter != nil {
				l.meter.Close()
				l.meter = nil
			}
			l.set, l.lastOpen = set, time.Time{}
		case <-t.C:
		}
	}
}

func (s *Service) step(ctx context.Context, l *loop, now time.Time) {
	if l.set.Monitor == "none" {
		s.publish(l, now, false)
		return
	}
	if l.meter == nil {
		if !l.lastOpen.IsZero() && now.Sub(l.lastOpen) < reopenEvery {
			return
		}
		l.lastOpen = now
		m, err := s.Open(l.set)
		if err != nil {
			if l.openErr == nil || l.openErr.Error() != err.Error() {
				s.Log.Info("no battery monitor", "err", err)
			}
			l.openErr = err
			s.publish(l, now, false)
			return
		}
		s.Log.Info("battery monitor found", "addr", fmt.Sprintf("0x%02x", l.set.Address), "shunt_ohms", l.set.ShuntOhms)
		l.meter, l.openErr, l.readErrs = m, nil, 0
		if !l.seen && s.MarkSeen != nil {
			if err := s.MarkSeen(ctx); err != nil {
				s.Log.Warn("remembering the battery monitor", "err", err)
			}
		}
		l.seen = true
	}

	r, err := l.meter.Read()
	if err != nil {
		l.readErrs++
		if l.readErrs >= 10 {
			s.Log.Warn("battery monitor stopped answering", "err", err)
			l.meter.Close()
			l.meter, l.openErr = nil, err
		}
		s.publish(l, now, false)
		return
	}
	l.readErrs = 0
	l.lastRead = r

	// Don't let a loose or missing wire look like a flat battery and shut
	// the Pi down at every boot (#47).
	if noPack := r.Volts < minPackV; noPack != l.noPack {
		l.noPack = noPack
		l.lastPublish = time.Time{}
		if noPack {
			s.Log.Warn("battery sensor sees no battery; ignoring it", "volts", r.Volts)
		} else {
			s.Log.Info("battery sensor sees the battery", "volts", r.Volts)
		}
	}
	if l.noPack {
		if now.Sub(l.lastPublish) >= publishEvery {
			s.publish(l, now, true)
		}
		return
	}

	if l.soc.Update(r, now, l.set.Battery) {
		s.Log.Info("battery full; charge estimate re-anchored to 100%", "volts", r.Volts)
	}
	if l.policy.Update(r, l.soc, now, l.set.Policy) {
		level, reason, _ := l.policy.Level()
		s.Log.Info("battery policy", "level", level, "reason", reason)
		if s.OnPolicy != nil {
			s.OnPolicy(l.policy.Restriction(l.set.Policy))
		}
		s.publish(l, now, true)
	}
	if level, _, _ := l.policy.Level(); level == LevelShutdown && l.set.Policy.ShutdownEnabled && !l.shuttingDown {
		l.shuttingDown = true
		delay, soc := shutdownDelay, l.soc
		s.Log.Warn("battery critically low: shutting down", "in", delay)
		go func() {
			select {
			case <-ctx.Done():
				return
			case <-time.After(delay):
			}
			if s.SaveSoC != nil {
				s.SaveSoC(context.Background(), soc)
			}
			if s.PowerOff != nil {
				if err := s.PowerOff(); err != nil {
					s.Log.Error("power off failed", "err", err)
				}
			}
		}()
	}

	if now.Sub(l.lastTemp) >= tempEvery {
		l.lastTemp = now
		if c, ok := s.ReadTemp(); ok {
			l.temp = &c
		} else {
			l.temp = nil
		}
	}

	// Minute averages for the history.
	m := now.Truncate(time.Minute)
	if !l.minute.IsZero() && m.After(l.minute) && l.n > 0 && s.Record != nil {
		milli := func(x float64) float64 { return math.Round(x*1000) / 1000 }
		rec := Minute{At: l.minute, Volts: milli(l.sumV / float64(l.n)), Amps: milli(l.sumA / float64(l.n)), Temp: l.temp}
		if l.soc.Known {
			f := l.soc.Fraction
			rec.SoC = &f
		}
		if err := s.Record(ctx, rec); err != nil {
			s.Log.Warn("recording battery history", "err", err)
		}
		l.sumV, l.sumA, l.n = 0, 0, 0
	}
	if m.After(l.minute) {
		l.minute = m
	}
	l.sumV += r.Volts
	l.sumA += r.Amps
	l.n++

	if s.SaveSoC != nil && l.soc.Known && now.Sub(l.lastSave) >= saveSoCEvery {
		l.lastSave = now
		if err := s.SaveSoC(ctx, l.soc); err != nil {
			s.Log.Warn("saving charge estimate", "err", err)
		}
	}
	if now.Sub(l.lastPublish) >= publishEvery {
		s.publish(l, now, true)
	}
}

func (s *Service) publish(l *loop, now time.Time, present bool) {
	l.lastPublish = now
	st := Status{Monitor: l.set.Monitor, Present: present, Warnings: []string{}, UpdatedAt: now}
	if !present && (l.set.Monitor == "ina226" || l.set.Monitor == "auto" && l.seen) {
		st.Missing = true
		if l.openErr != nil {
			st.Error = l.openErr.Error()
		}
	}
	if present {
		r := l.lastRead
		st.Volts = math.Round(r.Volts*100) / 100
		st.Amps = math.Round(r.Amps*100) / 100
		st.Watts = math.Round(r.Volts*r.Amps*10) / 10
		st.Charging = r.Amps < -0.05
		st.Estimating = !l.soc.Known
		if l.soc.Known {
			p := l.soc.Percent()
			st.Percent = &p
		}
		st.TempC = l.temp
		if l.noPack {
			st.Warnings = append(st.Warnings, fmt.Sprintf("The battery sensor sees no battery (%.1f V), so low-battery protection is off. If a battery is connected, check the wire from battery + to the sensor's V+ (VBUS) terminal.", r.Volts))
		}
		st.Level, st.Reason, st.LevelSince = l.policy.Level()
		if l.temp != nil && *l.temp < 0 && st.Charging {
			st.Warnings = append(st.Warnings, fmt.Sprintf("Battery below 0 °C (%.0f °C) while charging: LiFePO4 can be damaged (§9.5).", *l.temp))
		}
		if l.temp != nil && *l.temp > hotC {
			st.Warnings = append(st.Warnings, fmt.Sprintf("Battery hot (%.0f °C).", *l.temp))
		}
	}
	s.mu.Lock()
	changed := st.Present != s.status.Present || st.Missing != s.status.Missing || st.Level != s.status.Level || st.Reason != s.status.Reason ||
		len(st.Warnings) != len(s.status.Warnings) || st.Volts != s.status.Volts || st.Amps != s.status.Amps
	s.status = st
	s.mu.Unlock()
	if changed && s.OnChange != nil {
		s.OnChange()
	}
}
