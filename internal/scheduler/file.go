package scheduler

import (
	"encoding/json"
	"fmt"
	"os"
	"time"
)

// File is the JSON schedule file read by musicbox-schedule and, until the
// SQLite store exists, by musicboxd. Schedules use the same fields as the
// API (§6.1).
type File struct {
	Location struct {
		Lat      float64 `json:"lat"`
		Lon      float64 `json:"lon"`
		Timezone string  `json:"timezone"`
	} `json:"location"`
	QuietHours *QuietHours `json:"quiet_hours,omitempty"`
	MaxVolume  int         `json:"max_volume,omitempty"`
	Schedules  []Schedule  `json:"schedules"`
}

// ReadConfigFile loads and validates a schedule file.
func ReadConfigFile(path string) (Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	var f File
	if err := json.Unmarshal(b, &f); err != nil {
		return Config{}, fmt.Errorf("%s: %w", path, err)
	}
	tz, err := time.LoadLocation(f.Location.Timezone)
	if err != nil {
		return Config{}, fmt.Errorf("%s: timezone: %w", path, err)
	}
	ids := map[int64]bool{}
	for _, s := range f.Schedules {
		if err := s.Validate(); err != nil {
			return Config{}, fmt.Errorf("%s: schedule %d (%s): %w", path, s.ID, s.Name, err)
		}
		if ids[s.ID] {
			return Config{}, fmt.Errorf("%s: duplicate schedule id %d", path, s.ID)
		}
		ids[s.ID] = true
	}
	if f.MaxVolume < 0 || f.MaxVolume > 100 {
		return Config{}, fmt.Errorf("%s: max_volume %d out of range 0–100", path, f.MaxVolume)
	}
	return Config{
		Schedules:  f.Schedules,
		Location:   Location{Lat: f.Location.Lat, Lon: f.Location.Lon, TZ: tz},
		QuietHours: f.QuietHours,
		MaxVolume:  f.MaxVolume,
	}, nil
}
