package api

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"forgejo.familybrown.org/dan/pi-musicbox/internal/bluetooth"
	"forgejo.familybrown.org/dan/pi-musicbox/internal/outputs"
	"forgejo.familybrown.org/dan/pi-musicbox/internal/scheduler"
)

// Outputs is the audio-output side of the API (*outputs.Manager).
type Outputs interface {
	List() []outputs.Output
	Default() string
	SetDefault(ctx context.Context, id string) error
	Pending() bool
	Refresh(ctx context.Context) error
}

// Bluetooth pairs speakers (*bluetooth.Client).
type Bluetooth interface {
	Devices(ctx context.Context) ([]bluetooth.Device, error)
	Scan(ctx context.Context, d time.Duration) error
	Pair(ctx context.Context, mac string) error
	Connect(ctx context.Context, mac string) error
	Remove(ctx context.Context, mac string) error
}

// DAC reads and changes the I2S DAC overlay (§12).
type DAC struct {
	// Current reads config.txt's overlay; Booted is the one in effect
	// since boot (read at startup).
	Current func() string
	Booted  string
	// Set starts the root helper to change it.
	Set func(ctx context.Context, overlay string) error
}

type outputJSON struct {
	outputs.Output
	Default bool `json:"default"`
}

type dacJSON struct {
	Current      string            `json:"current"`
	RebootNeeded bool              `json:"reboot_needed"`
	Options      []outputs.Overlay `json:"options"`
}

type outputsJSON struct {
	Outputs        []outputJSON `json:"outputs"`
	Default        string       `json:"default"`
	PendingRestart bool         `json:"pending_restart"` // MPD restarts when playback stops
	DAC            *dacJSON     `json:"dac,omitempty"`
	Bluetooth      bool         `json:"bluetooth"` // an adapter is available
}

func (s *Server) noOutputs(w http.ResponseWriter) bool {
	if s.Outputs == nil {
		httpError(w, http.StatusNotImplemented, "output management is off on this device")
		return true
	}
	return false
}

