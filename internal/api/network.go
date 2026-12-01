package api

import (
	"context"
	"net/http"

	"forgejo.familybrown.org/dan/pi-musicbox/internal/netwatch"
	"forgejo.familybrown.org/dan/pi-musicbox/internal/system"
)

// Network is the Wi-Fi side of the API (*netwatch.Manager).
type Network interface {
	Status() netwatch.Status
	Joining() (ssid, lastErr string)
	Known(ctx context.Context) ([]netwatch.Known, error)
	Scan(ctx context.Context) (netwatch.ScanResult, error)
	Forget(ctx context.Context, name string) error
	Join(ssid, psk string)
	Hotspot(ctx context.Context) netwatch.HotspotConfig
	SetHotspot(ctx context.Context, h netwatch.HotspotConfig) error
	StartHotspot()
}

type wifiJSON struct {
	Status    netwatch.Status        `json:"status"`
	Known     []netwatch.Known       `json:"known"`
	Hotspot   netwatch.HotspotConfig `json:"hotspot"`
	Joining   string                 `json:"joining,omitempty"`
	LastError string                 `json:"last_error,omitempty"`
}

func (s *Server) noNetwork(w http.ResponseWriter) bool {
	if s.Net == nil {
		httpError(w, http.StatusNotImplemented, "Wi-Fi management is off on this device")
		return true
	}
	return false
}

// wifi returns the connection, saved networks and hotspot settings (§7.6).
func (s *Server) wifi(w http.ResponseWriter, r *http.Request) {
	if s.noNetwork(w) {
		return
	}
	known, err := s.Net.Known(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := wifiJSON{Status: s.Net.Status(), Known: known, Hotspot: s.Net.Hotspot(r.Context())}
	out.Joining, out.LastError = s.Net.Joining()
	writeJSON(w, http.StatusOK, out)
}

// wifiScan lists networks in range. In hotspot mode it may be the list
// remembered from just before the hotspot started (cached: true).
func (s *Server) wifiScan(w http.ResponseWriter, r *http.Request) {
	if s.noNetwork(w) {
		return
	}
	nets, err := s.Net.Scan(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, nets)
}

// wifiConnect starts joining a network and returns 202 at once: the
// phone that asked is about to lose its connection (§8.2 step 5).
func (s *Server) wifiConnect(w http.ResponseWriter, r *http.Request) {
	if s.roBlocked(w) {
		return
	}
	if s.noNetwork(w) {
		return
	}
	var b struct {
		SSID string `json:"ssid"`
		PSK  string `json:"psk"`
	}
	if err := decode(r, &b); err != nil {
		s.fail(w, r, err)
		return
	}
	if b.SSID == "" {
		s.fail(w, r, bad("network name is required"))
		return
	}
	if b.PSK != "" && (len(b.PSK) < 8 || len(b.PSK) > 63) {
		s.fail(w, r, bad("Wi-Fi passwords are 8–63 characters"))
		return
	}
	s.Net.Join(b.SSID, b.PSK)
	s.Notify()
	writeJSON(w, http.StatusAccepted, map[string]string{"joining": b.SSID})
}

func (s *Server) wifiForget(w http.ResponseWriter, r *http.Request) {
	if s.roBlocked(w) {
		return
	}
	if s.noNetwork(w) {
		return
	}
	if err := s.Net.Forget(r.Context(), r.PathValue("name")); err != nil {
		s.fail(w, r, badRequest{err})
		return
	}
	s.Notify()
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) wifiHotspot(w http.ResponseWriter, r *http.Request) {
	if s.noNetwork(w) {
		return
	}
	var h netwatch.HotspotConfig
	if err := decode(r, &h); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := h.Validate(); err != nil {
		s.fail(w, r, badRequest{err})
		return
	}
	if err := s.Net.SetHotspot(r.Context(), h); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, h)
}

func (s *Server) wifiHotspotStart(w http.ResponseWriter, r *http.Request) {
	if s.noNetwork(w) {
		return
	}
	s.Net.StartHotspot()
	writeJSON(w, http.StatusAccepted, map[string]string{"hotspot": s.Net.Hotspot(r.Context()).SSID})
}

// setHostname renames the device; it becomes <name>.local (§8.4).
func (s *Server) setHostname(w http.ResponseWriter, r *http.Request) {
	if s.roBlocked(w) {
		return
	}
	var b struct {
		Hostname string `json:"hostname"`
	}
	if err := decode(r, &b); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := system.ValidHostname(b.Hostname); err != nil {
		s.fail(w, r, badRequest{err})
		return
	}
	if s.SetHostname == nil {
		httpError(w, http.StatusNotImplemented, "renaming is off on this device")
		return
	}
	if err := s.SetHostname(r.Context(), b.Hostname); err != nil {
		s.fail(w, r, err)
		return
	}
	s.Notify()
	writeJSON(w, http.StatusOK, map[string]string{"hostname": b.Hostname})
}
