package outputs

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"forgejo.familybrown.org/dan/pi-musicbox/internal/bluetooth"
)

// Speakers is the Bluetooth side (*bluetooth.Client); nil without one.
type Speakers interface {
	Speakers(ctx context.Context) ([]bluetooth.Device, error)
	Connect(ctx context.Context, mac string) error
}

// Manager keeps the output list and MPD's output configuration current.
type Manager struct {
	// Path is the MPD include file the outputs are written to.
	Path string
	// ReadCards returns /proc/asound/cards.
	ReadCards func() (string, error)
	BT        Speakers
	// RestartMPD restarts MPD so it reads a changed Path.
	RestartMPD func(ctx context.Context) error
	// Busy reports whether music is playing (MPD isn't restarted then).
	Busy func(ctx context.Context) bool
	// Default output for manual Play, persisted.
	LoadDefault func(ctx context.Context) string
	SaveDefault func(ctx context.Context, id string) error
	OnChange    func()
	Log         *slog.Logger

	refreshMu sync.Mutex // one Refresh at a time (#25)

	mu      sync.Mutex
	outs    []Output
	def     string
	pending bool // config changed but MPD not restarted yet
}

// Refresh re-detects outputs, rewrites MPD's output file if the set
// changed, and restarts MPD when it's idle.
//
// Calls are serialized: the background loop and the API (after pairing)
// both refresh, and two concurrent refreshes would each restart MPD.
func (m *Manager) Refresh(ctx context.Context) error {
	m.refreshMu.Lock()
	defer m.refreshMu.Unlock()
	raw, err := m.ReadCards()
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	outs := FromCards(ParseCards(raw))
	if m.BT != nil {
		if sp, err := m.BT.Speakers(ctx); err == nil {
			for _, d := range sp {
				if o, err := Bluetooth(d.Address, d.Name, d.Connected); err == nil {
					outs = append(outs, o)
				}
			}
		}
	}
	text := Render(outs)
	old, _ := os.ReadFile(m.Path)

	m.mu.Lock()
	changed := !slices.Equal(outs, m.outs)
	m.outs = outs
	if m.def == "" && m.LoadDefault != nil {
		m.def = m.LoadDefault(ctx)
	}
	if string(old) != text {
		m.pending = true
	}
	pending := m.pending
	m.mu.Unlock()

	if string(old) != text {
		if err := writeAtomic(m.Path, text); err != nil {
			return fmt.Errorf("writing MPD outputs: %w", err)
		}
		m.Log.Info("audio outputs changed", "outputs", ids(outs))
	}
	if pending && (m.Busy == nil || !m.Busy(ctx)) {
		if err := m.RestartMPD(ctx); err != nil {
			return fmt.Errorf("restarting MPD: %w", err)
		}
		m.mu.Lock()
		m.pending = false
		m.mu.Unlock()
		m.Log.Info("MPD restarted with the new outputs")
		changed = true
	}
	if changed && m.OnChange != nil {
		m.OnChange()
	}
	return nil
}

func ids(outs []Output) string {
	var s []string
	for _, o := range outs {
		s = append(s, o.ID)
	}
	return strings.Join(s, ", ")
}

func writeAtomic(path, text string) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".outputs-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(text); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o640); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Run refreshes every 10 s (USB hot-plug, Bluetooth connections, a
// deferred MPD restart) until ctx is cancelled.
func (m *Manager) Run(ctx context.Context) {
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		if err := m.Refresh(ctx); err != nil {
			m.Log.Warn("audio outputs", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// List returns the outputs.
func (m *Manager) List() []Output {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.outs)
}

// Pending reports whether MPD still needs a restart to see the outputs
// (it waits until nothing is playing).
func (m *Manager) Pending() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.pending
}

// Default is the output for manual Play ("" = the DAC).
func (m *Manager) Default() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.def == "" {
		return DAC
	}
	return m.def
}

// SetDefault sets the output for manual Play.
func (m *Manager) SetDefault(ctx context.Context, id string) error {
	if _, ok := m.Lookup(id); !ok {
		return fmt.Errorf("no output %q", id)
	}
	if m.SaveDefault != nil {
		if err := m.SaveDefault(ctx, id); err != nil {
			return err
		}
	}
	m.mu.Lock()
	m.def = id
	m.mu.Unlock()
	if m.OnChange != nil {
		m.OnChange()
	}
	return nil
}

// Lookup returns an output by ID.
func (m *Manager) Lookup(id string) (Output, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, o := range m.outs {
		if o.ID == id {
			return o, true
		}
	}
	return Output{}, false
}

// Resolve picks the output for a show (§6.3): want, else fallback, else
// the default, else the DAC. A paired Bluetooth speaker that isn't
// connected gets one connection attempt. It returns "" if none of them
// exists (MPD then plays on whatever it has), and a note when it had to
// fall back.
func (m *Manager) Resolve(ctx context.Context, want, fallback string) (id, note string) {
	seen := map[string]bool{}
	for _, cand := range []string{want, fallback, m.Default(), DAC} {
		if cand == "" || seen[cand] {
			continue
		}
		seen[cand] = true
		o, ok := m.Lookup(cand)
		if !ok {
			continue
		}
		if o.Kind == KindBluetooth && !o.Available && m.BT != nil {
			cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			err := m.BT.Connect(cctx, strings.TrimPrefix(o.ID, "bt:"))
			cancel()
			if err == nil {
				o.Available = true
				m.setAvailable(o.ID)
			}
		}
		if o.Available {
			if want != "" && o.ID != want {
				note = fmt.Sprintf("%q isn't available; playing on %q", want, o.Name)
			}
			return o.ID, note
		}
	}
	return "", ""
}

func (m *Manager) setAvailable(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.outs {
		if m.outs[i].ID == id {
			m.outs[i].Available = true
		}
	}
}

// IsDAC reports whether id is the DAC (the amp's input), treating "" as
// the DAC since that's where MPD plays when no output is chosen.
func IsDAC(id string) bool { return id == "" || id == DAC }
