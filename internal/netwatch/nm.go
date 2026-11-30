// Package netwatch manages Wi-Fi through NetworkManager (DESIGN.md §8):
// known networks, scanning, joining safely, and the setup hotspot that
// comes up when no known network works.
//
// It drives nmcli rather than NetworkManager's D-Bus API directly: nmcli is
// NM's own, stable client, and its terse output is easy to parse and test.
// Permissions come from the polkit rule for the musicbox user.
package netwatch

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"
)

// HotspotConnection is the NM profile name of the setup hotspot.
const HotspotConnection = "musicbox-hotspot"

// HotspotAddr is the Pi's address on the hotspot (NM's shared default).
const HotspotAddr = "10.42.0.1"

// Runner runs a command and returns its stdout. Tests replace it.
type Runner func(ctx context.Context, name string, args ...string) ([]byte, error)

func execRunner(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return out, fmt.Errorf("%s %s: %s", name, args[0], strings.TrimPrefix(msg, "Error: "))
	}
	return out, nil
}

// NM is a NetworkManager client for one Wi-Fi interface.
type NM struct {
	Iface string // e.g. wlan0
	Run   Runner
	IW    string // path to iw, for counting hotspot clients

	NoSettle bool // skip TryKnown's pauses (tests)
}

// NewNM returns a client using the real nmcli.
func NewNM(iface string) *NM {
	return &NM{Iface: iface, Run: execRunner, IW: "/usr/sbin/iw"}
}

func (n *NM) nmcli(ctx context.Context, args ...string) ([]byte, error) {
	return n.Run(ctx, "nmcli", args...)
}

// splitTerse splits one line of nmcli -t output on unescaped colons and
// removes nmcli's backslash escapes (SSIDs may contain ':' and '\').
func splitTerse(line string) []string {
	var out []string
	var cur strings.Builder
	esc := false
	for _, r := range line {
		switch {
		case esc:
			cur.WriteRune(r)
			esc = false
		case r == '\\':
			esc = true
		case r == ':':
			out = append(out, cur.String())
			cur.Reset()
		default:
			cur.WriteRune(r)
		}
	}
	return append(out, cur.String())
}

