// Package mpd drives MPD for the scheduler: load and play a stored
// playlist with a software fade, stop with a fade, and watch for player
// changes. It implements scheduler.Player.
package mpd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	gompd "github.com/fhs/gompd/v2/mpd"

	"forgejo.familybrown.org/dan/pi-musicbox/internal/scheduler"
)

// DefaultSocket is where Debian's MPD listens.
const DefaultSocket = "/run/mpd/socket"

// fadeStep is how often the volume changes during a fade.
const fadeStep = 200 * time.Millisecond

// Client is an MPD connection factory. Each operation dials a fresh
// connection: on a unix socket that's cheap, and it avoids MPD's idle
// connection timeout.
type Client struct {
	network, addr string
}

var _ scheduler.Player = (*Client)(nil)

// New returns a client for addr: a unix socket path (starting with "/") or
// host:port.
func New(addr string) *Client {
	if strings.HasPrefix(addr, "/") {
		return &Client{"unix", addr}
	}
	return &Client{"tcp", addr}
}

func (c *Client) with(f func(*gompd.Client) error) error {
	conn, err := gompd.Dial(c.network, c.addr)
	if err != nil {
		return err
	}
	defer conn.Close()
	return f(conn)
}

// Playing reports whether MPD's state is "play".
func (c *Client) Playing(ctx context.Context) (bool, error) {
	var playing bool
	err := c.with(func(conn *gompd.Client) error {
		st, err := conn.Status()
		playing = st["state"] == "play"
		return err
	})
	return playing, err
}

// Play replaces the queue with the stored playlist, sets the play modes,
// and starts playback, fading in from silence when req.FadeIn > 0.
func (c *Client) Play(ctx context.Context, req scheduler.PlayRequest) error {
	return c.with(func(conn *gompd.Client) error {
		load := func() error { return conn.PlaylistLoad(req.Playlist, -1, -1) }
		what := "load " + req.Playlist
		if len(req.Files) > 0 {
			what = "add " + strings.Join(req.Files, ", ")
			load = func() error {
				for _, f := range req.Files {
					if err := conn.Add(f); err != nil {
						return err
					}
				}
				return nil
			}
		}
		for _, step := range []struct {
			what string
			err  func() error
		}{
			{"clear", conn.Clear},
			{what, load},
			{"random", func() error { return conn.Random(req.Shuffle) }},
			{"repeat", func() error { return conn.Repeat(req.Repeat) }},
			{"single", func() error { return conn.Single(false) }},
			{"consume", func() error { return conn.Consume(false) }},
		} {
			if err := step.err(); err != nil {
				return fmt.Errorf("%s: %w", step.what, err)
			}
		}
		// Choosing the output or the volume can fail without stopping the
		// show (e.g. MPD hasn't been restarted with a new output yet).
		var volErr error
		if req.Output != "" {
			if err := selectOutput(conn, req.Output); err != nil {
				volErr = err
			}
		}
		start := req.Volume
		if req.FadeIn > 0 {
			start = 0
		}
		if err := conn.SetVolume(start); err != nil {
			volErr = errors.Join(volErr, fmt.Errorf("setvol: %w", err))
		}
		// With random on, MPD shuffles its play order when the mode is set,
		// so a plain "play" starts at a random song.
		if err := conn.Play(-1); err != nil {
			return fmt.Errorf("play: %w", err)
		}
		if req.FadeIn > 0 && volErr == nil {
			volErr = fade(ctx, conn, 0, req.Volume, req.FadeIn)
		}
		return volErr
	})
}

// selectOutput enables the MPD output named name and disables the others.
func selectOutput(conn *gompd.Client, name string) error {
	outs, err := conn.ListOutputs()
	if err != nil {
		return err
	}
	found := false
	for _, o := range outs {
		if o["outputname"] == name {
			found = true
		}
	}
	if !found {
		return fmt.Errorf("output %q isn't configured in MPD yet", name)
	}
	for _, o := range outs {
		id, err := strconv.Atoi(o["outputid"])
		if err != nil {
			continue
		}
		switch {
		case o["outputname"] == name && o["outputenabled"] != "1":
			err = conn.EnableOutput(id)
		case o["outputname"] != name && o["outputenabled"] == "1":
			err = conn.DisableOutput(id)
		}
		if err != nil {
			return fmt.Errorf("output %s: %w", o["outputname"], err)
		}
	}
	return nil
}

