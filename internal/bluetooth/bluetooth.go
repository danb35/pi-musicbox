// Package bluetooth pairs and connects Bluetooth speakers through BlueZ's
// D-Bus API (DESIGN.md §12). Audio itself goes through BlueALSA, which MPD
// reaches as an ALSA device.
package bluetooth

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	bluez        = "org.bluez"
	ifaceAdapter = "org.bluez.Adapter1"
	ifaceDevice  = "org.bluez.Device1"
	ifaceAgentMg = "org.bluez.AgentManager1"
	ifaceAgent   = "org.bluez.Agent1"
	agentPath    = dbus.ObjectPath("/musicbox/agent")
	// A2DP sink: the device plays audio we send it.
	uuidA2DPSink = "0000110b-0000-1000-8000-00805f9b34fb"
)

// Device is a Bluetooth device BlueZ knows about.
type Device struct {
	Address   string `json:"address"`
	Name      string `json:"name"`
	Paired    bool   `json:"paired"`
	Trusted   bool   `json:"trusted"`
	Connected bool   `json:"connected"`
	RSSI      int16  `json:"rssi,omitempty"` // only while discovering
	Speaker   bool   `json:"speaker"`        // offers A2DP sink
}

// Client talks to BlueZ on the system bus.
type Client struct {
	conn    *dbus.Conn
	adapter dbus.ObjectPath
}

// ErrNoAdapter means there's no Bluetooth adapter.
var ErrNoAdapter = errors.New("no Bluetooth adapter")

// New connects to BlueZ, finds the first adapter, and registers a pairing
// agent that accepts without user input (speakers have no keypad). It
// doesn't power the radio on: Bluetooth stays off until it's used (§9.6).
func New() (*Client, error) {
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		return nil, err
	}
	c := &Client{conn: conn}
	objs, err := c.objects()
	if err != nil {
		conn.Close()
		return nil, err
	}
	for path, ifaces := range objs {
		if _, ok := ifaces[ifaceAdapter]; ok {
			if c.adapter == "" || path < c.adapter {
				c.adapter = path
			}
		}
	}
	if c.adapter == "" {
		conn.Close()
		return nil, ErrNoAdapter
	}
	if err := c.registerAgent(); err != nil {
		conn.Close()
		return nil, fmt.Errorf("registering pairing agent: %w", err)
	}
	return c, nil
}

// Powered reports whether the radio is on.
func (c *Client) Powered() bool {
	v, err := c.conn.Object(bluez, c.adapter).GetProperty(ifaceAdapter + ".Powered")
	return err == nil && boolv(v)
}

// Enable unblocks the radio (Pi OS soft-blocks it by default) and powers
// the adapter on.
func (c *Client) Enable(ctx context.Context) error {
	if c.Powered() {
		return nil
	}
	if err := setBlocked(false); err != nil {
		return fmt.Errorf("unblocking Bluetooth: %w", err)
	}
	var err error
	for i := 0; i < 10; i++ { // the adapter takes a moment after unblocking
		if err = c.conn.Object(bluez, c.adapter).SetProperty(ifaceAdapter+".Powered", dbus.MakeVariant(true)); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
	}
	return fmt.Errorf("powering on Bluetooth: %w", err)
}

// Disable powers the adapter off and blocks the radio, saving power when
// no speaker is paired (§9.6).
func (c *Client) Disable() error {
	c.conn.Object(bluez, c.adapter).SetProperty(ifaceAdapter+".Powered", dbus.MakeVariant(false))
	return setBlocked(true)
}

// Close disconnects from the bus.
func (c *Client) Close() error { return c.conn.Close() }

type managed map[dbus.ObjectPath]map[string]map[string]dbus.Variant

func (c *Client) objects() (managed, error) {
	var out managed
	err := c.conn.Object(bluez, "/").Call("org.freedesktop.DBus.ObjectManager.GetManagedObjects", 0).Store(&out)
	return out, err
}

func str(v dbus.Variant) string { s, _ := v.Value().(string); return s }
func boolv(v dbus.Variant) bool { b, _ := v.Value().(bool); return b }

