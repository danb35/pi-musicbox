// Command musicboxd is the music box daemon. In this first cut it runs the
// scheduler against MPD: it reads a JSON schedule file (reloaded on
// SIGHUP), starts and stops playlists with fades, and resumes a show after
// a restart or power cut. The HTTP API, SQLite store, Wi-Fi and power
// management come in later phases (DESIGN.md §14).
package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	_ "time/tzdata" // fallback if the system has no zoneinfo

	"forgejo.familybrown.org/dan/pi-musicbox/internal/mpd"
	"forgejo.familybrown.org/dan/pi-musicbox/internal/scheduler"
)

func main() {
	config := flag.String("config", "/etc/musicbox/schedules.json", "schedule file (JSON)")
	mpdAddr := flag.String("mpd", mpd.DefaultSocket, "MPD socket path or host:port")
	debug := flag.Bool("debug", false, "debug logging")
	flag.Parse()

	level := slog.LevelInfo
	if *debug {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))

	cfg, err := scheduler.ReadConfigFile(*config)
	if err != nil {
		log.Error("loading schedules", "err", err)
		os.Exit(1)
	}
	log.Info("loaded schedules", "path", *config, "count", len(cfg.Schedules), "tz", cfg.Location.TZ)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	player := mpd.New(*mpdAddr)
	r := scheduler.NewReconciler(player, cfg, log)
	go player.Watch(ctx, log, r.Wake)

	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	go func() {
		for range hup {
			cfg, err := scheduler.ReadConfigFile(*config)
			if err != nil {
				log.Error("reload failed; keeping previous schedules", "err", err)
				continue
			}
			log.Info("reloaded schedules", "count", len(cfg.Schedules))
			r.SetConfig(cfg)
		}
	}()

	if err := r.Run(ctx); err != nil && ctx.Err() == nil {
		log.Error("scheduler stopped", "err", err)
		os.Exit(1)
	}
	log.Info("shutting down")
}
