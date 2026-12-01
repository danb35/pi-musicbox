package scheduler

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"
)

// Settings are the device-wide settings the scheduler needs (§6.1, §6.5).
type Settings struct {
	// Location is nil until the user sets it. Fixed-time schedules still
	// work (in the system time zone); solar ones are skipped with a
	// warning.
	Location   *LocationSettings `json:"location,omitempty"`
	QuietHours *QuietHours       `json:"quiet_hours,omitempty"`
	MaxVolume  int               `json:"max_volume,omitempty"` // 0 = no cap
}

// LocationSettings is where the device is, as stored.
type LocationSettings struct {
	Lat      float64 `json:"lat"`
	Lon      float64 `json:"lon"`
	Timezone string  `json:"timezone"`
}

// Validate checks the settings.
func (s Settings) Validate() error {
	if l := s.Location; l != nil {
		if l.Lat < -90 || l.Lat > 90 || l.Lon < -180 || l.Lon > 180 {
			return fmt.Errorf("location %v,%v out of range", l.Lat, l.Lon)
		}
		if _, err := time.LoadLocation(l.Timezone); err != nil || l.Timezone == "" {
			return fmt.Errorf("unknown timezone %q", l.Timezone)
		}
	}
	if q := s.QuietHours; q != nil {
		if err := q.From.validate(); err != nil {
			return fmt.Errorf("quiet_hours: %w", err)
		}
		if err := q.To.validate(); err != nil {
			return fmt.Errorf("quiet_hours: %w", err)
		}
	}
	if s.MaxVolume < 0 || s.MaxVolume > 100 {
		return fmt.Errorf("max_volume %d out of range 0–100", s.MaxVolume)
	}
	return nil
}

// BuildConfig validates settings and schedules and combines them into a
// scheduler Config.
func BuildConfig(s Settings, schedules []Schedule) (Config, error) {
	if err := s.Validate(); err != nil {
		return Config{}, err
	}
	ids := map[int64]bool{}
	for _, sc := range schedules {
		if err := sc.Validate(); err != nil {
			return Config{}, fmt.Errorf("schedule %d (%s): %w", sc.ID, sc.Name, err)
		}
		if ids[sc.ID] {
			return Config{}, fmt.Errorf("duplicate schedule id %d", sc.ID)
		}
		ids[sc.ID] = true
	}
	loc := Location{TZ: SystemZone(), NoCoords: true}
	if l := s.Location; l != nil {
		tz, _ := time.LoadLocation(l.Timezone) // checked by Validate
		loc = Location{Lat: l.Lat, Lon: l.Lon, TZ: tz}
	}
	return Config{Schedules: schedules, Location: loc, QuietHours: s.QuietHours, MaxVolume: s.MaxVolume}, nil
}

// File is the JSON schedule file read by musicbox-schedule, and imported
// into the database by musicboxd on first start. Schedules use the same
// fields as the API (§6.1).
type File struct {
	Settings
	Schedules []Schedule `json:"schedules"`
}

// ReadFile loads and validates a schedule file.
func ReadFile(path string) (File, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return File{}, err
	}
	var f File
	if err := json.Unmarshal(b, &f); err != nil {
		return File{}, fmt.Errorf("%s: %w", path, err)
	}
	if _, err := BuildConfig(f.Settings, f.Schedules); err != nil {
		return File{}, fmt.Errorf("%s: %w", path, err)
	}
	return f, nil
}

// ReadConfigFile loads a schedule file as a Config.
func ReadConfigFile(path string) (Config, error) {
	f, err := ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	return BuildConfig(f.Settings, f.Schedules)
}

// ErrNoLocation means a solar trigger can't be resolved because the
// device's location hasn't been set.
var ErrNoLocation = errors.New("location not set")
