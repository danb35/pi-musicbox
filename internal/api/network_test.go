package api

import (
	"context"
	"errors"
	"sync"
	"testing"

	"forgejo.familybrown.org/dan/pi-musicbox/internal/netwatch"
)

type fakeNet struct {
	mu      sync.Mutex
	joined  []string
	forgot  []string
	hotspot netwatch.HotspotConfig
	forced  int
}

func (f *fakeNet) Status() netwatch.Status {
	return netwatch.Status{Mode: netwatch.ModeClient, SSID: "Home", Signal: 70}
}
func (f *fakeNet) Joining() (string, string) { return "", "" }
func (f *fakeNet) Known(context.Context) ([]netwatch.Known, error) {
	return []netwatch.Known{{Name: "Home", SSID: "Home"}}, nil
}
func (f *fakeNet) Scan(context.Context) (netwatch.ScanResult, error) {
	return netwatch.ScanResult{Networks: []netwatch.Network{{SSID: "Home", Signal: 70, InUse: true}}}, nil
}
func (f *fakeNet) Forget(_ context.Context, n string) error {
	if n == netwatch.HotspotConnection {
		return errors.New("the setup hotspot can't be forgotten")
	}
	f.mu.Lock()
	f.forgot = append(f.forgot, n)
	f.mu.Unlock()
	return nil
}
func (f *fakeNet) Join(ssid, psk string) {
	f.mu.Lock()
	f.joined = append(f.joined, ssid+"/"+psk)
	f.mu.Unlock()
}
func (f *fakeNet) Hotspot(context.Context) netwatch.HotspotConfig {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hotspot
}
func (f *fakeNet) SetHotspot(_ context.Context, h netwatch.HotspotConfig) error {
	f.mu.Lock()
	f.hotspot = h
	f.mu.Unlock()
	return nil
}
func (f *fakeNet) StartHotspot() { f.mu.Lock(); f.forced++; f.mu.Unlock() }

func TestWifiEndpoints(t *testing.T) {
	e := newEnv(t)
	n := &fakeNet{hotspot: netwatch.HotspotConfig{SSID: "MusicBox-5978", PSK: "musicbox"}}
	e.srv.Net = n

	var wj wifiJSON
	if code := e.do("GET", "/api/wifi", nil, &wj); code != 200 || wj.Status.SSID != "Home" || wj.Hotspot.PSK != "musicbox" || len(wj.Known) != 1 {
		t.Fatalf("wifi: %d %+v", code, wj)
	}
	if code := e.do("POST", "/api/wifi/connect", map[string]string{"ssid": "Cafe", "psk": "short"}, nil); code != 400 {
		t.Errorf("short psk: %d", code)
	}
	if code := e.do("POST", "/api/wifi/connect", map[string]string{"ssid": "Cafe", "psk": "longenough"}, nil); code != 202 || n.joined[0] != "Cafe/longenough" {
		t.Errorf("connect: %d %v", code, n.joined)
	}
	if code := e.do("POST", "/api/wifi/connect", map[string]string{"ssid": "Open Net"}, nil); code != 202 {
		t.Errorf("open network: %d", code)
	}
	if code := e.do("DELETE", "/api/wifi/known/Old%20Net", nil, nil); code != 204 || n.forgot[0] != "Old Net" {
		t.Errorf("forget: %d %v", code, n.forgot)
	}
	if code := e.do("DELETE", "/api/wifi/known/musicbox-hotspot", nil, nil); code != 400 {
		t.Errorf("forget hotspot: %d", code)
	}
	if code := e.do("PUT", "/api/wifi/hotspot", map[string]string{"ssid": "Yard", "psk": "1234567"}, nil); code != 400 {
		t.Errorf("short hotspot psk: %d", code)
	}
	if code := e.do("PUT", "/api/wifi/hotspot", map[string]string{"ssid": "Yard", "psk": "12345678"}, nil); code != 200 || n.hotspot.SSID != "Yard" {
		t.Errorf("hotspot: %d %+v", code, n.hotspot)
	}
	if code := e.do("POST", "/api/wifi/hotspot/start", nil, nil); code != 202 || n.forced != 1 {
		t.Errorf("force: %d %d", code, n.forced)
	}
	var st statusJSON
	e.do("GET", "/api/status", nil, &st)
	if st.Wifi == nil || st.Wifi.Mode != netwatch.ModeClient {
		t.Errorf("status wifi: %+v", st.Wifi)
	}
}