func lines(b []byte) []string {
	var out []string
	for _, l := range strings.Split(strings.TrimRight(string(b), "\n"), "\n") {
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}

// Mode is what the Wi-Fi interface is doing.
type Mode string

const (
	ModeClient       Mode = "client"       // joined a network
	ModeHotspot      Mode = "hotspot"      // running the setup hotspot
	ModeConnecting   Mode = "connecting"   // joining something
	ModeDisconnected Mode = "disconnected" // neither
)

// Status is the interface's current state.
type Status struct {
	Mode       Mode   `json:"mode"`
	Connection string `json:"connection,omitempty"` // NM profile name
	SSID       string `json:"ssid,omitempty"`
	Signal     int    `json:"signal,omitempty"` // 0–100
	IP         string `json:"ip,omitempty"`
}

// Status reports what wlan0 is doing.
func (n *NM) Status(ctx context.Context) (Status, error) {
	out, err := n.nmcli(ctx, "-t", "-f", "GENERAL.STATE,GENERAL.CONNECTION,IP4.ADDRESS", "device", "show", n.Iface)
	if err != nil {
		return Status{}, err
	}
	var st Status
	state := 0
	for _, l := range lines(out) {
		k, v, _ := strings.Cut(l, ":")
		switch {
		case k == "GENERAL.STATE":
			state, _ = strconv.Atoi(strings.Fields(v + " 0")[0])
		case k == "GENERAL.CONNECTION":
			st.Connection = v
		case strings.HasPrefix(k, "IP4.ADDRESS") && st.IP == "":
			st.IP, _, _ = strings.Cut(v, "/")
		}
	}
	// NM device states: 100 activated; 40–90 in progress.
	switch {
	case state == 100 && st.Connection == HotspotConnection:
		st.Mode = ModeHotspot
	case state == 100:
		st.Mode = ModeClient
	case state >= 40 && state < 100:
		st.Mode = ModeConnecting
	default:
		st.Mode = ModeDisconnected
	}
	if st.Mode == ModeClient || st.Mode == ModeHotspot {
		if ssid, err := n.ssidOf(ctx, st.Connection); err == nil {
			st.SSID = ssid
		}
	}
	if st.Mode == ModeClient {
		if nets, err := n.scan(ctx, "no"); err == nil {
			for _, w := range nets {
				if w.InUse {
					st.Signal = w.Signal
				}
			}
		}
	}
	return st, nil
}

func (n *NM) ssidOf(ctx context.Context, conn string) (string, error) {
	out, err := n.nmcli(ctx, "-t", "-g", "802-11-wireless.ssid", "connection", "show", conn)
	return strings.TrimSpace(string(out)), err
}

// Known is a saved Wi-Fi network (an NM profile).
type Known struct {
	Name     string `json:"name"` // NM profile name
	UUID     string `json:"uuid"`
	SSID     string `json:"ssid"`
	Priority int    `json:"priority"`
}

// Known lists saved Wi-Fi networks, highest priority first, excluding the
// hotspot.
func (n *NM) Known(ctx context.Context) ([]Known, error) {
	out, err := n.nmcli(ctx, "-t", "-f", "NAME,UUID,TYPE,AUTOCONNECT-PRIORITY", "connection", "show")
	if err != nil {
		return nil, err
	}
	known := []Known{}
	for _, l := range lines(out) {
		f := splitTerse(l)
		if len(f) < 4 || f[2] != "802-11-wireless" || f[0] == HotspotConnection {
			continue
		}
		k := Known{Name: f[0], UUID: f[1]}
		k.Priority, _ = strconv.Atoi(f[3])
		if ssid, err := n.ssidOf(ctx, k.UUID); err == nil {
			k.SSID = ssid
		}
		known = append(known, k)
	}
	slices.SortStableFunc(known, func(a, b Known) int { return b.Priority - a.Priority })
	return known, nil
}

// Network is a Wi-Fi network in range.
type Network struct {
	SSID     string `json:"ssid"`
	Signal   int    `json:"signal"`
	Security string `json:"security"` // "" = open
	InUse    bool   `json:"in_use"`
}

// Scan lists networks in range, strongest first, one entry per SSID.
// Hidden networks are left out.
func (n *NM) Scan(ctx context.Context) ([]Network, error) { return n.scan(ctx, "yes") }

func (n *NM) scan(ctx context.Context, rescan string) ([]Network, error) {
	out, err := n.nmcli(ctx, "-t", "-f", "IN-USE,SSID,SIGNAL,SECURITY", "device", "wifi", "list", "ifname", n.Iface, "--rescan", rescan)
	if err != nil {
		return nil, err
	}
	best := map[string]Network{}
	for _, l := range lines(out) {
		f := splitTerse(l)
		if len(f) < 4 || f[1] == "" {
			continue
		}
		w := Network{SSID: f[1], Security: strings.TrimSpace(f[3]), InUse: f[0] == "*"}
		w.Signal, _ = strconv.Atoi(f[2])
		if old, ok := best[w.SSID]; ok {
			w.InUse = w.InUse || old.InUse
			if old.Signal > w.Signal {
				w.Signal = old.Signal
			}
		}
		best[w.SSID] = w
	}
	nets := make([]Network, 0, len(best))
	for _, w := range best {
		nets = append(nets, w)
	}
	slices.SortFunc(nets, func(a, b Network) int {
		if a.Signal != b.Signal {
			return b.Signal - a.Signal
		}
		return strings.Compare(a.SSID, b.SSID)
	})
	return nets, nil
}

// Connect joins ssid (psk "" for an open network), creating or updating
// its profile, and waits up to timeout. On failure it brings back whatever
// was active before (or nothing; the watcher then falls back to the
// hotspot) and removes a profile it had just created, so a mistyped
// password doesn't linger (§8.2 step 5).
func (n *NM) Connect(ctx context.Context, ssid, psk string, timeout time.Duration) error {
	if ssid == "" {
		return errors.New("network name is required")
	}
	if psk != "" && (len(psk) < 8 || len(psk) > 63) {
		return errors.New("Wi-Fi passwords are 8–63 characters")
	}
	prev, _ := n.Status(ctx)
	known, err := n.Known(ctx)
	if err != nil {
		return err
	}
	var existing *Known
	for i := range known {
		if known[i].SSID == ssid {
			existing = &known[i]
			break
		}
	}
	wait := strconv.Itoa(int(timeout / time.Second))
	if existing != nil && psk != "" {
		if _, err := n.nmcli(ctx, "connection", "modify", existing.UUID,
			"wifi-sec.key-mgmt", "wpa-psk", "wifi-sec.psk", psk); err != nil {
			return err
		}
	}
	if existing != nil {
		_, err = n.nmcli(ctx, "--wait", wait, "connection", "up", existing.UUID, "ifname", n.Iface)
	} else {
		args := []string{"--wait", wait, "device", "wifi", "connect", ssid, "ifname", n.Iface}
		if psk != "" {
			args = append(args, "password", psk)
		}
		_, err = n.nmcli(ctx, args...)
	}
	if err == nil {
		return nil
	}
	// Undo: drop a new profile, and restore the previous connection.
	if existing == nil {
		if k, kerr := n.Known(ctx); kerr == nil {
			for _, x := range k {
				if x.SSID == ssid {
					n.nmcli(ctx, "connection", "delete", x.UUID)
				}
			}
		}
	}
	if prev.Connection != "" && (prev.Mode == ModeClient || prev.Mode == ModeHotspot) {
		n.nmcli(ctx, "--wait", wait, "connection", "up", "id", prev.Connection, "ifname", n.Iface)
	}
	return fmt.Errorf("couldn't join %q: %w", ssid, err)
}

// Forget deletes a saved network by profile name or UUID.
func (n *NM) Forget(ctx context.Context, nameOrUUID string) error {
	if nameOrUUID == HotspotConnection {
		return errors.New("the setup hotspot can't be forgotten")
	}
	_, err := n.nmcli(ctx, "connection", "delete", nameOrUUID)
	return err
}

// SetPriority sets a saved network's autoconnect priority (higher wins).
func (n *NM) SetPriority(ctx context.Context, nameOrUUID string, prio int) error {
	_, err := n.nmcli(ctx, "connection", "modify", nameOrUUID, "connection.autoconnect-priority", strconv.Itoa(prio))
	return err
}

// HotspotConfig is the setup hotspot's name and password.
type HotspotConfig struct {
	SSID string `json:"ssid"`
	PSK  string `json:"psk"`
}

// DefaultHotspotPSK is the documented default hotspot password (DESIGN.md
// §8.2). It can be changed in Settings.
const DefaultHotspotPSK = "musicbox"

// DefaultHotspotSSID returns "MusicBox-XXXX" from the last four hex
// digits of the interface's MAC address.
func DefaultHotspotSSID(iface string) string {
	b, err := os.ReadFile("/sys/class/net/" + iface + "/address")
	mac := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(string(b)), ":", ""))
	if err != nil || len(mac) < 4 {
		return "MusicBox"
	}
	return "MusicBox-" + mac[len(mac)-4:]
}

