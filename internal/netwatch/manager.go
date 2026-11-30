package netwatch

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"time"
)

// ConnectTimeout is how long a join from the UI may take before it's
// reverted (§8.2 step 5).
const ConnectTimeout = 30 * time.Second

// Manager is the API's view of Wi-Fi: the NM client, the watcher, and the
// stored hotspot settings.
type Manager struct {
	NM      *NM
	Watcher *Watcher
	Log     *slog.Logger
	// Load and Save persist the hotspot settings. Load returns ok=false
	// if nothing is saved yet (defaults are then used).
	Load func(ctx context.Context) (HotspotConfig, bool, error)
	Save func(ctx context.Context, h HotspotConfig) error

	mu        sync.Mutex
	joining   string // SSID being joined, if any
	lastErr   string // result of the last join
	lastScan  []Network
	scannedAt time.Time
}

// Hotspot returns the saved hotspot settings, or the defaults.
func (m *Manager) Hotspot(ctx context.Context) HotspotConfig {
	h, ok, err := m.Load(ctx)
	if err != nil || !ok {
		h = HotspotConfig{SSID: DefaultHotspotSSID(m.NM.Iface), PSK: DefaultHotspotPSK}
	}
	return h
}

// SetHotspot saves new hotspot settings and updates the profile. If the
// hotspot is up, it's restarted so the change applies (phones on it must
// reconnect).
func (m *Manager) SetHotspot(ctx context.Context, h HotspotConfig) error {
	if err := h.Validate(); err != nil {
		return err
	}
	if err := m.Save(ctx, h); err != nil {
		return err
	}
	if err := m.NM.EnsureHotspot(ctx, h); err != nil {
		return err
	}
	if m.Watcher.Status().Mode == ModeHotspot {
		go func() {
			if err := m.NM.StartHotspot(context.Background()); err != nil {
				m.Log.Error("restarting hotspot", "err", err)
			}
			m.Watcher.Refresh(context.Background())
		}()
	}
	return nil
}

// Status is the cached Wi-Fi status.
func (m *Manager) Status() Status { return m.Watcher.Status() }

// Joining reports a join in progress and the last join's error, if any.
func (m *Manager) Joining() (ssid, lastErr string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.joining, m.lastErr
}

// Known lists saved networks.
func (m *Manager) Known(ctx context.Context) ([]Known, error) { return m.NM.Known(ctx) }

// ScanResult is a list of networks in range and when it was taken.
type ScanResult struct {
	Networks  []Network `json:"networks"`
	ScannedAt time.Time `json:"scanned_at"`
	// Cached is true when this is the list remembered from before the
	// hotspot started, because a live scan isn't possible in hotspot mode.
	Cached bool `json:"cached"`
}

// Scan lists networks in range, leaving out our own hotspot. In hotspot
// mode the radio may be unable to scan; then the list remembered from just
// before the hotspot started is returned instead (marked Cached).
func (m *Manager) Scan(ctx context.Context) (ScanResult, error) {
	sctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	nets, err := m.NM.Scan(sctx)
	own := m.Hotspot(ctx).SSID
	nets = slices.DeleteFunc(nets, func(n Network) bool { return n.SSID == own })
	if err == nil && len(nets) > 0 {
		m.remember(nets)
		return ScanResult{Networks: nets, ScannedAt: time.Now()}, nil
	}
	m.mu.Lock()
	cached, at := m.lastScan, m.scannedAt
	m.mu.Unlock()
	if cached != nil {
		return ScanResult{Networks: cached, ScannedAt: at, Cached: true}, nil
	}
	if err != nil {
		return ScanResult{}, err
	}
	return ScanResult{Networks: []Network{}, ScannedAt: time.Now()}, nil
}

func (m *Manager) remember(nets []Network) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lastScan, m.scannedAt = slices.Clone(nets), time.Now()
	for i := range m.lastScan {
		m.lastScan[i].InUse = false // stale by the time anyone reads it
	}
}

// RememberNearby scans and keeps the result for hotspot mode. It's the
// watcher's BeforeHotspot hook.
func (m *Manager) RememberNearby(ctx context.Context) {
	if _, err := m.Scan(ctx); err != nil {
		m.Log.Warn("scan before hotspot", "err", err)
	}
}

// Forget deletes a saved network.
func (m *Manager) Forget(ctx context.Context, name string) error {
	err := m.NM.Forget(ctx, name)
	m.Watcher.Refresh(ctx)
	return err
}

// Join starts joining ssid in the background and returns at once: the
// phone that asked is about to lose its connection to us. The watcher is
// paused meanwhile; NM.Connect reverts on failure.
func (m *Manager) Join(ssid, psk string) {
	m.mu.Lock()
	m.joining, m.lastErr = ssid, ""
	m.mu.Unlock()
	go func() {
		resume := m.Watcher.Pause()
		defer resume()
		// Give the HTTP response a moment to reach the phone.
		time.Sleep(time.Second)
		ctx, cancel := context.WithTimeout(context.Background(), 2*ConnectTimeout)
		defer cancel()
		err := m.NM.Connect(ctx, ssid, psk, ConnectTimeout)
		m.mu.Lock()
		m.joining = ""
		if err != nil {
			m.lastErr = err.Error()
		}
		m.mu.Unlock()
		if err != nil {
			m.Log.Warn("join failed", "ssid", ssid, "err", err)
		} else {
			m.Log.Info("joined network", "ssid", ssid)
		}
		m.Watcher.Refresh(ctx)
	}()
}

// StartHotspot asks the watcher to bring the hotspot up now.
func (m *Manager) StartHotspot() { m.Watcher.ForceHotspot() }
