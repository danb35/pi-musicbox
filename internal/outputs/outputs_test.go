package outputs

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"forgejo.familybrown.org/dan/pi-musicbox/internal/bluetooth"
)

const zeroCards = ` 0 [sndrpihifiberry]: RPi-simple - snd_rpi_hifiberry_dac
                      snd_rpi_hifiberry_dac
`

const pi4Cards = ` 0 [Headphones     ]: bcm2835_headpho - bcm2835 Headphones
                      bcm2835 Headphones
 1 [vc4hdmi0       ]: vc4-hdmi - vc4-hdmi-0
                      vc4-hdmi-0
 2 [vc4hdmi1       ]: vc4-hdmi - vc4-hdmi-1
                      vc4-hdmi-1
 3 [Device         ]: USB-Audio - USB Audio Device
                      GeneralPlus USB Audio Device at usb-0000:01:00.0-1.3, full speed
`

func TestParseAndClassify(t *testing.T) {
	outs := FromCards(ParseCards(zeroCards))
	if len(outs) != 1 || outs[0].ID != DAC || outs[0].Device != "plughw:CARD=sndrpihifiberry,DEV=0" {
		t.Fatalf("zero: %+v", outs)
	}
	outs = FromCards(ParseCards(pi4Cards))
	got := ids(outs)
	if got != "headphones, hdmi, usb:Device" {
		t.Errorf("pi4: %s", got)
	}
	if outs[2].Name != "USB: USB Audio Device" {
		t.Errorf("usb name %q", outs[2].Name)
	}
}

func TestRender(t *testing.T) {
	bt, _ := Bluetooth("aa:bb:cc:dd:ee:ff", "JBL Flip", false)
	text := Render(append(FromCards(ParseCards(zeroCards)), bt))
	for _, want := range []string{
		`name        "dac"`, `device      "plughw:CARD=sndrpihifiberry,DEV=0"`, `always_on   "yes"`,
		`name        "bt:AA:BB:CC:DD:EE:FF"`, `device      "bluealsa:DEV=AA:BB:CC:DD:EE:FF,PROFILE=a2dp"`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %s in:\n%s", want, text)
		}
	}
	if strings.Count(text, "always_on") != 1 {
		t.Error("only the DAC should be always_on")
	}
	if strings.Index(text, `"dac"`) > strings.Index(text, `"bt:`) {
		t.Error("DAC should come first")
	}
	if _, err := Bluetooth("not a mac", "x", false); err == nil {
		t.Error("bad MAC accepted")
	}
	if strings.Contains(Render([]Output{{ID: `x"y`, Device: "d"}}), `x"y`) {
		t.Error("unsafe ID rendered")
	}
}

type fakeBT struct {
	devs      []bluetooth.Device
	connectOK bool
	connects  int
}

func (f *fakeBT) Speakers(context.Context) ([]bluetooth.Device, error) { return f.devs, nil }
func (f *fakeBT) Connect(context.Context, string) error {
	f.connects++
	if !f.connectOK {
		return errors.New("Page Timeout")
	}
	return nil
}

func newManager(t *testing.T, cards string, bt Speakers) (*Manager, *int, *bool) {
	restarts, busy := 0, false
	m := &Manager{
		Path:       filepath.Join(t.TempDir(), "outputs.conf"),
		ReadCards:  func() (string, error) { return cards, nil },
		RestartMPD: func(context.Context) error { restarts++; return nil },
		Busy:       func(context.Context) bool { return busy },
		Log:        slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	if bt != nil {
		m.BT = bt
	}
	return m, &restarts, &busy
}

func TestRefreshWritesAndDefersRestartWhilePlaying(t *testing.T) {
	m, restarts, busy := newManager(t, zeroCards, nil)
	ctx := context.Background()
	*busy = true
	if err := m.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(m.Path); !strings.Contains(string(b), `"dac"`) {
		t.Fatalf("file: %s", b)
	}
	if *restarts != 0 || !m.Pending() {
		t.Fatal("restarted MPD while playing")
	}
	*busy = false
	m.Refresh(ctx)
	if *restarts != 1 || m.Pending() {
		t.Errorf("restarts %d pending %v", *restarts, m.Pending())
	}
	m.Refresh(ctx)
	if *restarts != 1 {
		t.Error("restarted with nothing changed")
	}
}

func TestResolve(t *testing.T) {
	bt := &fakeBT{devs: []bluetooth.Device{{Address: "AA:BB:CC:DD:EE:FF", Name: "Yard", Paired: true, Speaker: true}}}
	m, _, _ := newManager(t, zeroCards, bt)
	ctx := context.Background()
	m.Refresh(ctx)

	// Speaker off: fallback to the DAC, with a note.
	id, note := m.Resolve(ctx, "bt:AA:BB:CC:DD:EE:FF", "dac")
	if id != DAC || note == "" || bt.connects != 1 {
		t.Errorf("speaker off: %q %q connects %d", id, note, bt.connects)
	}
	// Speaker reachable: connects and uses it.
	bt.connectOK = true
	if id, note := m.Resolve(ctx, "bt:AA:BB:CC:DD:EE:FF", "dac"); id != "bt:AA:BB:CC:DD:EE:FF" || note != "" {
		t.Errorf("speaker on: %q %q", id, note)
	}
	// Unknown output: default.
	if id, _ := m.Resolve(ctx, "usb:Gone", ""); id != DAC {
		t.Errorf("unknown: %q", id)
	}
	if err := m.SetDefault(ctx, "nope"); err == nil {
		t.Error("SetDefault accepted an unknown output")
	}
	// Nothing at all.
	m2, _, _ := newManager(t, "", nil)
	m2.Refresh(ctx)
	if id, _ := m2.Resolve(ctx, "dac", ""); id != "" {
		t.Errorf("no outputs: %q", id)
	}
}

func TestConcurrentRefreshRestartsOnce(t *testing.T) {
	m, _, _ := newManager(t, zeroCards, nil)
	var restarts atomic.Int32
	m.RestartMPD = func(context.Context) error {
		restarts.Add(1)
		time.Sleep(20 * time.Millisecond) // a restart takes a while
		return nil
	}
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); m.Refresh(context.Background()) }()
	}
	wg.Wait()
	if n := restarts.Load(); n != 1 {
		t.Errorf("MPD restarted %d times for one change", n)
	}
}
