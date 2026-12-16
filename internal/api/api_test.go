package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"forgejo.familybrown.org/dan/pi-musicbox/internal/mpd"
	"forgejo.familybrown.org/dan/pi-musicbox/internal/scheduler"
	"forgejo.familybrown.org/dan/pi-musicbox/internal/store"
)

type fakeMusic struct {
	mu        sync.Mutex
	volume    int
	songs     []mpd.Song
	playlists map[string][]string
	updates   []string
	state     string // "" = stop
	nexts     int
}

func (f *fakeMusic) Status(context.Context) (mpd.Status, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	st := f.state
	if st == "" {
		st = "stop"
	}
	return mpd.Status{State: st, Volume: f.volume}, nil
}
func (f *fakeMusic) SetVolume(_ context.Context, v int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.volume = v
	return nil
}
func (f *fakeMusic) Next(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.state != "play" {
		return mpd.ErrNotPlaying
	}
	f.nexts++
	return nil
}
func (f *fakeMusic) Songs(context.Context) ([]mpd.Song, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.songs), nil
}
func (f *fakeMusic) UpdateWait(_ context.Context, p string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.updates = append(f.updates, p)
	return nil
}
func (f *fakeMusic) Playlists(context.Context) ([]mpd.Playlist, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []mpd.Playlist{}
	for n, s := range f.playlists {
		out = append(out, mpd.Playlist{Name: n, Songs: slices.Clone(s)})
	}
	slices.SortFunc(out, func(a, b mpd.Playlist) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}
func (f *fakeMusic) SavePlaylist(_ context.Context, name string, songs []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.playlists[name] = slices.Clone(songs)
	return nil
}
func (f *fakeMusic) RenamePlaylist(_ context.Context, from, to string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.playlists[to] = f.playlists[from]
	delete(f.playlists, from)
	return nil
}
func (f *fakeMusic) DeletePlaylist(_ context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.playlists[name]; !ok {
		return mpd.ErrNoPlaylist
	}
	delete(f.playlists, name)
	return nil
}
func (f *fakeMusic) RemoveFromPlaylists(_ context.Context, file string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for n, s := range f.playlists {
		if i := slices.Index(s, file); i >= 0 {
			f.playlists[n] = slices.DeleteFunc(s, func(x string) bool { return x == file })
			out = append(out, n)
		}
	}
	return out, nil
}

type fakeControl struct {
	mu      sync.Mutex
	cfg     scheduler.Config
	plays   []scheduler.PlayRequest
	stopped int
	resumed int
	onStop  func()
}

func (c *fakeControl) Play(r scheduler.PlayRequest) {
	c.mu.Lock()
	c.plays = append(c.plays, r)
	c.mu.Unlock()
}
func (c *fakeControl) Stop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stopped++
	if c.onStop != nil {
		c.onStop()
	}
}
func (c *fakeControl) Resume() { c.mu.Lock(); c.resumed++; c.mu.Unlock() }
func (c *fakeControl) State() scheduler.State {
	return scheduler.State{Reason: scheduler.ReasonIdle}
}
func (c *fakeControl) Override() *scheduler.Override { return nil }
func (c *fakeControl) Config() scheduler.Config {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg
}
func (c *fakeControl) SetConfig(cfg scheduler.Config) { c.mu.Lock(); c.cfg = cfg; c.mu.Unlock() }

type env struct {
	t    *testing.T
	srv  *Server
	ts   *httptest.Server
	mus  *fakeMusic
	ctl  *fakeControl
	dir  string
	tz   *time.Location
	now  time.Time
	db   *store.Store
	http *http.Client
}

func newEnv(t *testing.T) *env {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	tz, _ := time.LoadLocation("America/New_York")
	ctx := context.Background()
	if err := db.SaveSettings(ctx, scheduler.Settings{
		Location:   &scheduler.LocationSettings{Lat: 40.7, Lon: -74, Timezone: "America/New_York"},
		QuietHours: &scheduler.QuietHours{From: scheduler.ClockTime{Hour: 22}, To: scheduler.ClockTime{Hour: 7}},
	}); err != nil {
		t.Fatal(err)
	}
	cfg, _ := db.Config(ctx)
	e := &env{
		t:   t,
		mus: &fakeMusic{volume: 55, playlists: map[string][]string{"Mix": {"a.mp3", "b.mp3"}}},
		ctl: &fakeControl{cfg: cfg},
		dir: t.TempDir(),
		tz:  tz,
		now: time.Date(2026, 12, 1, 12, 0, 0, 0, tz),
		db:  db,
	}
	e.srv = &Server{Music: e.mus, Control: e.ctl, DB: db, MusicDir: e.dir,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return e.now }}
	e.ts = httptest.NewServer(e.srv.Handler())
	t.Cleanup(e.ts.Close)
	e.http = e.ts.Client()
	return e
}

