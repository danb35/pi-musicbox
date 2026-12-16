// Package api is musicboxd's HTTP API (DESIGN.md §5.4), served on a unix
// socket behind Caddy. JSON in and out; errors are {"error": "..."} with a
// 4xx/5xx status. Live updates go out as server-sent events on
// /api/events.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"forgejo.familybrown.org/dan/pi-musicbox/internal/auth"
	"forgejo.familybrown.org/dan/pi-musicbox/internal/geo"
	"forgejo.familybrown.org/dan/pi-musicbox/internal/mpd"
	"forgejo.familybrown.org/dan/pi-musicbox/internal/scheduler"
	"forgejo.familybrown.org/dan/pi-musicbox/internal/store"
)

// Music is the MPD side of the API (*mpd.Client).
type Music interface {
	Status(ctx context.Context) (mpd.Status, error)
	SetVolume(ctx context.Context, v int) error
	Next(ctx context.Context) error
	Songs(ctx context.Context) ([]mpd.Song, error)
	UpdateWait(ctx context.Context, path string) error
	Playlists(ctx context.Context) ([]mpd.Playlist, error)
	SavePlaylist(ctx context.Context, name string, songs []string) error
	RenamePlaylist(ctx context.Context, from, to string) error
	DeletePlaylist(ctx context.Context, name string) error
	RemoveFromPlaylists(ctx context.Context, file string) ([]string, error)
}

// Control is the scheduler side of the API (*scheduler.Reconciler).
type Control interface {
	Play(scheduler.PlayRequest)
	Stop()
	Resume()
	State() scheduler.State
	Override() *scheduler.Override
	Config() scheduler.Config
	SetConfig(scheduler.Config)
}

// MaxUpload is the largest file accepted (§11).
const MaxUpload = 500 << 20

// Server serves the API.
type Server struct {
	Music    Music
	Control  Control
	DB       *store.Store
	MusicDir string // MPD's music_directory, where uploads go
	Log      *slog.Logger
	Now      func() time.Time // for tests; time.Now if nil

	// Net manages Wi-Fi; nil disables the Wi-Fi endpoints (development).
	Net Network
	// Hostname and SetHostname read and change the device name; nil
	// SetHostname disables renaming.
	Hostname    func() string
	SetHostname func(ctx context.Context, name string) error

	// Power is the battery monitor; nil disables the power endpoints.
	Power Power
	// AmpOn reports the amp switch state; nil if there's no switch.
	AmpOn func() bool

	// Outputs, BT and DAC manage where sound goes (§12); nil disables.
	Outputs      Outputs
	BT           Bluetooth
	DAC          *DAC
	TestSoundURI string // what MPD plays for "Play test sound"

	// Reboot and PowerOff restart the Pi and turn it off; nil disables
	// their endpoints.
	Reboot   func() error
	PowerOff func() error

	// Auth is the optional PIN (§8.3); nil disables it entirely.
	Auth *auth.Auth

	// ReadOnly is the read-only root switch (§11); nil if unavailable.
	ReadOnly *ReadOnly
	// AmpFault reports the amp's FAULTZ line (§9.2); nil if not wired.
	AmpFault func() bool
	// OnPlayer is called on every MPD player change (the LED follows it).
	OnPlayer func()

	bt btState

	goingDown atomic.Pointer[string] // "reboot" or "shutdown" once asked for

	broker broker
}

