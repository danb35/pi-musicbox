package mpd

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"forgejo.familybrown.org/dan/pi-musicbox/internal/scheduler"
)

// fakeMPD speaks enough of the MPD protocol for the commands this package
// sends. It's a protocol-level check; behaviour against a real MPD is
// verified on the device.
type fakeMPD struct {
	mu        sync.Mutex
	state     string
	volume    int
	random    bool
	repeat    bool
	pos       int // current song in the queue
	queue     []string
	playlists map[string][]string
	vols      []int // every setvol, in order
	outputs   []fakeOutput
	changed   chan struct{} // closed and replaced on each player change
}

type fakeOutput struct {
	name    string
	enabled bool
}

func startFake(t *testing.T) (*fakeMPD, string) {
	t.Helper()
	// Unix socket paths are length-limited; t.TempDir() can be too long on macOS.
	dir, err := os.MkdirTemp("", "mpd")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	f := &fakeMPD{
		state: "stop", volume: 100, changed: make(chan struct{}),
		playlists: map[string][]string{"Holiday Mix": {"a.mp3", "b.mp3"}, "Empty": {}},
		outputs:   []fakeOutput{{"dac", true}, {"bt:AA:BB:CC:DD:EE:FF", false}},
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(c)
		}
	}()
	return f, sock
}

func (f *fakeMPD) notify() {
	close(f.changed)
	f.changed = make(chan struct{})
}

