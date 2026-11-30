package mpd

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	gompd "github.com/fhs/gompd/v2/mpd"
)

// Song is a file in MPD's database.
type Song struct {
	File     string  `json:"file"`
	Title    string  `json:"title,omitempty"`
	Artist   string  `json:"artist,omitempty"`
	Album    string  `json:"album,omitempty"`
	Duration float64 `json:"duration,omitempty"` // seconds
}

func songOf(a gompd.Attrs) Song {
	s := Song{File: a["file"], Title: a["Title"], Artist: a["Artist"], Album: a["Album"]}
	d := a["duration"]
	if d == "" {
		d = a["Time"]
	}
	s.Duration, _ = strconv.ParseFloat(d, 64)
	return s
}

// Songs returns every song in the library, sorted by file path.
func (c *Client) Songs(ctx context.Context) ([]Song, error) {
	var out []Song
	err := c.with(func(conn *gompd.Client) error {
		all, err := conn.ListAllInfo("")
		if err != nil {
			return err
		}
		for _, a := range all {
			if a["file"] != "" {
				out = append(out, songOf(a))
			}
		}
		return nil
	})
	slices.SortFunc(out, func(a, b Song) int { return strings.Compare(a.File, b.File) })
	return out, err
}

// UpdateWait rescans path (relative to the music directory; "" for all)
// and waits for MPD to finish, up to ctx's deadline or 60 s.
func (c *Client) UpdateWait(ctx context.Context, path string) error {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	return c.with(func(conn *gompd.Client) error {
		job, err := conn.Update(path)
		if err != nil {
			return err
		}
		for {
			st, err := conn.Status()
			if err != nil {
				return err
			}
			cur, _ := strconv.Atoi(st["updating_db"])
			if st["updating_db"] == "" || cur > job {
				return nil
			}
			select {
			case <-ctx.Done():
				return fmt.Errorf("waiting for database update: %w", ctx.Err())
			case <-time.After(100 * time.Millisecond):
			}
		}
	})
}

// Playlist is a stored playlist.
type Playlist struct {
	Name  string   `json:"name"`
	Songs []string `json:"songs"`
}

// Playlists returns every stored playlist with its songs, sorted by name.
func (c *Client) Playlists(ctx context.Context) ([]Playlist, error) {
	out := []Playlist{}
	err := c.with(func(conn *gompd.Client) error {
		lists, err := conn.ListPlaylists()
		if err != nil {
			return err
		}
		for _, l := range lists {
			songs, err := conn.PlaylistContents(l["playlist"])
			if err != nil {
				return err
			}
			p := Playlist{Name: l["playlist"], Songs: []string{}}
			for _, s := range songs {
				p.Songs = append(p.Songs, s["file"])
			}
			out = append(out, p)
		}
		return nil
	})
	slices.SortFunc(out, func(a, b Playlist) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return out, err
}

// ErrNoPlaylist is returned for a playlist that doesn't exist.
var ErrNoPlaylist = errors.New("no such playlist")

// ErrEmptyPlaylist is returned when creating a playlist with no songs:
// MPD only creates a stored playlist by adding to it.
var ErrEmptyPlaylist = errors.New("a new playlist needs at least one song")

func (c *Client) exists(conn *gompd.Client, name string) (bool, error) {
	lists, err := conn.ListPlaylists()
	if err != nil {
		return false, err
	}
	for _, l := range lists {
		if l["playlist"] == name {
			return true, nil
		}
	}
	return false, nil
}

// SavePlaylist creates or replaces the stored playlist name with songs.
func (c *Client) SavePlaylist(ctx context.Context, name string, songs []string) error {
	if strings.ContainsAny(name, "/\n\r") || strings.TrimSpace(name) == "" {
		return fmt.Errorf("invalid playlist name %q", name)
	}
	return c.with(func(conn *gompd.Client) error {
		ok, err := c.exists(conn, name)
		if err != nil {
			return err
		}
		if ok {
			if err := conn.PlaylistClear(name); err != nil {
				return err
			}
		} else if len(songs) == 0 {
			return ErrEmptyPlaylist
		}
		for _, s := range songs {
			if err := conn.PlaylistAdd(name, s); err != nil {
				return fmt.Errorf("adding %s: %w", s, err)
			}
		}
		return nil
	})
}

// RenamePlaylist renames a stored playlist.
func (c *Client) RenamePlaylist(ctx context.Context, from, to string) error {
	if strings.ContainsAny(to, "/\n\r") || strings.TrimSpace(to) == "" {
		return fmt.Errorf("invalid playlist name %q", to)
	}
	return c.with(func(conn *gompd.Client) error {
		ok, err := c.exists(conn, from)
		if err != nil {
			return err
		}
		if !ok {
			return ErrNoPlaylist
		}
		return conn.PlaylistRename(from, to)
	})
}

// DeletePlaylist removes a stored playlist.
func (c *Client) DeletePlaylist(ctx context.Context, name string) error {
	return c.with(func(conn *gompd.Client) error {
		ok, err := c.exists(conn, name)
		if err != nil {
			return err
		}
		if !ok {
			return ErrNoPlaylist
		}
		return conn.PlaylistRemove(name)
	})
}

// RemoveFromPlaylists deletes every occurrence of file from every stored
// playlist and returns the names of the playlists it was in.
func (c *Client) RemoveFromPlaylists(ctx context.Context, file string) ([]string, error) {
	var affected []string
	err := c.with(func(conn *gompd.Client) error {
		lists, err := conn.ListPlaylists()
		if err != nil {
			return err
		}
		for _, l := range lists {
			name := l["playlist"]
			songs, err := conn.PlaylistContents(name)
			if err != nil {
				return err
			}
			found := false
			for i := len(songs) - 1; i >= 0; i-- { // from the end, so positions stay valid
				if songs[i]["file"] == file {
					if err := conn.PlaylistDelete(name, i); err != nil {
						return err
					}
					found = true
				}
			}
			if found {
				affected = append(affected, name)
			}
		}
		return nil
	})
	return affected, err
}

// Status is what MPD is doing now.
type Status struct {
	State    string  `json:"state"` // play, pause, stop
	Volume   int     `json:"volume"`
	Song     *Song   `json:"song,omitempty"`
	Elapsed  float64 `json:"elapsed,omitempty"`
	Repeat   bool    `json:"repeat"`
	Shuffle  bool    `json:"shuffle"`
	Updating bool    `json:"updating"` // database update running
}

// Status returns the player status and current song.
func (c *Client) Status(ctx context.Context) (Status, error) {
	var out Status
	err := c.with(func(conn *gompd.Client) error {
		st, err := conn.Status()
		if err != nil {
			return err
		}
		out.State = st["state"]
		out.Volume, _ = strconv.Atoi(st["volume"])
		out.Elapsed, _ = strconv.ParseFloat(st["elapsed"], 64)
		out.Repeat = st["repeat"] == "1"
		out.Shuffle = st["random"] == "1"
		out.Updating = st["updating_db"] != ""
		if out.State == "play" || out.State == "pause" {
			cur, err := conn.CurrentSong()
			if err != nil {
				return err
			}
			if cur["file"] != "" {
				s := songOf(cur)
				out.Song = &s
			}
		}
		return nil
	})
	return out, err
}
