package api

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"forgejo.familybrown.org/dan/pi-musicbox/internal/mpd"
)

// audioExts are the formats accepted for upload (§1).
var audioExts = []string{".mp3", ".m4a", ".aac", ".mp4", ".flac", ".ogg", ".oga", ".opus", ".wav"}

// freeMargin is kept free on /data after an upload.
const freeMargin = 50 << 20

type libraryJSON struct {
	Songs      []mpd.Song `json:"songs"`
	FreeBytes  uint64     `json:"free_bytes"`
	TotalBytes uint64     `json:"total_bytes"`
	Updating   bool       `json:"updating"`
}

// library lists songs, optionally filtered by ?q= (case-insensitive match
// on file, title, artist or album), with free space for the UI (§7.3).
func (s *Server) library(w http.ResponseWriter, r *http.Request) {
	songs, err := s.Music.Songs(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q"))); q != "" {
		songs = slices.DeleteFunc(songs, func(s mpd.Song) bool {
			return !strings.Contains(strings.ToLower(s.File+"\x00"+s.Title+"\x00"+s.Artist+"\x00"+s.Album), q)
		})
	}
	if songs == nil {
		songs = []mpd.Song{}
	}
	out := libraryJSON{Songs: songs}
	out.FreeBytes, out.TotalBytes, _ = diskSpace(s.MusicDir)
	if st, err := s.Music.Status(r.Context()); err == nil {
		out.Updating = st.Updating
	}
	writeJSON(w, http.StatusOK, out)
}

func diskSpace(dir string) (free, total uint64, err error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, 0, err
	}
	return uint64(st.Bavail) * uint64(st.Bsize), uint64(st.Blocks) * uint64(st.Bsize), nil
}

// cleanName turns an uploaded file name into a safe file name in the
// music directory, or returns an error.
func cleanName(name string) (string, error) {
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == '/' {
			return -1
		}
		return r
	}, name)
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." || strings.HasPrefix(name, ".") {
		return "", bad("invalid file name")
	}
	if !slices.Contains(audioExts, strings.ToLower(filepath.Ext(name))) {
		return "", bad("%s: not a supported audio file (%s)", name, strings.Join(audioExts, " "))
	}
	if len(name) > 200 {
		ext := filepath.Ext(name)
		name = name[:200-len(ext)] + ext
	}
	return name, nil
}

// uniqueName returns name, or "name (2).ext" etc. if it's taken.
func uniqueName(dir, name string) string {
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for i := 1; ; i++ {
		n := name
		if i > 1 {
			n = fmt.Sprintf("%s (%d)%s", base, i, ext)
		}
		if _, err := os.Lstat(filepath.Join(dir, n)); errors.Is(err, os.ErrNotExist) {
			return n
		}
	}
}

// upload stores one file from the multipart field "file" in the music
// directory and adds it to MPD's database (§5.4: one file per request).
func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	if free, _, err := diskSpace(s.MusicDir); err == nil && r.ContentLength > 0 &&
		uint64(r.ContentLength)+freeMargin > free {
		httpError(w, http.StatusInsufficientStorage, "not enough free space for this file")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, MaxUpload+1<<20)
	mr, err := r.MultipartReader()
	if err != nil {
		s.fail(w, r, bad("expected a multipart upload: %v", err))
		return
	}
	var part io.ReadCloser
	var name string
	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			s.fail(w, r, bad(`no "file" field in upload`))
			return
		}
		if err != nil {
			s.fail(w, r, bad("reading upload: %v", err))
			return
		}
		if p.FormName() == "file" {
			if name, err = cleanName(p.FileName()); err != nil {
				s.fail(w, r, err)
				return
			}
			part = p
			break
		}
	}

	tmp, err := os.CreateTemp(s.MusicDir, ".upload-*")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer os.Remove(tmp.Name()) // no-op once renamed
	n, err := io.Copy(tmp, io.LimitReader(part, MaxUpload+1))
	if err == nil && n > MaxUpload {
		err = bad("file is larger than %d MB", MaxUpload>>20)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), 0o644)
	}
	var mbe *http.MaxBytesError
	if errors.As(err, &mbe) {
		err = bad("file is larger than %d MB", MaxUpload>>20)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	name = uniqueName(s.MusicDir, name)
	if err := os.Rename(tmp.Name(), filepath.Join(s.MusicDir, name)); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.Music.UpdateWait(r.Context(), name); err != nil {
		s.Log.Warn("library update after upload", "file", name, "err", err)
	}
	s.Notify()
	writeJSON(w, http.StatusCreated, map[string]any{"file": name, "bytes": n})
}

// libPath validates a path relative to the music directory.
func libPath(p string) (string, error) {
	c := path.Clean("/" + p)[1:]
	if c == "" || c != p || strings.HasPrefix(path.Base(c), ".") {
		return "", bad("invalid path %q", p)
	}
	return c, nil
}

