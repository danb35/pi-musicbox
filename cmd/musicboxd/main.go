// Command musicboxd is the music box daemon. It runs the scheduler against
// MPD from the settings and schedules in its SQLite database, starts and
// stops playlists with fades, switches the amp, and resumes a show after a
// restart or power cut. Wi-Fi and battery management come in later phases
// (DESIGN.md §14).
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	_ "time/tzdata" // fallback if the system has no zoneinfo

	"forgejo.familybrown.org/dan/pi-musicbox/internal/api"
	"forgejo.familybrown.org/dan/pi-musicbox/internal/auth"
	"forgejo.familybrown.org/dan/pi-musicbox/internal/bluetooth"
	"forgejo.familybrown.org/dan/pi-musicbox/internal/mpd"
	"forgejo.familybrown.org/dan/pi-musicbox/internal/netwatch"
	"forgejo.familybrown.org/dan/pi-musicbox/internal/outputs"
	"forgejo.familybrown.org/dan/pi-musicbox/internal/panel"
	"forgejo.familybrown.org/dan/pi-musicbox/internal/power"
	"forgejo.familybrown.org/dan/pi-musicbox/internal/scheduler"
	"forgejo.familybrown.org/dan/pi-musicbox/internal/store"
	"forgejo.familybrown.org/dan/pi-musicbox/internal/system"
	"forgejo.familybrown.org/dan/pi-musicbox/internal/web"
)