func (s *Server) outputsList(w http.ResponseWriter, r *http.Request) {
	if s.noOutputs(w) {
		return
	}
	def := s.Outputs.Default()
	out := outputsJSON{Outputs: []outputJSON{}, Default: def, PendingRestart: s.Outputs.Pending(), Bluetooth: s.BT != nil}
	for _, o := range s.Outputs.List() {
		out.Outputs = append(out.Outputs, outputJSON{Output: o, Default: o.ID == def})
	}
	if s.DAC != nil {
		cur := s.DAC.Current()
		out.DAC = &dacJSON{Current: cur, RebootNeeded: cur != s.DAC.Booted, Options: outputs.Overlays}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) setDefaultOutput(w http.ResponseWriter, r *http.Request) {
	if s.noOutputs(w) {
		return
	}
	var b struct {
		ID string `json:"id"`
	}
	if err := decode(r, &b); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.Outputs.SetDefault(r.Context(), b.ID); err != nil {
		s.fail(w, r, badRequest{err})
		return
	}
	s.Notify()
	s.outputsList(w, r)
}

// testOutput plays the test chime on an output (§7.6). It's a manual
// Play, so the schedule takes over again afterwards, and the amp comes on
// for the DAC.
func (s *Server) testOutput(w http.ResponseWriter, r *http.Request) {
	if s.noOutputs(w) {
		return
	}
	var b struct {
		ID string `json:"id"`
	}
	if err := decode(r, &b); err != nil {
		s.fail(w, r, err)
		return
	}
	if b.ID == "" {
		b.ID = s.Outputs.Default()
	}
	st, err := s.Music.Status(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if st.State == "play" {
		httpError(w, http.StatusConflict, "Music is playing. Stop it first, then play the test sound.")
		return
	}
	vol := st.Volume
	if vol < 30 {
		vol = 50
	}
	s.Control.Play(scheduler.PlayRequest{Files: []string{s.TestSoundURI}, Volume: vol, Output: b.ID})
	s.Notify()
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) setDAC(w http.ResponseWriter, r *http.Request) {
	if s.roBlocked(w) {
		return
	}
	if s.DAC == nil {
		httpError(w, http.StatusNotImplemented, "the DAC can't be changed on this device")
		return
	}
	var b struct {
		Overlay string `json:"overlay"`
	}
	if err := decode(r, &b); err != nil {
		s.fail(w, r, err)
		return
	}
	if !outputs.ValidOverlay(b.Overlay) {
		s.fail(w, r, bad("unknown DAC %q", b.Overlay))
		return
	}
	if err := s.DAC.Set(r.Context(), b.Overlay); err != nil {
		s.fail(w, r, err)
		return
	}
	s.outputsList(w, r)
}

func (s *Server) reboot(w http.ResponseWriter, r *http.Request) {
	if s.Reboot == nil {
		httpError(w, http.StatusNotImplemented, "rebooting is off on this device")
		return
	}
	w.WriteHeader(http.StatusAccepted)
	go func() {
		time.Sleep(time.Second) // let the response go out
		if err := s.Reboot(); err != nil {
			s.Log.Error("reboot", "err", err)
		}
	}()
}

// --- Bluetooth ---

var macRE = regexp.MustCompile(`^[0-9A-Fa-f]{2}(:[0-9A-Fa-f]{2}){5}$`)

type btState struct {
	mu       sync.Mutex
	scanning bool
}

func (s *Server) noBT(w http.ResponseWriter) bool {
	if s.BT == nil {
		httpError(w, http.StatusNotImplemented, "no Bluetooth on this device")
		return true
	}
	return false
}

func (s *Server) btMAC(w http.ResponseWriter, r *http.Request) (string, bool) {
	mac := r.PathValue("mac")
	if !macRE.MatchString(mac) {
		s.fail(w, r, bad("invalid Bluetooth address %q", mac))
		return "", false
	}
	return strings.ToUpper(mac), true
}

func (s *Server) btList(w http.ResponseWriter, r *http.Request) {
	if s.noBT(w) {
		return
	}
	devs, err := s.BT.Devices(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if devs == nil {
		devs = []bluetooth.Device{}
	}
	s.bt.mu.Lock()
	scanning := s.bt.scanning
	s.bt.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"scanning": scanning, "devices": devs})
}

// btScan looks for devices for 15 s in the background.
func (s *Server) btScan(w http.ResponseWriter, r *http.Request) {
	if s.noBT(w) {
		return
	}
	s.bt.mu.Lock()
	if !s.bt.scanning {
		s.bt.scanning = true
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			if err := s.BT.Scan(ctx, 15*time.Second); err != nil {
				s.Log.Warn("bluetooth scan", "err", err)
			}
			s.bt.mu.Lock()
			s.bt.scanning = false
			s.bt.mu.Unlock()
			s.Notify()
		}()
	}
	s.bt.mu.Unlock()
	w.WriteHeader(http.StatusAccepted)
}

// btPair pairs, trusts and connects a speaker, then adds it as an output.
func (s *Server) btPair(w http.ResponseWriter, r *http.Request) {
	if s.roBlocked(w) {
		return
	}
	if s.noBT(w) {
		return
	}
	mac, ok := s.btMAC(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	if err := s.BT.Pair(ctx, mac); err != nil {
		httpError(w, http.StatusBadGateway, "Couldn't pair: "+err.Error()+". Put the speaker in pairing mode and try again.")
		return
	}
	s.refreshOutputs(r.Context())
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) btConnect(w http.ResponseWriter, r *http.Request) {
	if s.noBT(w) {
		return
	}
	mac, ok := s.btMAC(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if err := s.BT.Connect(ctx, mac); err != nil {
		httpError(w, http.StatusBadGateway, "Couldn't connect: "+err.Error()+". Is the speaker on?")
		return
	}
	s.refreshOutputs(r.Context())
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) btRemove(w http.ResponseWriter, r *http.Request) {
	if s.roBlocked(w) {
		return
	}
	if s.noBT(w) {
		return
	}
	mac, ok := s.btMAC(w, r)
	if !ok {
		return
	}
	if err := s.BT.Remove(r.Context(), mac); err != nil {
		s.fail(w, r, err)
		return
	}
	s.refreshOutputs(r.Context())
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) refreshOutputs(ctx context.Context) {
	if s.Outputs != nil {
		if err := s.Outputs.Refresh(ctx); err != nil {
			s.Log.Warn("refreshing outputs", "err", err)
		}
	}
	s.Notify()
}