func (s *Server) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Handler returns the API's routes.
func (s *Server) Handler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /api/status", s.getStatus)
	m.HandleFunc("GET /api/events", s.events)
	m.HandleFunc("POST /api/play", s.play)
	m.HandleFunc("POST /api/stop", s.stop)
	m.HandleFunc("POST /api/resume", s.resume)
	m.HandleFunc("POST /api/next", s.next)
	m.HandleFunc("POST /api/volume", s.volume)

	m.HandleFunc("GET /api/library", s.library)
	m.HandleFunc("POST /api/library", s.upload)
	m.HandleFunc("DELETE /api/library/{path...}", s.deleteSong)

	m.HandleFunc("GET /api/playlists", s.playlists)
	m.HandleFunc("POST /api/playlists", s.createPlaylist)
	m.HandleFunc("PUT /api/playlists/{name}", s.updatePlaylist)
	m.HandleFunc("DELETE /api/playlists/{name}", s.deletePlaylist)

	m.HandleFunc("GET /api/schedules", s.schedules)
	m.HandleFunc("POST /api/schedules", s.createSchedule)
	m.HandleFunc("GET /api/schedules/preview", s.preview)
	m.HandleFunc("POST /api/schedules/preview", s.previewDraft)
	m.HandleFunc("GET /api/schedules/{id}", s.schedule)
	m.HandleFunc("PUT /api/schedules/{id}", s.updateSchedule)
	m.HandleFunc("DELETE /api/schedules/{id}", s.deleteSchedule)
	m.HandleFunc("POST /api/schedules/{id}/run", s.runSchedule)

	m.HandleFunc("GET /api/system", s.system)
	m.HandleFunc("PUT /api/system", s.updateSystem)
	m.HandleFunc("PUT /api/system/hostname", s.setHostname)
	m.HandleFunc("GET /api/system/cities", s.cities)
	m.HandleFunc("PUT /api/system/readonly", s.setReadOnly)

	m.HandleFunc("GET /api/power", s.powerStatus)
	m.HandleFunc("GET /api/power/settings", s.powerSettings)
	m.HandleFunc("PUT /api/power/settings", s.updatePowerSettings)
	m.HandleFunc("GET /api/power/history", s.powerHistory)

	m.HandleFunc("GET /api/auth", s.authStatus)
	m.HandleFunc("POST /api/auth/login", s.login)
	m.HandleFunc("POST /api/auth/logout", s.logout)
	m.HandleFunc("PUT /api/auth/pin", s.setPIN)

	m.HandleFunc("GET /api/outputs", s.outputsList)
	m.HandleFunc("PUT /api/outputs/default", s.setDefaultOutput)
	m.HandleFunc("POST /api/outputs/test", s.testOutput)
	m.HandleFunc("PUT /api/outputs/dac", s.setDAC)
	m.HandleFunc("POST /api/system/reboot", s.reboot)
	m.HandleFunc("POST /api/system/shutdown", s.shutdown)
	m.HandleFunc("GET /api/bluetooth", s.btList)
	m.HandleFunc("POST /api/bluetooth/scan", s.btScan)
	m.HandleFunc("POST /api/bluetooth/{mac}/pair", s.btPair)
	m.HandleFunc("POST /api/bluetooth/{mac}/connect", s.btConnect)
	m.HandleFunc("DELETE /api/bluetooth/{mac}", s.btRemove)

	m.HandleFunc("GET /api/wifi", s.wifi)
	m.HandleFunc("GET /api/wifi/scan", s.wifiScan)
	m.HandleFunc("POST /api/wifi/connect", s.wifiConnect)
	m.HandleFunc("DELETE /api/wifi/known/{name}", s.wifiForget)
	m.HandleFunc("PUT /api/wifi/hotspot", s.wifiHotspot)
	m.HandleFunc("POST /api/wifi/hotspot/start", s.wifiHotspotStart)

	m.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		httpError(w, http.StatusNotFound, "no such endpoint")
	})
	return s.guard(m)
}

// Notify tells SSE clients that something changed (player, schedules,
// library). Cheap and non-blocking; call it freely.
func (s *Server) Notify() { s.broker.publish() }

// reload pushes the database's config to the scheduler.
func (s *Server) reload(ctx context.Context) error {
	cfg, err := s.DB.Config(ctx)
	if err != nil {
		return err
	}
	s.Control.SetConfig(cfg)
	s.Notify()
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func httpError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// fail maps an error to a status: validation and not-found errors are the
// client's, anything else is logged as ours.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	var bad badRequest
	switch {
	case errors.As(err, &bad):
		httpError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, store.ErrNotFound), errors.Is(err, mpd.ErrNoPlaylist):
		httpError(w, http.StatusNotFound, err.Error())
	default:
		s.Log.Error("api", "method", r.Method, "path", r.URL.Path, "err", err)
		httpError(w, http.StatusInternalServerError, err.Error())
	}
}

// badRequest marks an error as the client's fault.
type badRequest struct{ error }

func (b badRequest) Unwrap() error { return b.error }

func bad(format string, args ...any) error { return badRequest{fmt.Errorf(format, args...)} }

// decode reads a JSON body into v, rejecting unknown fields.
func decode(r *http.Request, v any) error {
	d := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return badRequest{fmt.Errorf("invalid JSON: %w", err)}
	}
	return nil
}