// Validate checks a hotspot config.
func (h HotspotConfig) Validate() error {
	if h.SSID == "" || len(h.SSID) > 32 {
		return errors.New("hotspot name must be 1–32 characters")
	}
	if len(h.PSK) < 8 || len(h.PSK) > 63 {
		return errors.New("hotspot password must be 8–63 characters")
	}
	return nil
}

// EnsureHotspot creates or updates the hotspot profile: WPA2 (CCMP only,
// which brcmfmac's AP mode needs), 2.4 GHz, NM's shared IPv4 with DHCP at
// 10.42.0.1, never autoconnected (the watcher decides).
func (n *NM) EnsureHotspot(ctx context.Context, h HotspotConfig) error {
	if err := h.Validate(); err != nil {
		return err
	}
	props := []string{
		"connection.autoconnect", "no",
		"802-11-wireless.ssid", h.SSID,
		"802-11-wireless.mode", "ap",
		"802-11-wireless.band", "bg",
		"ipv4.method", "shared",
		"ipv4.addresses", HotspotAddr + "/24",
		"ipv6.method", "disabled",
		"wifi-sec.key-mgmt", "wpa-psk",
		"wifi-sec.proto", "rsn",
		"wifi-sec.pairwise", "ccmp",
		"wifi-sec.group", "ccmp",
		// brcmfmac's AP mode fails WPA2 handshakes with protected
		// management frames enabled (#16).
		"wifi-sec.pmf", "disable",
		"wifi-sec.psk", h.PSK,
	}
	if _, err := n.ssidOf(ctx, HotspotConnection); err == nil {
		_, err := n.nmcli(ctx, append([]string{"connection", "modify", HotspotConnection}, props...)...)
		return err
	}
	args := append([]string{"connection", "add", "type", "wifi", "ifname", n.Iface, "con-name", HotspotConnection}, props...)
	_, err := n.nmcli(ctx, args...)
	return err
}