// Stop fades the volume to zero over fadeOut, stops, and restores the
// volume so the next client to play isn't silent.
func (c *Client) Stop(ctx context.Context, fadeOut time.Duration) error {
	return c.with(func(conn *gompd.Client) error {
		vol := -1
		if st, err := conn.Status(); err == nil {
			if v, err := strconv.Atoi(st["volume"]); err == nil {
				vol = v
			}
		}
		var fadeErr error
		if fadeOut > 0 && vol > 0 {
			fadeErr = fade(ctx, conn, vol, 0, fadeOut)
		}
		if err := conn.Stop(); err != nil {
			return fmt.Errorf("stop: %w", err)
		}
		if vol >= 0 {
			if err := conn.SetVolume(vol); err != nil {
				return fmt.Errorf("restore volume: %w", err)
			}
		}
		return fadeErr
	})
}

// PlayingPlaylist reports whether MPD is playing and its queue holds
// exactly the songs of the stored playlist name, in any order.
func (c *Client) PlayingPlaylist(ctx context.Context, name string) (bool, error) {
	var match bool
	err := c.with(func(conn *gompd.Client) error {
		st, err := conn.Status()
		if err != nil || st["state"] != "play" {
			return err
		}
		want, err := conn.PlaylistContents(name)
		if err != nil {
			return err
		}
		have, err := conn.PlaylistInfo(-1, -1)
		if err != nil {
			return err
		}
		match = len(want) > 0 && slices.Equal(files(want), files(have))
		return nil
	})
	return match, err
}

func files(songs []gompd.Attrs) []string {
	out := make([]string, len(songs))
	for i, s := range songs {
		out[i] = s["file"]
	}
	slices.Sort(out)
	return out
}

// ErrNotPlaying is returned by Next when nothing is playing.
var ErrNotPlaying = errors.New("nothing is playing")

// Next skips to the next song. On the last song of a queue that doesn't
// repeat, MPD's own "next" would stop, and the scheduler would take that
// as the show ending, so it starts again from the top instead.
func (c *Client) Next(ctx context.Context) error {
	return c.with(func(conn *gompd.Client) error {
		st, err := conn.Status()
		if err != nil {
			return err
		}
		if st["state"] != "play" {
			return ErrNotPlaying
		}
		if _, ok := st["nextsong"]; ok {
			return conn.Next()
		}
		return conn.Play(0)
	})
}

// Volume returns MPD's current volume (0–100).
func (c *Client) Volume(ctx context.Context) (int, error) {
	vol := -1
	err := c.with(func(conn *gompd.Client) error {
		st, err := conn.Status()
		if err != nil {
			return err
		}
		vol, err = strconv.Atoi(st["volume"])
		return err
	})
	return vol, err
}

// SetVolume sets MPD's volume.
func (c *Client) SetVolume(ctx context.Context, v int) error {
	return c.with(func(conn *gompd.Client) error { return conn.SetVolume(v) })
}

// FadeTo ramps the volume from where it is to v over d.
func (c *Client) FadeTo(ctx context.Context, v int, d time.Duration) error {
	return c.with(func(conn *gompd.Client) error {
		st, err := conn.Status()
		if err != nil {
			return err
		}
		from, err := strconv.Atoi(st["volume"])
		if err != nil {
			return err
		}
		return fade(ctx, conn, from, v, d)
	})
}

// fade ramps the volume linearly from→to over d. A cancelled ctx jumps
// straight to the target.
func fade(ctx context.Context, conn *gompd.Client, from, to int, d time.Duration) error {
	steps := int(d / fadeStep)
	t := time.NewTicker(fadeStep)
	defer t.Stop()
	for i := 1; i < steps; i++ {
		select {
		case <-ctx.Done():
			return conn.SetVolume(to)
		case <-t.C:
		}
		if err := conn.SetVolume(from + (to-from)*i/steps); err != nil {
			return fmt.Errorf("fade: %w", err)
		}
	}
	return conn.SetVolume(to)
}

// Watch calls onChange with the MPD subsystem name ("player", "mixer",
// "stored_playlist", "database", ...) whenever one of subsystems changes,
// and with "" after each (re)connect, since anything may have changed
// while disconnected. It reconnects with backoff if MPD goes away, and
// returns when ctx is cancelled.
func (c *Client) Watch(ctx context.Context, log *slog.Logger, onChange func(subsystem string), subsystems ...string) {
	backoff := time.Second
	for ctx.Err() == nil {
		w, err := gompd.NewWatcher(c.network, c.addr, "", subsystems...)
		if err == nil {
			backoff = time.Second
			onChange("")
			err = watch(ctx, w, onChange)
			w.Close()
		}
		if ctx.Err() != nil {
			return
		}
		log.Warn("mpd watcher disconnected", "err", err, "retry_in", backoff)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, 30*time.Second)
	}
}

func watch(ctx context.Context, w *gompd.Watcher, onChange func(string)) error {
	for {
		select {
		case <-ctx.Done():
			return nil
		case ev, ok := <-w.Event:
			if !ok {
				return errors.New("watcher closed")
			}
			onChange(ev)
		case err, ok := <-w.Error:
			if !ok {
				return errors.New("watcher closed")
			}
			return err
		}
	}
}