// do sends a JSON request and decodes the JSON reply into out (if non-nil).
func (e *env) do(method, path string, body any, out any) int {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, e.ts.URL+path, rd)
	res, err := e.http.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	if out != nil {
		if err := json.NewDecoder(res.Body).Decode(out); err != nil {
			e.t.Fatalf("%s %s: decoding: %v", method, path, err)
		}
	}
	return res.StatusCode
}

func evening(name string, h int) map[string]any {
	return map[string]any{
		"name": name, "enabled": true, "playlist": "Mix", "volume": 70,
		"start": map[string]any{"kind": "time", "at": time.Date(0, 1, 1, h, 0, 0, 0, time.UTC).Format("15:04")},
		"stop":  map[string]any{"kind": "duration", "value": "2h"},
	}
}

func TestScheduleCRUDReloadsScheduler(t *testing.T) {
	e := newEnv(t)
	var created scheduler.Schedule
	if code := e.do("POST", "/api/schedules", evening("Evening", 17), &created); code != 201 || created.ID == 0 {
		t.Fatalf("create: %d %+v", code, created)
	}
	if n := len(e.ctl.Config().Schedules); n != 1 {
		t.Fatalf("scheduler has %d schedules after create", n)
	}
	upd := evening("Later", 18)
	if code := e.do("PUT", "/api/schedules/"+itoa(created.ID), upd, nil); code != 200 {
		t.Fatalf("update: %d", code)
	}
	if e.ctl.Config().Schedules[0].Name != "Later" {
		t.Error("scheduler not reloaded after update")
	}
	var errBody map[string]string
	bad := evening("Bad", 17)
	bad["playlist"] = ""
	if code := e.do("POST", "/api/schedules", bad, &errBody); code != 400 || errBody["error"] == "" {
		t.Errorf("invalid schedule: %d %v", code, errBody)
	}
	if code := e.do("POST", "/api/schedules", map[string]any{"nonsense": 1}, nil); code != 400 {
		t.Errorf("unknown field: %d", code)
	}
	if code := e.do("DELETE", "/api/schedules/"+itoa(created.ID), nil, nil); code != 204 {
		t.Errorf("delete: %d", code)
	}
	if code := e.do("DELETE", "/api/schedules/"+itoa(created.ID), nil, nil); code != 404 {
		t.Errorf("delete again: %d", code)
	}
	if len(e.ctl.Config().Schedules) != 0 {
		t.Error("scheduler not reloaded after delete")
	}
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

func TestPreviewFlagsOverlapsAndQuietHours(t *testing.T) {
	e := newEnv(t)
	e.do("POST", "/api/schedules", evening("A", 17), nil)
	e.do("POST", "/api/schedules", evening("B", 18), nil) // overlaps A
	e.do("POST", "/api/schedules", evening("Late", 21), nil)
	var days []previewDay
	if code := e.do("GET", "/api/schedules/preview?days=2", nil, &days); code != 200 || len(days) != 2 {
		t.Fatalf("preview: %d %+v", code, days)
	}
	ws := days[0].Windows
	if len(ws) != 3 || !ws[0].Overlaps || !ws[1].Overlaps || ws[2].Overlaps {
		t.Errorf("overlaps: %+v", ws)
	}
	if ws[0].QuietHours || !ws[2].QuietHours || ws[2].Name != "Late" || ws[2].Playlist != "Mix" {
		t.Errorf("quiet hours: %+v", ws)
	}
	if code := e.do("GET", "/api/schedules/preview?days=99", nil, nil); code != 400 {
		t.Errorf("days=99: %d", code)
	}
}

func TestStatusShowsNextShow(t *testing.T) {
	e := newEnv(t)
	e.do("POST", "/api/schedules", evening("Evening", 17), nil)
	var st statusJSON
	if code := e.do("GET", "/api/status", nil, &st); code != 200 {
		t.Fatal(code)
	}
	if st.NextShow == nil || st.NextShow.Name != "Evening" || st.NextShow.Start.In(e.tz).Hour() != 17 {
		t.Errorf("next show: %+v", st.NextShow)
	}
	if !st.LocationSet || st.Timezone != "America/New_York" || st.Player == nil || st.Player.Volume != 55 {
		t.Errorf("status: %+v", st)
	}
}

func TestPlay(t *testing.T) {
	e := newEnv(t)
	if code := e.do("POST", "/api/play", map[string]any{"playlist": "Nope"}, nil); code != 400 {
		t.Errorf("missing playlist: %d", code)
	}
	if code := e.do("POST", "/api/play", map[string]any{"playlist": "Mix", "shuffle": true}, nil); code != 204 {
		t.Fatalf("play: %d", code)
	}
	if p := e.ctl.plays[0]; p.Playlist != "Mix" || !p.Shuffle || !p.Repeat || p.Volume != 55 {
		t.Errorf("play request %+v (volume should default to current)", p)
	}
	e.do("POST", "/api/stop", nil, nil)
	e.do("POST", "/api/resume", nil, nil)
	if e.ctl.stopped != 1 || e.ctl.resumed != 1 {
		t.Error("stop/resume not passed on")
	}
}

func TestNext(t *testing.T) {
	e := newEnv(t)
	if code := e.do("POST", "/api/next", nil, nil); code != 409 {
		t.Errorf("stopped: %d", code)
	}
	e.mus.mu.Lock()
	e.mus.state = "play"
	e.mus.mu.Unlock()
	if code := e.do("POST", "/api/next", nil, nil); code != 204 || e.mus.nexts != 1 {
		t.Errorf("playing: %d, %d skips", code, e.mus.nexts)
	}
}

func TestVolumeCappedByMaxVolume(t *testing.T) {
	e := newEnv(t)
	cfg := e.ctl.Config()
	cfg.MaxVolume = 60
	e.ctl.SetConfig(cfg)
	var out map[string]int
	e.do("POST", "/api/volume", map[string]int{"level": 90}, &out)
	if out["level"] != 60 || e.mus.volume != 60 {
		t.Errorf("volume %v / %d, want capped to 60", out, e.mus.volume)
	}
	if code := e.do("POST", "/api/volume", map[string]int{"level": 101}, nil); code != 400 {
		t.Errorf("out of range: %d", code)
	}
}

func upload(t *testing.T, e *env, name string, data []byte) (int, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", name)
	fw.Write(data)
	mw.Close()
	res, err := e.http.Post(e.ts.URL+"/api/library", mw.FormDataContentType(), &buf)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

func TestUploadAndDelete(t *testing.T) {
	e := newEnv(t)
	code, out := upload(t, e, `C:\Users\me\Jingle Bells.mp3`, []byte("ID3fake"))
	if code != 201 || out["file"] != "Jingle Bells.mp3" {
		t.Fatalf("upload: %d %v", code, out)
	}
	if b, _ := os.ReadFile(filepath.Join(e.dir, "Jingle Bells.mp3")); string(b) != "ID3fake" {
		t.Error("file not stored")
	}
	if code, out = upload(t, e, "Jingle Bells.mp3", []byte("x")); out["file"] != "Jingle Bells (2).mp3" {
		t.Errorf("collision: %d %v", code, out)
	}
	if code, _ = upload(t, e, "notes.txt", []byte("x")); code != 400 {
		t.Errorf("text file accepted: %d", code)
	}
	if code, _ = upload(t, e, ".hidden.mp3", []byte("x")); code != 400 {
		t.Errorf("dotfile accepted: %d", code)
	}
	if len(e.mus.updates) != 2 {
		t.Errorf("MPD updates: %v", e.mus.updates)
	}
	if left, _ := filepath.Glob(filepath.Join(e.dir, ".upload-*")); len(left) != 0 {
		t.Errorf("temp files left: %v", left)
	}

	e.mus.playlists["Mix"] = append(e.mus.playlists["Mix"], "Jingle Bells.mp3")
	var del map[string][]string
	if code := e.do("DELETE", "/api/library/Jingle%20Bells.mp3", nil, &del); code != 200 {
		t.Fatalf("delete: %d", code)
	}
	if !slices.Equal(del["removed_from_playlists"], []string{"Mix"}) {
		t.Errorf("affected playlists: %v", del)
	}
	if _, err := os.Stat(filepath.Join(e.dir, "Jingle Bells.mp3")); !os.IsNotExist(err) {
		t.Error("file not deleted")
	}
	if code := e.do("DELETE", "/api/library/Jingle%20Bells.mp3", nil, nil); code != 404 {
		t.Errorf("delete missing: %d", code)
	}
}

func TestLibPathRejectsEscapes(t *testing.T) {
	for _, p := range []string{"../etc/passwd", "a/../../b", "/abs.mp3", "a//b.mp3", ".hidden", "dir/.x", ""} {
		if _, err := libPath(p); err == nil {
			t.Errorf("libPath(%q) accepted", p)
		}
	}
	for _, p := range []string{"song.mp3", "test/tone1.wav"} {
		if _, err := libPath(p); err != nil {
			t.Errorf("libPath(%q): %v", p, err)
		}
	}
}

func TestPlaylistRenameFollowsSchedulesAndDeleteIsGuarded(t *testing.T) {
	e := newEnv(t)
	e.do("POST", "/api/schedules", evening("Evening", 17), nil)
	if code := e.do("POST", "/api/playlists", map[string]any{"name": "Mix", "songs": []string{"a.mp3"}}, nil); code != 409 {
		t.Errorf("duplicate create: %d", code)
	}
	if code := e.do("POST", "/api/playlists", map[string]any{"name": "Empty", "songs": []string{}}, nil); code != 400 {
		t.Errorf("empty create: %d", code)
	}
	var pl mpd.Playlist
	if code := e.do("PUT", "/api/playlists/Mix", map[string]any{"name": "Holiday Mix"}, &pl); code != 200 || pl.Name != "Holiday Mix" || len(pl.Songs) != 2 {
		t.Fatalf("rename: %d %+v", code, pl)
	}
	if got := e.ctl.Config().Schedules[0].Playlist; got != "Holiday Mix" {
		t.Errorf("schedule playlist %q after rename", got)
	}
	var conflict map[string]any
	if code := e.do("DELETE", "/api/playlists/Holiday%20Mix", nil, &conflict); code != 409 {
		t.Errorf("delete in use: %d %v", code, conflict)
	}
	e.do("POST", "/api/playlists", map[string]any{"name": "Spare", "songs": []string{"a.mp3"}}, nil)
	if code := e.do("DELETE", "/api/playlists/Spare", nil, nil); code != 204 {
		t.Errorf("delete unused: %d", code)
	}
}

func TestSystemSettings(t *testing.T) {
	e := newEnv(t)
	var sys systemJSON
	body := map[string]any{"location": map[string]any{"lat": 51.5, "lon": -0.1, "timezone": "Europe/London"}, "max_volume": 80}
	if code := e.do("PUT", "/api/system", body, &sys); code != 200 || sys.Timezone != "Europe/London" {
		t.Fatalf("update: %d %+v", code, sys)
	}
	if e.ctl.Config().MaxVolume != 80 {
		t.Error("scheduler not reloaded")
	}
	body["location"] = map[string]any{"lat": 99, "lon": 0, "timezone": "UTC"}
	if code := e.do("PUT", "/api/system", body, nil); code != 400 {
		t.Errorf("bad latitude: %d", code)
	}
}

func TestEventsStream(t *testing.T) {
	e := newEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", e.ts.URL+"/api/events", nil)
	res, err := e.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if ct := res.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type %q", ct)
	}
	sc := bufio.NewScanner(res.Body)
	next := func() statusJSON {
		t.Helper()
		for sc.Scan() {
			if d, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
				var st statusJSON
				if err := json.Unmarshal([]byte(d), &st); err != nil {
					t.Fatal(err)
				}
				return st
			}
		}
		t.Fatal("stream ended")
		return statusJSON{}
	}
	next() // on connect
	e.srv.Notify()
	if st := next(); st.Timezone == "" {
		t.Errorf("event %+v", st)
	}
}