func pathID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return 0, bad("invalid id %q", r.PathValue("id"))
	}
	return id, nil
}

// --- playback ---

type playBody struct {
	Playlist string `json:"playlist"`
	Shuffle  bool   `json:"shuffle"`
	Repeat   *bool  `json:"repeat"` // default true
	Volume   *int   `json:"volume"` // default: current volume
}

func (s *Server) play(w http.ResponseWriter, r *http.Request) {
	var b playBody
	if err := decode(r, &b); err != nil {
		s.fail(w, r, err)
		return
	}
	if b.Playlist == "" {
		s.fail(w, r, bad("playlist is required"))
		return
	}
	if err := s.requirePlaylist(r.Context(), b.Playlist); err != nil {
		s.fail(w, r, err)
		return
	}
	req := scheduler.PlayRequest{Playlist: b.Playlist, Shuffle: b.Shuffle, Repeat: true, Volume: 70}
	if b.Repeat != nil {
		req.Repeat = *b.Repeat
	}
	if b.Volume != nil {
		req.Volume = *b.Volume
	} else if st, err := s.Music.Status(r.Context()); err == nil && st.Volume > 0 {
		req.Volume = st.Volume
	}
	if s.Outputs != nil {
		req.Output = s.Outputs.Default()
	}
	if req.Volume < 0 || req.Volume > 100 {
		s.fail(w, r, bad("volume %d out of range 0–100", req.Volume))
		return
	}
	s.Control.Play(req)
	s.Notify()
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) requirePlaylist(ctx context.Context, name string) error {
	pls, err := s.Music.Playlists(ctx)
	if err != nil {
		return err
	}
	for _, p := range pls {
		if p.Name == name {
			return nil
		}
	}
	return bad("no playlist named %q", name)
}

func (s *Server) stop(w http.ResponseWriter, r *http.Request) {
	s.Control.Stop()
	s.Notify()
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) resume(w http.ResponseWriter, r *http.Request) {
	s.Control.Resume()
	s.Notify()
	w.WriteHeader(http.StatusNoContent)
}

// next skips to the next song of whatever is playing.
func (s *Server) next(w http.ResponseWriter, r *http.Request) {
	if err := s.Music.Next(r.Context()); errors.Is(err, mpd.ErrNotPlaying) {
		httpError(w, http.StatusConflict, "Nothing is playing.")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.Notify()
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) volume(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Level int `json:"level"`
	}
	if err := decode(r, &b); err != nil {
		s.fail(w, r, err)
		return
	}
	if b.Level < 0 || b.Level > 100 {
		s.fail(w, r, bad("level %d out of range 0–100", b.Level))
		return
	}
	if max := s.Control.Config().MaxVolume; max > 0 && b.Level > max {
		b.Level = max
	}
	if err := s.Music.SetVolume(r.Context(), b.Level); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"level": b.Level})
}

// --- system ---

type systemJSON struct {
	Settings scheduler.Settings `json:"settings"`
	Time     time.Time          `json:"time"`
	Timezone string             `json:"timezone"`
	Hostname string             `json:"hostname,omitempty"`
	ReadOnly *readOnlyJSON      `json:"read_only,omitempty"`
}

func (s *Server) hostname() string {
	if s.Hostname == nil {
		return ""
	}
	return s.Hostname()
}

func (s *Server) system(w http.ResponseWriter, r *http.Request) {
	set, err := s.DB.Settings(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	cfg := s.Control.Config()
	writeJSON(w, http.StatusOK, systemJSON{Settings: set, Time: s.now().In(cfg.Location.TZ), Timezone: cfg.Location.TZ.String(), Hostname: s.hostname(), ReadOnly: s.readOnlyState()})
}

func (s *Server) updateSystem(w http.ResponseWriter, r *http.Request) {
	var set scheduler.Settings
	if err := decode(r, &set); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := set.Validate(); err != nil {
		s.fail(w, r, badRequest{err})
		return
	}
	if err := s.DB.SaveSettings(r.Context(), set); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.reload(r.Context()); err != nil {
		s.fail(w, r, err)
		return
	}
	s.system(w, r)
}

// cities searches towns for the location setting (§6.5).
func (s *Server) cities(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	writeJSON(w, http.StatusOK, map[string]any{"results": geo.Search(q, 10), "attribution": geo.Attribution})
}