func main() {
	dbPath := flag.String("db", "/data/musicbox/musicbox.db", "SQLite database")
	importPath := flag.String("import", "/etc/musicbox/schedules.json", "schedule file (JSON) to import when the database is empty")
	mpdAddr := flag.String("mpd", mpd.DefaultSocket, "MPD socket path or host:port")
	debug := flag.Bool("debug", false, "debug logging")
	ampChip := flag.String("amp-chip", "gpiochip0", "GPIO chip for the amp switch")
	ampLine := flag.Int("amp-gpio", 17, "GPIO line driving the amp switch (high = on); -1 for no amp switch")
	ampLead := flag.Duration("amp-lead", power.DefaultLead, "amp on this long before playback starts")
	ampHold := flag.Duration("amp-hold", power.DefaultHold, "amp stays on this long after playback stops")
	buttonLine := flag.Int("button-gpio", 27, "GPIO line of the play/stop button (to GND); -1 for none")
	ledLine := flag.Int("led-gpio", 22, "GPIO line of the status LED; -1 for none")
	faultLine := flag.Int("faultz-gpio", 23, "GPIO line of the amp's FAULTZ output (open drain); -1 to ignore")
	listen := flag.String("listen", ":80", `address for the UI and API: host:port, or "unix:/path"`)
	musicDir := flag.String("music-dir", "/data/music", "MPD's music directory (uploads go here)")
	webDir := flag.String("web", "/usr/share/musicbox/web", `serve the web UI from this directory ("" for the API only)`)
	outDir := flag.String("outputs-dir", "/data/musicbox-mpd", "directory MPD includes outputs.conf from (and reads the test sound)")
	useBT := flag.Bool("bluetooth", true, "manage Bluetooth speakers")
	wifiIface := flag.String("wifi", "wlan0", `Wi-Fi interface to manage (hotspot fallback, §8); "" to leave Wi-Fi alone`)
	flag.Parse()

	level := slog.LevelInfo
	if *debug {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))

	db, err := store.Open(*dbPath)
	if err != nil {
		log.Error("opening database", "err", err)
		os.Exit(1)
	}
	defer db.Close()
	if err := importOnce(db, *importPath, log); err != nil {
		log.Error("importing schedules", "path", *importPath, "err", err)
		os.Exit(1)
	}
	cfg, err := db.Config(context.Background())
	if err != nil {
		log.Error("loading schedules", "err", err)
		os.Exit(1)
	}
	log.Info("loaded schedules", "db", *dbPath, "count", len(cfg.Schedules), "tz", cfg.Location.TZ, "location_set", !cfg.Location.NoCoords)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	client := mpd.New(*mpdAddr)
	var player scheduler.Player = client
	var amp *power.AmpPlayer
	if *ampLine >= 0 {
		sw, err := power.OpenGPIO(*ampChip, *ampLine)
		if err != nil {
			log.Error("amp switch", "err", err)
			os.Exit(1)
		}
		amp = power.NewAmpPlayer(client, sw, *ampLead, *ampHold, log)
		defer func() {
			amp.Off()
			if err := sw.Close(); err != nil {
				log.Warn("releasing amp GPIO", "err", err)
			}
		}()
		player = amp
		log.Info("amp switch", "chip", *ampChip, "gpio", *ampLine, "lead", *ampLead, "hold", *ampHold)
	}
	r := scheduler.NewReconciler(player, cfg, log)
	if fin, err := db.FinishedWindows(context.Background()); err != nil {
		log.Warn("loading finished windows", "err", err)
	} else {
		r.RestoreFinished(fin)
	}
	r.OnFinished = func(key string, stop time.Time) {
		if err := db.MarkFinished(context.Background(), key, stop); err != nil {
			log.Warn("saving finished window", "err", err)
		}
	}
	srv := &api.Server{Music: client, Control: r, DB: db, MusicDir: *musicDir, Log: log,
		Hostname:    system.Hostname,
		SetHostname: func(ctx context.Context, name string) error { return system.SetHostname(ctx, name, nil) },
	}
	var netMgr *netwatch.Manager
	if *wifiIface != "" {
		nm := netwatch.NewNM(*wifiIface)
		mgr := &netwatch.Manager{NM: nm, Log: log,
			Load: func(ctx context.Context) (h netwatch.HotspotConfig, ok bool, err error) {
				ok, err = db.GetJSON(ctx, "hotspot", &h)
				return h, ok, err
			},
			Save: func(ctx context.Context, h netwatch.HotspotConfig) error { return db.SetJSON(ctx, "hotspot", h) },
		}
		mgr.Watcher = &netwatch.Watcher{D: nm, Log: log, OnChange: srv.Notify,
			Hotspot:       func() netwatch.HotspotConfig { return mgr.Hotspot(context.Background()) },
			BeforeHotspot: mgr.RememberNearby}
		// Keep the hotspot profile ready, so falling back is just "up".
		if err := nm.EnsureHotspot(ctx, mgr.Hotspot(ctx)); err != nil {
			log.Warn("preparing hotspot profile", "err", err)
		}
		srv.Net = mgr
		netMgr = mgr
		go mgr.Watcher.Run(ctx)
		log.Info("managing Wi-Fi", "iface", *wifiIface, "hotspot", mgr.Hotspot(ctx).SSID)
	}
	r.OnState = func(scheduler.State) { srv.Notify() }

	if amp != nil {
		srv.AmpOn = amp.On
	}

	// Battery monitor and low-battery policy (§9.3–9.4).
	pset := power.DefaultSettings()
	if _, err := db.GetJSON(ctx, api.PowerSettingsKey, &pset); err != nil {
		log.Warn("loading power settings; using defaults", "err", err)
		pset = power.DefaultSettings()
	}
	psvc := &power.Service{Log: log, Settings: pset,
		LoadSoC: func(ctx context.Context) (power.SoC, bool) {
			var soc power.SoC
			ok, err := db.GetJSON(ctx, "soc", &soc)
			return soc, ok && err == nil
		},
		SaveSoC: func(ctx context.Context, soc power.SoC) error { return db.SetJSON(ctx, "soc", soc) },
		Seen: func(ctx context.Context) bool {
			var seen bool
			ok, err := db.GetJSON(ctx, "battery_monitor_seen", &seen)
			return ok && err == nil && seen
		},
		MarkSeen: func(ctx context.Context) error { return db.SetJSON(ctx, "battery_monitor_seen", true) },
		Record: func(ctx context.Context, m power.Minute) error {
			return db.AddPowerMinute(ctx, store.PowerMinute{At: m.At, Volts: m.Volts, Amps: m.Amps, SoC: m.SoC, Temp: m.Temp})
		},
		OnPolicy: r.SetBattery,
		OnChange: srv.Notify,
		PowerOff: powerOff,
	}
	srv.Power = psvc
	go psvc.Run(ctx)

	// Audio outputs (§12).
	if err := os.WriteFile(filepath.Join(*outDir, "test-sound.wav"), outputs.TestSound(), 0o640); err != nil {
		log.Warn("writing test sound", "err", err)
	}
	var bt *bluetooth.Client
	if *useBT {
		if bt, err = bluetooth.New(); err != nil {
			log.Info("no Bluetooth", "err", err)
			bt = nil
		} else {
			defer bt.Close()
			// Bluetooth stays off unless a speaker is paired (§9.6).
			if sp, err := bt.Speakers(ctx); err == nil && len(sp) > 0 {
				if err := bt.Enable(ctx); err != nil {
					log.Warn("turning Bluetooth on", "err", err)
				}
			}
		}
	}
	omgr := &outputs.Manager{
		Path:      filepath.Join(*outDir, "outputs.conf"),
		ReadCards: func() (string, error) { b, err := os.ReadFile("/proc/asound/cards"); return string(b), err },
		RestartMPD: func(ctx context.Context) error {
			return exec.CommandContext(ctx, "systemctl", "restart", "mpd.service").Run()
		},
		Busy: func(ctx context.Context) bool { p, err := client.Playing(ctx); return err != nil || p },
		LoadDefault: func(ctx context.Context) string {
			var id string
			db.GetJSON(ctx, "default_output", &id)
			return id
		},
		SaveDefault: func(ctx context.Context, id string) error { return db.SetJSON(ctx, "default_output", id) },
		OnChange:    srv.Notify,
		Log:         log,
	}
	if bt != nil {
		omgr.BT = bt
		srv.BT = bt
	}
	r.ResolveOutput = omgr.Resolve
	srv.Outputs = omgr
	srv.TestSoundURI = "file://" + filepath.Join(*outDir, "test-sound.wav")
	readDAC := func() string {
		b, _ := os.ReadFile("/boot/firmware/config.txt")
		return outputs.CurrentOverlay(string(b))
	}
	srv.DAC = &api.DAC{Current: readDAC, Booted: readDAC(),
		Set: func(ctx context.Context, overlay string) error {
			// Root helper unit, allowed for musicbox by polkit.
			out, err := exec.CommandContext(ctx, "systemctl", "start", "musicbox-dac@"+overlay+".service").CombinedOutput()
			if err != nil {
				return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
			}
			return nil
		}}
	srv.Reboot = func() error { return exec.Command("systemctl", "reboot").Run() }
	srv.PowerOff = powerOff
	srv.ReadOnly = &api.ReadOnly{Now: system.ReadOnlyNow, Next: system.ReadOnlyNext, DataSeparate: system.DataSeparate,
		Set: func(ctx context.Context, on bool) error {
			unit := "musicbox-overlay@off.service"
			if on {
				unit = "musicbox-overlay@on.service"
			}
			// Root helper unit, allowed for musicbox by polkit.
			out, err := exec.CommandContext(ctx, "systemctl", "start", unit).CombinedOutput()
			if err != nil {
				return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
			}
			return nil
		}}
	go omgr.Run(ctx)

	// Optional PIN (§8.3). A marker from musicbox-helper reset-pin (a file
	// on the boot partition, or a button hold) turns it off.
	srv.Auth = &auth.Auth{DB: db}
	go watchPINReset(ctx, srv, log)

	// Physical controls (§7.7) and the amp fault line (§9.2).
	var playing atomic.Bool // MPD's real state, for the LED
	srv.OnPlayer = func() {
		p, err := client.Playing(context.Background())
		playing.Store(err == nil && p)
	}
	var led *panel.LED
	if *ledLine >= 0 {
		if l, err := panel.OpenOutput(*ampChip, *ledLine, "musicboxd-led"); err != nil {
			log.Warn("status LED", "err", err)
		} else {
			defer l.Close()
			led = &panel.LED{Set: l.Set, Mode: func() panel.Mode {
				switch {
				case netMgr != nil && netMgr.Status().Mode == netwatch.ModeHotspot:
					return panel.Hotspot
				case playing.Load():
					return panel.Playing
				}
				return panel.Idle
			}}
			go led.Run(ctx)
		}
	}
	if *buttonLine >= 0 {
		btn := &panel.Button{Log: log,
			Toggle: func() { buttonToggle(ctx, r, client, omgr, log) },
			Recover: func() {
				if err := srv.Auth.Reset(context.Background()); err != nil {
					log.Error("button: PIN reset", "err", err)
				}
				if netMgr != nil {
					netMgr.StartHotspot()
				}
				if led != nil {
					led.Ack(time.Now())
				}
				srv.Notify()
			}}
		if l, err := panel.OpenButton(*ampChip, *buttonLine, func(pressed bool) { btn.Edge(pressed, time.Now()) }); err != nil {
			log.Warn("button", "err", err)
		} else {
			defer l.Close()
		}
	}
	if *faultLine >= 0 {
		if l, err := panel.OpenInputPullUp(*ampChip, *faultLine, "musicboxd-faultz"); err != nil {
			log.Warn("amp FAULTZ", "err", err)
		} else {
			defer l.Close()
			var fault atomic.Bool
			srv.AmpFault = fault.Load
			go func() {
				t := time.NewTicker(2 * time.Second)
				defer t.Stop()
				for {
					if high, err := l.High(); err == nil && fault.Swap(!high) != !high {
						if !high {
							log.Error("amplifier fault (FAULTZ low): over-temperature, over-current or short")
						} else {
							log.Info("amplifier fault cleared")
						}
						srv.Notify()
					}
					select {
					case <-ctx.Done():
						return
					case <-t.C:
					}
				}
			}()
		}
	}

	// MPD events: wake the scheduler, update the LED, notify the UI.
	// Started after all the wiring above, which the callback reads.
	go client.Watch(ctx, log, func(sub string) {
		if sub == "" || sub == "player" {
			r.Wake()
			if srv.OnPlayer != nil {
				srv.OnPlayer()
			}
		}
		srv.Notify()
	}, "player", "mixer", "options", "stored_playlist", "database")

	var h http.Handler = srv.Handler()
	if *webDir != "" {
		h = web.Handler(*webDir, h)
	}
	if err := serve(ctx, *listen, h, log); err != nil {
		log.Error("web listener", "addr", *listen, "err", err)
		os.Exit(1)
	}

	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	go func() {
		for range hup {
			cfg, err := db.Config(context.Background())
			if err != nil {
				log.Error("reload failed; keeping previous schedules", "err", err)
				continue
			}
			log.Info("reloaded schedules", "count", len(cfg.Schedules))
			r.SetConfig(cfg)
			srv.Notify()
		}
	}()

	err = r.Run(ctx)
	if err != nil && ctx.Err() == nil {
		log.Error("scheduler stopped", "err", err)
	}
	// The deferred cleanup switches the amp off; MPD is left as it is.
	log.Info("shutting down")
}