// Devices lists known devices under the adapter, speakers first, then by
// name.
func (c *Client) Devices(ctx context.Context) ([]Device, error) {
	objs, err := c.objects()
	if err != nil {
		return nil, err
	}
	var out []Device
	prefix := string(c.adapter) + "/"
	for path, ifaces := range objs {
		props, ok := ifaces[ifaceDevice]
		if !ok || !strings.HasPrefix(string(path), prefix) {
			continue
		}
		d := Device{
			Address:   str(props["Address"]),
			Name:      str(props["Alias"]),
			Paired:    boolv(props["Paired"]),
			Trusted:   boolv(props["Trusted"]),
			Connected: boolv(props["Connected"]),
		}
		if d.Name == "" {
			d.Name = str(props["Name"])
		}
		if r, ok := props["RSSI"].Value().(int16); ok {
			d.RSSI = r
		}
		if uuids, ok := props["UUIDs"].Value().([]string); ok {
			for _, u := range uuids {
				if strings.EqualFold(u, uuidA2DPSink) {
					d.Speaker = true
				}
			}
		}
		// Class of device: major class 0x04 = audio/video.
		if cls, ok := props["Class"].Value().(uint32); ok && (cls>>8)&0x1f == 0x04 {
			d.Speaker = true
		}
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Speaker != out[j].Speaker {
			return out[i].Speaker
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

// Speakers lists paired speakers (the ones that become outputs).
func (c *Client) Speakers(ctx context.Context) ([]Device, error) {
	all, err := c.Devices(ctx)
	if err != nil {
		return nil, err
	}
	var out []Device
	for _, d := range all {
		if d.Paired && d.Speaker {
			out = append(out, d)
		}
	}
	return out, nil
}

// Scan discovers nearby classic-Bluetooth devices for d.
func (c *Client) Scan(ctx context.Context, d time.Duration) error {
	if err := c.Enable(ctx); err != nil {
		return err
	}
	a := c.conn.Object(bluez, c.adapter)
	filter := map[string]dbus.Variant{"Transport": dbus.MakeVariant("bredr")}
	a.CallWithContext(ctx, ifaceAdapter+".SetDiscoveryFilter", 0, filter)
	if err := a.CallWithContext(ctx, ifaceAdapter+".StartDiscovery", 0).Err; err != nil &&
		!strings.Contains(err.Error(), "InProgress") {
		return err
	}
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
	a.Call(ifaceAdapter+".StopDiscovery", 0)
	return ctx.Err()
}

func devPath(adapter dbus.ObjectPath, mac string) dbus.ObjectPath {
	return dbus.ObjectPath(string(adapter) + "/dev_" + strings.ReplaceAll(strings.ToUpper(mac), ":", "_"))
}

// Pair pairs with, trusts (so it reconnects at boot) and connects to mac.
func (c *Client) Pair(ctx context.Context, mac string) error {
	if err := c.Enable(ctx); err != nil {
		return err
	}
	dev := c.conn.Object(bluez, devPath(c.adapter, mac))
	paired, _ := dev.GetProperty(ifaceDevice + ".Paired")
	if !boolv(paired) {
		if err := dev.CallWithContext(ctx, ifaceDevice+".Pair", 0).Err; err != nil &&
			!strings.Contains(err.Error(), "AlreadyExists") {
			return fmt.Errorf("pairing: %w", err)
		}
	}
	if err := dev.SetProperty(ifaceDevice+".Trusted", dbus.MakeVariant(true)); err != nil {
		return fmt.Errorf("trusting: %w", err)
	}
	return c.Connect(ctx, mac)
}

// Connect connects to a paired device.
func (c *Client) Connect(ctx context.Context, mac string) error {
	if err := c.Enable(ctx); err != nil {
		return err
	}
	err := c.conn.Object(bluez, devPath(c.adapter, mac)).CallWithContext(ctx, ifaceDevice+".Connect", 0).Err
	if err != nil && !strings.Contains(err.Error(), "AlreadyConnected") {
		return fmt.Errorf("connecting: %w", err)
	}
	return nil
}

// Connected reports whether mac is connected.
func (c *Client) Connected(mac string) bool {
	v, err := c.conn.Object(bluez, devPath(c.adapter, mac)).GetProperty(ifaceDevice + ".Connected")
	return err == nil && boolv(v)
}

// Remove unpairs and forgets mac, and turns Bluetooth off if that was
// the last paired speaker.
func (c *Client) Remove(ctx context.Context, mac string) error {
	if err := c.conn.Object(bluez, c.adapter).CallWithContext(ctx, ifaceAdapter+".RemoveDevice", 0, devPath(c.adapter, mac)).Err; err != nil {
		return err
	}
	if sp, err := c.Speakers(ctx); err == nil && len(sp) == 0 {
		return c.Disable()
	}
	return nil
}

// agent accepts every pairing request: the speakers this is for have no
// display or keypad ("just works" pairing), and only someone using the UI
// can start a pairing.
type agent struct{}

func (agent) Release() *dbus.Error                                       { return nil }
func (agent) RequestPinCode(dbus.ObjectPath) (string, *dbus.Error)       { return "0000", nil }
func (agent) DisplayPinCode(dbus.ObjectPath, string) *dbus.Error         { return nil }
func (agent) RequestPasskey(dbus.ObjectPath) (uint32, *dbus.Error)       { return 0, nil }
func (agent) DisplayPasskey(dbus.ObjectPath, uint32, uint16) *dbus.Error { return nil }
func (agent) RequestConfirmation(dbus.ObjectPath, uint32) *dbus.Error    { return nil }
func (agent) RequestAuthorization(dbus.ObjectPath) *dbus.Error           { return nil }
func (agent) AuthorizeService(dbus.ObjectPath, string) *dbus.Error       { return nil }
func (agent) Cancel() *dbus.Error                                        { return nil }

func (c *Client) registerAgent() error {
	if err := c.conn.Export(agent{}, agentPath, ifaceAgent); err != nil {
		return err
	}
	mgr := c.conn.Object(bluez, "/org/bluez")
	if err := mgr.Call(ifaceAgentMg+".RegisterAgent", 0, agentPath, "NoInputNoOutput").Err; err != nil &&
		!strings.Contains(err.Error(), "AlreadyExists") {
		return err
	}
	return mgr.Call(ifaceAgentMg+".RequestDefaultAgent", 0, agentPath).Err
}