// args splits a command line, honouring MPD's double quotes and escapes.
func args(line string) []string {
	var out []string
	var cur strings.Builder
	inQ, esc, have := false, false, false
	for _, r := range line {
		switch {
		case esc:
			cur.WriteRune(r)
			esc = false
		case r == '\\' && inQ:
			esc = true
		case r == '"':
			inQ, have = !inQ, true
		case r == ' ' && !inQ:
			if have || cur.Len() > 0 {
				out = append(out, cur.String())
			}
			cur.Reset()
			have = false
		default:
			cur.WriteRune(r)
		}
	}
	if have || cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

func (f *fakeMPD) serve(c net.Conn) {
	defer c.Close()
	lines := make(chan string)
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(c)
		for sc.Scan() {
			lines <- sc.Text()
		}
	}()
	fmt.Fprint(c, "OK MPD 0.23.5\n")
	for line := range lines {
		a := args(line)
		if len(a) == 0 {
			continue
		}
		f.mu.Lock()
		reply := "OK\n"
		switch a[0] {
		case "close":
			f.mu.Unlock()
			return
		case "status":
			reply = fmt.Sprintf("volume: %d\nrandom: %d\nrepeat: %d\nstate: %s\n", f.volume, b2i(f.random), b2i(f.repeat), f.state)
			if f.state != "stop" && len(f.queue) > 0 {
				reply += fmt.Sprintf("song: %d\n", f.pos)
				if f.repeat || f.pos+1 < len(f.queue) {
					reply += fmt.Sprintf("nextsong: %d\n", (f.pos+1)%len(f.queue))
				}
			}
			reply += "OK\n"
		case "clear":
			f.queue, f.state = nil, "stop"
			f.notify()
		case "load":
			pl, ok := f.playlists[a[1]]
			if !ok {
				reply = "ACK [50@0] {load} No such playlist\n"
			} else {
				f.queue = append(f.queue, pl...)
			}
		case "listplaylistinfo", "listplaylist":
			pl, ok := f.playlists[a[1]]
			if !ok {
				reply = "ACK [50@0] {listplaylistinfo} No such playlist\n"
				break
			}
			reply = ""
			for _, s := range pl {
				reply += "file: " + s + "\n"
			}
			reply += "OK\n"
		case "playlistinfo":
			reply = ""
			for i, s := range f.queue {
				reply += fmt.Sprintf("file: %s\nPos: %d\nId: %d\n", s, i, i+1)
			}
			reply += "OK\n"
		case "add":
			f.queue = append(f.queue, a[1])
		case "outputs":
			reply = ""
			for i, o := range f.outputs {
				reply += fmt.Sprintf("outputid: %d\noutputname: %s\noutputenabled: %d\n", i, o.name, b2i(o.enabled))
			}
			reply += "OK\n"
		case "enableoutput", "disableoutput":
			i, _ := strconv.Atoi(a[1])
			f.outputs[i].enabled = a[0] == "enableoutput"
		case "random":
			f.random = a[1] == "1"
		case "repeat":
			f.repeat = a[1] == "1"
		case "next":
			if f.state == "play" {
				f.pos++
				if f.pos >= len(f.queue) {
					f.pos = 0
					if !f.repeat {
						f.state = "stop"
					}
				}
				f.notify()
			}
		case "single", "consume":
		case "setvol":
			f.volume, _ = strconv.Atoi(a[1])
			f.vols = append(f.vols, f.volume)
		case "play":
			if len(a) > 1 {
				if n, err := strconv.Atoi(a[1]); err == nil && n >= 0 {
					f.pos = n
				}
			}
			if len(f.queue) > 0 {
				f.state = "play"
				f.notify()
			}
		case "stop":
			f.state = "stop"
			f.notify()
		case "idle":
			ch := f.changed
			f.mu.Unlock()
			select {
			case <-ch:
				fmt.Fprint(c, "changed: player\nOK\n")
			case l, ok := <-lines:
				if !ok {
					return
				}
				if l == "noidle" {
					fmt.Fprint(c, "OK\n")
				}
			}
			continue
		default:
			reply = fmt.Sprintf("ACK [5@0] {%s} unknown command\n", a[0])
		}
		f.mu.Unlock()
		fmt.Fprint(c, reply)
	}
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (f *fakeMPD) snapshot() (state string, volume int, vols []int, random bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.state, f.volume, append([]int(nil), f.vols...), f.random
}

func TestPlayFadesInFromSilence(t *testing.T) {
	f, sock := startFake(t)
	c := New(sock)
	ctx := context.Background()
	err := c.Play(ctx, scheduler.PlayRequest{Playlist: "Holiday Mix", Shuffle: true, Volume: 80, FadeIn: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := c.Playing(ctx); !ok || err != nil {
		t.Fatalf("Playing = %v, %v", ok, err)
	}
	_, vol, vols, random := f.snapshot()
	if vol != 80 || vols[0] != 0 || len(vols) < 4 || !random {
		t.Errorf("volume %d, setvol sequence %v, random %v", vol, vols, random)
	}
	for i := 1; i < len(vols); i++ {
		if vols[i] < vols[i-1] {
			t.Errorf("fade-in not monotonic: %v", vols)
		}
	}
}

func TestPlayMissingPlaylist(t *testing.T) {
	_, sock := startFake(t)
	c := New(sock)
	err := c.Play(context.Background(), scheduler.PlayRequest{Playlist: "Nope", Volume: 50})
	if err == nil || !strings.Contains(err.Error(), "No such playlist") {
		t.Errorf("err = %v", err)
	}
	if ok, _ := c.Playing(context.Background()); ok {
		t.Error("playing after failed load")
	}
}

func TestPlayEmptyPlaylistDoesNotPlay(t *testing.T) {
	_, sock := startFake(t)
	c := New(sock)
	if err := c.Play(context.Background(), scheduler.PlayRequest{Playlist: "Empty", Volume: 50}); err != nil {
		t.Fatal(err)
	}
	if ok, _ := c.Playing(context.Background()); ok {
		t.Error("playing an empty playlist")
	}
}

func TestStopFadesOutAndRestoresVolume(t *testing.T) {
	f, sock := startFake(t)
	c := New(sock)
	ctx := context.Background()
	if err := c.Play(ctx, scheduler.PlayRequest{Playlist: "Holiday Mix", Volume: 80}); err != nil {
		t.Fatal(err)
	}
	if err := c.Stop(ctx, 600*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	state, vol, vols, _ := f.snapshot()
	if state != "stop" || vol != 80 {
		t.Errorf("state %s volume %d", state, vol)
	}
	// [80 (play), ..fade.., 0, 80 (restore)]
	if n := len(vols); n < 4 || vols[n-2] != 0 || vols[n-1] != 80 {
		t.Errorf("setvol sequence %v", vols)
	}
}

func TestNext(t *testing.T) {
	f, sock := startFake(t)
	c := New(sock)
	ctx := context.Background()
	if err := c.Next(ctx); !errors.Is(err, ErrNotPlaying) {
		t.Fatalf("stopped: %v", err)
	}
	if err := c.Play(ctx, scheduler.PlayRequest{Playlist: "Holiday Mix", Volume: 50}); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.pos = 0
	n := len(f.queue)
	f.mu.Unlock()
	if n < 2 {
		t.Fatalf("need 2+ songs, have %d", n)
	}
	pos := func() (string, int) { f.mu.Lock(); defer f.mu.Unlock(); return f.state, f.pos }
	if err := c.Next(ctx); err != nil {
		t.Fatal(err)
	}
	if st, p := pos(); st != "play" || p != 1 {
		t.Errorf("after next: %s at %d", st, p)
	}
	// Last song, repeat off: back to the top, still playing.
	f.mu.Lock()
	f.pos = n - 1
	f.mu.Unlock()
	if err := c.Next(ctx); err != nil {
		t.Fatal(err)
	}
	if st, p := pos(); st != "play" || p != 0 {
		t.Errorf("past the end: %s at %d", st, p)
	}
}

func TestWatchReportsChanges(t *testing.T) {
	_, sock := startFake(t)
	c := New(sock)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events := make(chan struct{}, 10)
	go c.Watch(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)), func(string) { events <- struct{}{} }, "player")

	wait := func(what string) {
		t.Helper()
		select {
		case <-events:
		case <-time.After(2 * time.Second):
			t.Fatalf("no event: %s", what)
		}
	}
	wait("initial")
	time.Sleep(50 * time.Millisecond) // let the watcher enter idle
	if err := c.Play(ctx, scheduler.PlayRequest{Playlist: "Holiday Mix", Volume: 50}); err != nil {
		t.Fatal(err)
	}
	wait("after play")
}

// TestReconcilerEndToEnd runs the real reconcile loop and watcher against
// the fake server: a window that's open now starts playing, and a manual
// Stop stops it.
func TestReconcilerEndToEnd(t *testing.T) {
	f, sock := startFake(t)
	c := New(sock)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	now := time.Now()
	start := scheduler.ClockTime{Hour: now.Hour(), Minute: now.Minute()}
	cfg := scheduler.Config{
		Location: scheduler.Location{Lat: 40.7, Lon: -74, TZ: time.Local},
		Schedules: []scheduler.Schedule{{
			ID: 1, Name: "now", Enabled: true, Playlist: "Holiday Mix", Repeat: true, Volume: 60,
			Start: scheduler.Trigger{Kind: scheduler.KindTime, At: &start},
			Stop:  scheduler.Trigger{Kind: scheduler.KindDuration, Value: scheduler.Duration(time.Hour)},
		}},
	}
	r := scheduler.NewReconciler(c, cfg, log)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go c.Watch(ctx, log, func(string) { r.Wake() }, "player")
	go r.Run(ctx)

	waitState := func(want string) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if s, _, _, _ := f.snapshot(); s == want {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		s, _, _, _ := f.snapshot()
		t.Fatalf("state %s, want %s", s, want)
	}
	waitState("play")
	if _, vol, _, _ := f.snapshot(); vol != 60 {
		t.Errorf("volume %d", vol)
	}
	r.Stop()
	waitState("stop")
	if st := r.State(); st.Reason != scheduler.ReasonManual || st.Playing {
		t.Errorf("state %+v", st)
	}
}

func TestPlayingPlaylist(t *testing.T) {
	f, sock := startFake(t)
	c := New(sock)
	ctx := context.Background()
	check := func(name string, want bool) {
		t.Helper()
		got, err := c.PlayingPlaylist(ctx, name)
		if err != nil || got != want {
			t.Errorf("PlayingPlaylist(%q) = %v, %v; want %v", name, got, err, want)
		}
	}
	check("Holiday Mix", false) // stopped
	if err := c.Play(ctx, scheduler.PlayRequest{Playlist: "Holiday Mix", Volume: 50}); err != nil {
		t.Fatal(err)
	}
	check("Holiday Mix", true)
	f.mu.Lock()
	f.playlists["Other"] = []string{"a.mp3"}
	f.mu.Unlock()
	check("Other", false)
}

func TestFadeTo(t *testing.T) {
	f, sock := startFake(t)
	c := New(sock)
	ctx := context.Background()
	if err := c.SetVolume(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if err := c.FadeTo(ctx, 60, 600*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if v, err := c.Volume(ctx); v != 60 || err != nil {
		t.Errorf("volume %d, %v", v, err)
	}
	_, _, vols, _ := f.snapshot()
	if len(vols) < 3 {
		t.Errorf("no ramp: %v", vols)
	}
}

func TestPlayFilesOnChosenOutput(t *testing.T) {
	f, sock := startFake(t)
	c := New(sock)
	err := c.Play(context.Background(), scheduler.PlayRequest{
		Files: []string{"file:///data/musicbox-mpd/test-sound.wav"}, Volume: 50, Output: "bt:AA:BB:CC:DD:EE:FF",
	})
	if err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.queue) != 1 || f.queue[0] != "file:///data/musicbox-mpd/test-sound.wav" || f.state != "play" {
		t.Errorf("queue %v state %s", f.queue, f.state)
	}
	if f.outputs[0].enabled || !f.outputs[1].enabled {
		t.Errorf("outputs %+v", f.outputs)
	}
}

func TestPlayUnknownOutputStillPlays(t *testing.T) {
	f, sock := startFake(t)
	c := New(sock)
	err := c.Play(context.Background(), scheduler.PlayRequest{Playlist: "Holiday Mix", Volume: 50, Output: "usb:Gone"})
	if err == nil || !strings.Contains(err.Error(), "isn't configured") {
		t.Errorf("err %v", err)
	}
	if s, _, _, _ := f.snapshot(); s != "play" {
		t.Error("didn't play")
	}
}