func TestWifiDisabled(t *testing.T) {
	e := newEnv(t)
	if code := e.do("GET", "/api/wifi", nil, nil); code != 501 {
		t.Errorf("no network manager: %d", code)
	}
}

func TestHostname(t *testing.T) {
	e := newEnv(t)
	name := "music"
	e.srv.Hostname = func() string { return name }
	e.srv.SetHostname = func(_ context.Context, n string) error { name = n; return nil }
	if code := e.do("PUT", "/api/system/hostname", map[string]string{"hostname": "Front Yard"}, nil); code != 400 {
		t.Errorf("invalid name: %d", code)
	}
	if code := e.do("PUT", "/api/system/hostname", map[string]string{"hostname": "front-yard"}, nil); code != 200 || name != "front-yard" {
		t.Errorf("rename: %d %s", code, name)
	}
	var sys systemJSON
	e.do("GET", "/api/system", nil, &sys)
	if sys.Hostname != "front-yard" {
		t.Errorf("system hostname %q", sys.Hostname)
	}
}

func TestReadOnlyBlocksSystemChanges(t *testing.T) {
	e := newEnv(t)
	n := &fakeNet{hotspot: netwatch.HotspotConfig{SSID: "MusicBox-5978", PSK: "musicbox"}}
	e.srv.Net = n
	e.srv.Outputs = &fakeOutputs{def: "dac"}
	e.srv.BT = &fakeBluetooth{}
	ro, next := true, true
	sep := true
	e.srv.ReadOnly = &ReadOnly{Now: func() bool { return ro }, Next: func() bool { return next },
		DataSeparate: func() bool { return sep },
		Set:          func(_ context.Context, on bool) error { next = on; return nil }}
	e.srv.SetHostname = func(context.Context, string) error { return nil }
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"POST", "/api/wifi/connect", map[string]string{"ssid": "Cafe", "psk": "longenough"}},
		{"DELETE", "/api/wifi/known/Home", nil},
		{"PUT", "/api/system/hostname", map[string]string{"hostname": "yard"}},
		{"POST", "/api/bluetooth/AA:BB:CC:DD:EE:FF/pair", nil},
		{"DELETE", "/api/bluetooth/AA:BB:CC:DD:EE:FF", nil},
	} {
		var body map[string]any
		if code := e.do(c.method, c.path, c.body, &body); code != 409 || body["read_only"] != true {
			t.Errorf("%s %s: %d %v", c.method, c.path, code, body)
		}
	}
	if len(n.joined) != 0 || len(n.forgot) != 0 {
		t.Error("a blocked change went through")
	}
	// Things kept in /data still work.
	if code := e.do("POST", "/api/schedules", evening("Evening", 17), nil); code != 201 {
		t.Errorf("schedule in read-only mode: %d", code)
	}
	if code := e.do("PUT", "/api/wifi/hotspot", map[string]string{"ssid": "Yard", "psk": "12345678"}, nil); code != 200 {
		t.Errorf("hotspot settings live in the database: %d", code)
	}
	var sys systemJSON
	e.do("PUT", "/api/system/readonly", map[string]bool{"enabled": false}, &sys.ReadOnly)
	if sys.ReadOnly == nil || !sys.ReadOnly.Now || sys.ReadOnly.Next {
		t.Errorf("switch off for next boot: %+v", sys.ReadOnly)
	}
	// Without a separate /data, it won't turn on.
	sep = false
	if code := e.do("PUT", "/api/system/readonly", map[string]bool{"enabled": true}, nil); code != 409 || next {
		t.Errorf("enabled without a /data partition: %d next=%v", code, next)
	}
	ro = false
	if code := e.do("PUT", "/api/system/hostname", map[string]string{"hostname": "yard"}, nil); code != 200 {
		t.Errorf("after read-only ends: %d", code)
	}
}
