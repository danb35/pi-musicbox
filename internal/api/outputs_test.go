package api

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"forgejo.familybrown.org/dan/pi-musicbox/internal/bluetooth"
	"forgejo.familybrown.org/dan/pi-musicbox/internal/mpd"
	"forgejo.familybrown.org/dan/pi-musicbox/internal/outputs"
)

type fakeOutputs struct {
	mu        sync.Mutex
	def       string
	refreshes int
}

func (f *fakeOutputs) List() []outputs.Output {
	return []outputs.Output{
		{ID: "dac", Name: "DAC → amplifier", Kind: outputs.KindDAC, Available: true},
		{ID: "bt:AA:BB:CC:DD:EE:FF", Name: "Bluetooth: Yard", Kind: outputs.KindBluetooth},
	}
}
func (f *fakeOutputs) Default() string { f.mu.Lock(); defer f.mu.Unlock(); return f.def }
func (f *fakeOutputs) SetDefault(_ context.Context, id string) error {
	if id != "dac" && id != "bt:AA:BB:CC:DD:EE:FF" {
		return errors.New("no output")
	}
	f.mu.Lock()
	f.def = id
	f.mu.Unlock()
	return nil
}
func (f *fakeOutputs) Pending() bool { return false }
func (f *fakeOutputs) Refresh(context.Context) error {
	f.mu.Lock()
	f.refreshes++
	f.mu.Unlock()
	return nil
}

type fakeBluetooth struct{ paired []string }

func (f *fakeBluetooth) Devices(context.Context) ([]bluetooth.Device, error) {
	return []bluetooth.Device{{Address: "AA:BB:CC:DD:EE:FF", Name: "Yard", Speaker: true}}, nil
}
func (f *fakeBluetooth) Scan(context.Context, time.Duration) error { return nil }
func (f *fakeBluetooth) Pair(_ context.Context, mac string) error {
	if mac == "11:22:33:44:55:66" {
		return errors.New("Page Timeout")
	}
	f.paired = append(f.paired, mac)
	return nil
}
func (f *fakeBluetooth) Connect(context.Context, string) error { return nil }
func (f *fakeBluetooth) Remove(context.Context, string) error  { return nil }

func TestOutputsEndpoints(t *testing.T) {
	e := newEnv(t)
	fo := &fakeOutputs{def: "dac"}
	e.srv.Outputs = fo
	cur := "hifiberry-dac"
	e.srv.DAC = &DAC{Booted: "hifiberry-dac", Current: func() string { return cur },
		Set: func(_ context.Context, o string) error { cur = o; return nil }}
	e.srv.TestSoundURI = "file:///data/musicbox-mpd/test-sound.wav"

	var oj outputsJSON
	if code := e.do("GET", "/api/outputs", nil, &oj); code != 200 || len(oj.Outputs) != 2 || !oj.Outputs[0].Default || oj.DAC.RebootNeeded {
		t.Fatalf("list: %d %+v", code, oj)
	}
	if code := e.do("PUT", "/api/outputs/default", map[string]string{"id": "usb:nope"}, nil); code != 400 {
		t.Errorf("bad default: %d", code)
	}
	e.do("PUT", "/api/outputs/default", map[string]string{"id": "bt:AA:BB:CC:DD:EE:FF"}, &oj)
	if oj.Default != "bt:AA:BB:CC:DD:EE:FF" {
		t.Errorf("default %q", oj.Default)
	}
	// Manual play goes to the default output.
	e.do("POST", "/api/play", map[string]any{"playlist": "Mix"}, nil)
	if got := e.ctl.plays[0].Output; got != "bt:AA:BB:CC:DD:EE:FF" {
		t.Errorf("manual play output %q", got)
	}
	// Test sound on the DAC.
	if code := e.do("POST", "/api/outputs/test", map[string]string{"id": "dac"}, nil); code != 202 {
		t.Fatalf("test: %d", code)
	}
	p := e.ctl.plays[1]
	if p.Output != "dac" || len(p.Files) != 1 || p.Files[0] != e.srv.TestSoundURI || p.Repeat {
		t.Errorf("test request %+v", p)
	}
	// DAC change → reboot needed.
	if code := e.do("PUT", "/api/outputs/dac", map[string]string{"overlay": "rm -rf"}, nil); code != 400 {
		t.Errorf("bad overlay: %d", code)
	}
	e.do("PUT", "/api/outputs/dac", map[string]string{"overlay": "iqaudio-dacplus"}, &oj)
	if oj.DAC.Current != "iqaudio-dacplus" || !oj.DAC.RebootNeeded {
		t.Errorf("dac %+v", oj.DAC)
	}
}

func TestTestSoundRefusedWhilePlaying(t *testing.T) {
	e := newEnv(t)
	e.srv.Outputs = &fakeOutputs{def: "dac"}
	e.mus.mu.Lock()
	e.mus.volume = 60
	e.mus.mu.Unlock()
	e.srv.Music = playingMusic{e.mus}
	if code := e.do("POST", "/api/outputs/test", map[string]string{}, nil); code != 409 {
		t.Errorf("while playing: %d", code)
	}
}

type playingMusic struct{ *fakeMusic }

func (p playingMusic) Status(ctx context.Context) (st mpd.Status, err error) {
	st, err = p.fakeMusic.Status(ctx)
	st.State = "play"
	return st, err
}

func TestBluetoothEndpoints(t *testing.T) {
	e := newEnv(t)
	fo := &fakeOutputs{def: "dac"}
	fb := &fakeBluetooth{}
	e.srv.Outputs, e.srv.BT = fo, fb
	if code := e.do("POST", "/api/bluetooth/not-a-mac/pair", nil, nil); code != 400 {
		t.Errorf("bad mac: %d", code)
	}
	if code := e.do("POST", "/api/bluetooth/aa:bb:cc:dd:ee:ff/pair", nil, nil); code != 204 || fb.paired[0] != "AA:BB:CC:DD:EE:FF" || fo.refreshes != 1 {
		t.Errorf("pair: %d %v %d", code, fb.paired, fo.refreshes)
	}
	var errBody map[string]string
	if code := e.do("POST", "/api/bluetooth/11:22:33:44:55:66/pair", nil, &errBody); code != 502 || errBody["error"] == "" {
		t.Errorf("failed pair: %d %v", code, errBody)
	}
	var list map[string]any
	if code := e.do("GET", "/api/bluetooth", nil, &list); code != 200 || len(list["devices"].([]any)) != 1 {
		t.Errorf("list: %d %v", code, list)
	}
}