// deleteSong removes a file from the library and from every playlist
// that contains it, and reports which playlists those were (§7.3).
func (s *Server) deleteSong(w http.ResponseWriter, r *http.Request) {
	rel, err := libPath(r.PathValue("path"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	full := filepath.Join(s.MusicDir, filepath.FromSlash(rel))
	fi, err := os.Lstat(full)
	if errors.Is(err, os.ErrNotExist) {
		httpError(w, http.StatusNotFound, "no such file")
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !fi.Mode().IsRegular() {
		s.fail(w, r, bad("%s is not a file", rel))
		return
	}
	affected, err := s.Music.RemoveFromPlaylists(r.Context(), rel)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := os.Remove(full); err != nil {
		s.fail(w, r, err)
		return
	}
	dir := path.Dir(rel)
	if dir == "." {
		dir = ""
	}
	if err := s.Music.UpdateWait(r.Context(), dir); err != nil {
		s.Log.Warn("library update after delete", "file", rel, "err", err)
	}
	s.Notify()
	if affected == nil {
		affected = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"removed_from_playlists": affected})
}

// --- playlists ---

func (s *Server) playlists(w http.ResponseWriter, r *http.Request) {
	pls, err := s.Music.Playlists(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, pls)
}

type playlistBody struct {
	Name  string    `json:"name"`
	Songs *[]string `json:"songs"`
}

func (s *Server) createPlaylist(w http.ResponseWriter, r *http.Request) {
	var b playlistBody
	if err := decode(r, &b); err != nil {
		s.fail(w, r, err)
		return
	}
	if b.Songs == nil || len(*b.Songs) == 0 {
		s.fail(w, r, bad("%v", mpd.ErrEmptyPlaylist))
		return
	}
	if err := s.requirePlaylist(r.Context(), b.Name); err == nil {
		httpError(w, http.StatusConflict, fmt.Sprintf("a playlist named %q already exists", b.Name))
		return
	}
	if err := s.Music.SavePlaylist(r.Context(), b.Name, *b.Songs); err != nil {
		s.fail(w, r, badRequest{err})
		return
	}
	s.Notify()
	writeJSON(w, http.StatusCreated, mpd.Playlist{Name: b.Name, Songs: *b.Songs})
}

// updatePlaylist renames (if name differs) and/or replaces the songs.
// Schedules that use the old name follow a rename.
func (s *Server) updatePlaylist(w http.ResponseWriter, r *http.Request) {
	old := r.PathValue("name")
	var b playlistBody
	if err := decode(r, &b); err != nil {
		s.fail(w, r, err)
		return
	}
	ctx := r.Context()
	if err := s.requirePlaylist(ctx, old); err != nil {
		httpError(w, http.StatusNotFound, fmt.Sprintf("no playlist named %q", old))
		return
	}
	name := old
	if b.Name != "" && b.Name != old {
		if err := s.requirePlaylist(ctx, b.Name); err == nil {
			httpError(w, http.StatusConflict, fmt.Sprintf("a playlist named %q already exists", b.Name))
			return
		}
		if err := s.Music.RenamePlaylist(ctx, old, b.Name); err != nil {
			s.fail(w, r, badRequest{err})
			return
		}
		name = b.Name
		if err := s.renameInSchedules(r, old, name); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	if b.Songs != nil {
		if err := s.Music.SavePlaylist(ctx, name, *b.Songs); err != nil {
			s.fail(w, r, badRequest{err})
			return
		}
	}
	s.Notify()
	pls, err := s.Music.Playlists(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	for _, p := range pls {
		if p.Name == name {
			writeJSON(w, http.StatusOK, p)
			return
		}
	}
	writeJSON(w, http.StatusOK, mpd.Playlist{Name: name, Songs: []string{}})
}

func (s *Server) renameInSchedules(r *http.Request, from, to string) error {
	scs, err := s.DB.Schedules(r.Context())
	if err != nil {
		return err
	}
	changed := false
	for _, sc := range scs {
		if sc.Playlist == from {
			sc.Playlist = to
			if err := s.DB.UpdateSchedule(r.Context(), sc); err != nil {
				return err
			}
			changed = true
		}
	}
	if changed {
		return s.reload(r.Context())
	}
	return nil
}

// deletePlaylist refuses (409) while schedules use the playlist, listing
// them, so a show doesn't silently stop working.
func (s *Server) deletePlaylist(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	scs, err := s.DB.Schedules(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var users []string
	for _, sc := range scs {
		if sc.Playlist == name {
			users = append(users, sc.Name)
		}
	}
	if len(users) > 0 {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":     fmt.Sprintf("%q is used by: %s", name, strings.Join(users, ", ")),
			"schedules": users,
		})
		return
	}
	if err := s.Music.DeletePlaylist(r.Context(), name); err != nil {
		s.fail(w, r, err)
		return
	}
	s.Notify()
	w.WriteHeader(http.StatusNoContent)
}