// StartHotspot brings the hotspot up (taking wlan0 off any network).
func (n *NM) StartHotspot(ctx context.Context) error {
	_, err := n.nmcli(ctx, "--wait", "20", "connection", "up", "id", HotspotConnection, "ifname", n.Iface)
	return err
}

// TryKnown takes the hotspot down and brings up the saved networks in
// priority order until one connects, each with up to timeout. The radio
// gets a moment to leave AP mode and a fresh scan first; asking NM straight
// away fails within seconds because nothing has been scanned yet.
func (n *NM) TryKnown(ctx context.Context, timeout time.Duration) error {
	known, err := n.Known(ctx)
	if err != nil {
		return err
	}
	if len(known) == 0 {
		return errors.New("no saved networks")
	}
	if _, err := n.nmcli(ctx, "connection", "down", "id", HotspotConnection); err != nil {
		return fmt.Errorf("taking the hotspot down: %w", err)
	}
	pause := func(d time.Duration) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(d * n.settle()):
		}
		return nil
	}
	if err := pause(2 * time.Second); err != nil {
		return err
	}
	n.nmcli(ctx, "device", "wifi", "rescan", "ifname", n.Iface) // best effort
	if err := pause(4 * time.Second); err != nil {
		return err
	}
	wait := strconv.Itoa(int(timeout / time.Second))
	var errs []error
	for _, k := range known {
		if _, err := n.nmcli(ctx, "--wait", wait, "connection", "up", k.UUID, "ifname", n.Iface); err == nil {
			return nil
		} else {
			errs = append(errs, fmt.Errorf("%s: %w", k.SSID, err))
		}
	}
	return errors.Join(errs...)
}

// settle scales TryKnown's pauses; NoSettle (tests) makes them zero.
func (n *NM) settle() time.Duration {
	if n.NoSettle {
		return 0
	}
	return 1
}

// HotspotClients counts devices that have joined the hotspot. Stations
// that are only trying (e.g. a phone retrying a wrong password) aren't
// authorized and don't count; otherwise they'd keep the box on the
// hotspot forever.
func (n *NM) HotspotClients(ctx context.Context) (int, error) {
	out, err := n.Run(ctx, n.IW, "dev", n.Iface, "station", "dump")
	if err != nil {
		return 0, err
	}
	count := 0
	for _, l := range strings.Split(string(out), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(l), ":")
		if ok && k == "authorized" && strings.TrimSpace(v) == "yes" {
			count++
		}
	}
	return count, nil
}