// powerOff turns the Pi off cleanly. Allowed for the musicbox user by
// polkit (login1.power-off).
func powerOff() error { return exec.Command("systemctl", "poweroff").Run() }

// importOnce brings a Phase 1 JSON schedule file into an empty database.
// A missing file is fine.
func importOnce(db *store.Store, path string, log *slog.Logger) error {
	ctx := context.Background()
	empty, err := db.Empty(ctx)
	if err != nil || !empty || path == "" {
		return err
	}
	f, err := scheduler.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := db.Import(ctx, f); err != nil {
		return err
	}
	log.Info("imported schedule file", "path", path, "schedules", len(f.Schedules))
	return nil
}

// serve starts the UI and API on addr (host:port, or "unix:/path" for
// testing) and stops it when ctx is cancelled. Binding port 80 needs
// CAP_NET_BIND_SERVICE, which the unit grants.
func serve(ctx context.Context, addr string, h http.Handler, log *slog.Logger) error {
	network := "tcp"
	if p, ok := strings.CutPrefix(addr, "unix:"); ok {
		network, addr = "unix", p
		if err := os.Remove(addr); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	ln, err := net.Listen(network, addr)
	if err != nil {
		return err
	}
	if network == "unix" {
		if err := os.Chmod(addr, 0o660); err != nil {
			ln.Close()
			return err
		}
	}
	// No read or write timeout: uploads over weak Wi-Fi are slow, and
	// /api/events is a stream that stays open.
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if srv.Shutdown(sctx) != nil {
			srv.Close() // SSE streams don't end on their own
		}
	}()
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("API server", "err", err)
		}
	}()
	log.Info("listening", "network", network, "addr", addr)
	return nil
}

