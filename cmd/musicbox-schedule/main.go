// Command musicbox-schedule resolves a schedule file and prints what would
// play: a day-by-day preview, or the desired state at a given instant. It
// is the Phase 1 CLI for checking schedules before the daemon and UI exist.
//
//	musicbox-schedule -config schedules.json preview [-from 2026-12-01] [-days 7]
//	musicbox-schedule -config schedules.json now [-at 2026-12-01T18:30:00-05:00]
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"
	_ "time/tzdata" // fallback if the system has no zoneinfo

	"forgejo.familybrown.org/dan/pi-musicbox/internal/scheduler"
)

// config is the file format: the same schedule fields as the API, plus the
// global settings the scheduler needs.
type config struct {
	Location struct {
		Lat      float64 `json:"lat"`
		Lon      float64 `json:"lon"`
		Timezone string  `json:"timezone"`
	} `json:"location"`
	QuietHours *scheduler.QuietHours `json:"quiet_hours,omitempty"`
	Schedules  []scheduler.Schedule  `json:"schedules"`
}

func main() {
	if err := run(os.Args[1:], os.Stdout, time.Now()); err != nil {
		fmt.Fprintln(os.Stderr, "musicbox-schedule:", err)
		os.Exit(1)
	}
}

func run(args []string, out io.Writer, now time.Time) error {
	fs := flag.NewFlagSet("musicbox-schedule", flag.ContinueOnError)
	path := fs.String("config", "schedules.json", "schedule file (JSON)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, loc, err := load(*path)
	if err != nil {
		return err
	}
	for _, s := range cfg.Schedules {
		if err := s.Validate(); err != nil {
			return fmt.Errorf("schedule %d (%s): %w", s.ID, s.Name, err)
		}
	}

	if fs.NArg() == 0 {
		return errors.New("missing command: preview or now")
	}
	cmd, rest := fs.Arg(0), fs.Args()[1:]
	switch cmd {
	case "preview":
		sub := flag.NewFlagSet("preview", flag.ContinueOnError)
		from := sub.String("from", "", "first day, YYYY-MM-DD (default today)")
		days := sub.Int("days", 7, "number of days")
		if err := sub.Parse(rest); err != nil {
			return err
		}
		start := scheduler.DateOf(now.In(loc.TZ))
		if *from != "" {
			t, err := time.ParseInLocation(time.DateOnly, *from, loc.TZ)
			if err != nil {
				return err
			}
			start = scheduler.DateOf(t)
		}
		preview(out, cfg, loc, start, *days)
	case "now":
		sub := flag.NewFlagSet("now", flag.ContinueOnError)
		atStr := sub.String("at", "", "instant to evaluate, RFC 3339 (default now)")
		if err := sub.Parse(rest); err != nil {
			return err
		}
		if *atStr != "" {
			t, err := time.Parse(time.RFC3339, *atStr)
			if err != nil {
				return err
			}
			now = t
		}
		state(out, cfg, loc, now)
	default:
		return fmt.Errorf("unknown command %q", cmd)
	}
	return nil
}

func load(path string) (config, scheduler.Location, error) {
	var cfg config
	b, err := os.ReadFile(path)
	if err != nil {
		return cfg, scheduler.Location{}, err
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		return cfg, scheduler.Location{}, fmt.Errorf("%s: %w", path, err)
	}
	tz, err := time.LoadLocation(cfg.Location.Timezone)
	if err != nil {
		return cfg, scheduler.Location{}, err
	}
	return cfg, scheduler.Location{Lat: cfg.Location.Lat, Lon: cfg.Location.Lon, TZ: tz}, nil
}

const clock = "Mon Jan 2 15:04 MST"

func preview(out io.Writer, cfg config, loc scheduler.Location, from scheduler.Date, days int) {
	for _, d := range scheduler.Preview(cfg.Schedules, loc, from, days) {
		fmt.Fprintf(out, "%s %s\n", d.Date, d.Date.Weekday().String()[:3])
		if len(d.Windows) == 0 && len(d.Warnings) == 0 {
			fmt.Fprintln(out, "  (nothing)")
		}
		for _, w := range d.Windows {
			s := scheduler.ScheduleByID(cfg.Schedules, w.ScheduleID)
			stop := w.Stop.Format("15:04")
			if w.Stop.YearDay() != w.Start.YearDay() {
				stop += " (+1d)"
			}
			if w.OpenEnded {
				stop = "end of playlist"
			} else if w.StopAtPlaylistEnd {
				stop += " or end of playlist"
			}
			fmt.Fprintf(out, "  %s – %s  %s: %s\n", w.Start.Format("15:04"), stop, s.Name, s.Playlist)
		}
		for _, w := range d.Warnings {
			fmt.Fprintf(out, "  ! %s\n", w.Error())
		}
	}
}

func state(out io.Writer, cfg config, loc scheduler.Location, now time.Time) {
	st := scheduler.Evaluate(scheduler.Input{
		Now: now, Schedules: cfg.Schedules, Location: loc, QuietHours: cfg.QuietHours,
	})
	fmt.Fprintf(out, "at:      %s\n", now.In(loc.TZ).Format(clock))
	fmt.Fprintf(out, "playing: %v (%s)\n", st.Playing, st.Reason)
	if st.Window != nil {
		s := scheduler.ScheduleByID(cfg.Schedules, st.Window.ScheduleID)
		fmt.Fprintf(out, "window:  %s, %s – %s\n", s.Name,
			st.Window.Start.Format(clock), st.Window.Stop.Format(clock))
	}
	if !st.Next.IsZero() {
		fmt.Fprintf(out, "next:    %s\n", st.Next.Format(clock))
	}
	for _, w := range st.Warnings {
		fmt.Fprintf(out, "warning: %s\n", w.Error())
	}
}