func TestPreviewDraft(t *testing.T) {
	e := newEnv(t)
	draft := evening("Draft", 17)
	draft["enabled"] = false
	var days []previewDay
	if code := e.do("POST", "/api/schedules/preview", map[string]any{"schedule": draft, "days": 3}, &days); code != 200 || len(days) != 3 {
		t.Fatalf("draft preview: %d %+v", code, days)
	}
	if w := days[0].Windows; len(w) != 1 || w[0].Name != "Draft" || w[0].Start.In(e.tz).Hour() != 17 {
		t.Errorf("windows %+v", w)
	}
	draft["stop"] = map[string]any{"kind": "duration"}
	if code := e.do("POST", "/api/schedules/preview", map[string]any{"schedule": draft}, nil); code != 400 {
		t.Errorf("invalid draft: %d", code)
	}
	if n := len(e.ctl.Config().Schedules); n != 0 {
		t.Errorf("draft leaked into scheduler: %d schedules", n)
	}
}

func TestCities(t *testing.T) {
	e := newEnv(t)
	var out struct {
		Results []struct {
			Label    string  `json:"label"`
			Lat      float64 `json:"lat"`
			Timezone string  `json:"timezone"`
		} `json:"results"`
		Attribution string `json:"attribution"`
	}
	if code := e.do("GET", "/api/system/cities?q=springfield,%20il", nil, &out); code != 200 || len(out.Results) != 1 ||
		out.Results[0].Label != "Springfield, IL, US" || out.Attribution == "" {
		t.Errorf("cities: %d %+v", code, out)
	}
}