// pinResetMarker is left by musicbox-helper reset-pin.
const pinResetMarker = "/data/musicbox/reset-pin"

// watchPINReset turns the PIN off when the reset marker appears.
func watchPINReset(ctx context.Context, srv *api.Server, log *slog.Logger) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		if _, err := os.Stat(pinResetMarker); err == nil {
			if err := srv.Auth.Reset(ctx); err != nil {
				log.Error("resetting PIN", "err", err)
			} else {
				os.Remove(pinResetMarker)
				log.Warn("PIN turned off by the reset file on the boot partition")
				srv.Notify()
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// buttonToggle is a short button press (§7.7): stop if playing; resume
// the schedule if a show was stopped by hand inside its window; otherwise
// play the next show's playlist (or the first playlist) on the default
// output.
func buttonToggle(ctx context.Context, r *scheduler.Reconciler, client *mpd.Client, omgr *outputs.Manager, log *slog.Logger) {
	if p, err := client.Playing(ctx); err == nil && p {
		log.Info("button: stop")
		r.Stop()
		return
	}
	cfg := r.Config()
	if o := r.Override(); o != nil && !o.Playing {
		if st := scheduler.Evaluate(scheduler.Input{Now: time.Now(), Schedules: cfg.Schedules, Location: cfg.Location}); st.Playing {
			log.Info("button: resume schedule")
			r.Resume()
			return
		}
	}
	playlist := ""
	now := time.Now().In(cfg.Location.TZ)
	for _, d := range scheduler.Preview(cfg.Schedules, cfg.Location, scheduler.DateOf(now), 8) {
		for _, w := range d.Windows {
			if w.Stop.After(now) && playlist == "" {
				if sc := scheduler.ScheduleByID(cfg.Schedules, w.ScheduleID); sc != nil {
					playlist = sc.Playlist
				}
			}
		}
	}
	if playlist == "" {
		if pls, err := client.Playlists(ctx); err == nil && len(pls) > 0 {
			playlist = pls[0].Name
		}
	}
	if playlist == "" {
		log.Warn("button: nothing to play (no playlists)")
		return
	}
	vol := 60
	if st, err := client.Status(ctx); err == nil && st.Volume > 0 {
		vol = st.Volume
	}
	log.Info("button: play", "playlist", playlist)
	r.Play(scheduler.PlayRequest{Playlist: playlist, Repeat: true, Volume: vol, Output: omgr.Default()})
}
