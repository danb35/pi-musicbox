package api

import (
	"context"
	"net/http"
)

// ReadOnly is the read-only root switch (DESIGN.md §11).
type ReadOnly struct {
	Now  func() bool // root is an overlay right now
	Next func() bool // it will be after the next boot
	// DataSeparate reports whether /data is its own partition; without one,
	// read-only mode would lose music and settings, so it can't be turned on.
	DataSeparate func() bool
	// Set turns it on or off for the next boot (root helper unit).
	Set func(ctx context.Context, on bool) error
}

type readOnlyJSON struct {
	Now       bool `json:"now"`
	Next      bool `json:"next"`
	Available bool `json:"available"` // /data is its own partition
}

func (s *Server) readOnlyState() *readOnlyJSON {
	if s.ReadOnly == nil {
		return nil
	}
	return &readOnlyJSON{Now: s.ReadOnly.Now(), Next: s.ReadOnly.Next(), Available: s.ReadOnly.DataSeparate()}
}

// roBlocked refuses changes that live outside /data (Wi-Fi profiles, the
// hostname, Bluetooth pairings, config.txt) while the root is read-only:
// they'd work until the next reboot and then silently vanish.
func (s *Server) roBlocked(w http.ResponseWriter) bool {
	if s.ReadOnly == nil || !s.ReadOnly.Now() {
		return false
	}
	writeJSON(w, http.StatusConflict, map[string]any{
		"error": "The music box is in read-only mode, so this change wouldn't survive a reboot. " +
			"Turn off “Protect the SD card” in Settings, reboot, make the change, then turn it back on.",
		"read_only": true,
	})
	return true
}

func (s *Server) setReadOnly(w http.ResponseWriter, r *http.Request) {
	if s.ReadOnly == nil {
		httpError(w, http.StatusNotImplemented, "read-only mode isn't available on this device")
		return
	}
	var b struct {
		Enabled bool `json:"enabled"`
	}
	if err := decode(r, &b); err != nil {
		s.fail(w, r, err)
		return
	}
	if b.Enabled && !s.ReadOnly.DataSeparate() {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "Read-only mode needs /data on its own partition " +
			"(the prebuilt image has one). Here /data is on the system partition, so music, schedules and " +
			"settings would be lost at every reboot."})
		return
	}
	if err := s.ReadOnly.Set(r.Context(), b.Enabled); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, s.readOnlyState())
}
