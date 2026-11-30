package netwatch

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestSplitTerse(t *testing.T) {
	got := splitTerse(`*:Cafe\: Guest\\Net:77:WPA2`)
	want := []string{"*", `Cafe: Guest\Net`, "77", "WPA2"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// fakeNmcli answers nmcli invocations by matching the joined arguments.
type fakeNmcli struct {
	calls   []string
	answers map[string]string // substring of args → stdout
	fail    map[string]error  // substring of args → error
}

func (f *fakeNmcli) run(_ context.Context, name string, args ...string) ([]byte, error) {
	line := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, line)
	for k, err := range f.fail {
		if strings.Contains(line, k) {
			return nil, err
		}
	}
	for k, v := range f.answers {
		if strings.Contains(line, k) {
			return []byte(v), nil
		}
	}
	return nil, nil
}

func (f *fakeNmcli) called(sub string) bool {
	return slices.ContainsFunc(f.calls, func(c string) bool { return strings.Contains(c, sub) })
}

func TestStatusClient(t *testing.T) {
	f := &fakeNmcli{answers: map[string]string{
		"device show wlan0":                            "GENERAL.STATE:100 (connected)\nGENERAL.CONNECTION:Home\nIP4.ADDRESS[1]:192.168.1.157/24\n",
		"-g 802-11-wireless.ssid connection show Home": "Home WiFi\n",
		"device wifi list":                             " :Other:90:WPA2\n*:Home WiFi:71:WPA2\n",
	}}
	n := &NM{Iface: "wlan0", Run: f.run}
	st, err := n.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := Status{Mode: ModeClient, Connection: "Home", SSID: "Home WiFi", Signal: 71, IP: "192.168.1.157"}
	if st != want {
		t.Errorf("got %+v, want %+v", st, want)
	}
}

func TestStatusHotspotAndDisconnected(t *testing.T) {
	f := &fakeNmcli{answers: map[string]string{
		"device show wlan0":         "GENERAL.STATE:100 (connected)\nGENERAL.CONNECTION:musicbox-hotspot\nIP4.ADDRESS[1]:10.42.0.1/24\n",
		"connection show musicbox-": "MusicBox-5978\n",
	}}
	n := &NM{Iface: "wlan0", Run: f.run}
	if st, _ := n.Status(context.Background()); st.Mode != ModeHotspot || st.SSID != "MusicBox-5978" {
		t.Errorf("hotspot: %+v", st)
	}
	f.answers = map[string]string{"device show wlan0": "GENERAL.STATE:30 (disconnected)\nGENERAL.CONNECTION:\n"}
	if st, _ := n.Status(context.Background()); st.Mode != ModeDisconnected {
		t.Errorf("disconnected: %+v", st)
	}
}

func TestScanDedupesAndSorts(t *testing.T) {
	f := &fakeNmcli{answers: map[string]string{
		"device wifi list": " :Weak:20:WPA2\n*:Home:60:WPA2\n :Home:80:WPA2\n :::\n :Cafe\\:Free:70:\n",
	}}
	n := &NM{Iface: "wlan0", Run: f.run}
	nets, err := n.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(nets) != 3 || nets[0] != (Network{SSID: "Home", Signal: 80, Security: "WPA2", InUse: true}) ||
		nets[1].SSID != "Cafe:Free" || nets[1].Security != "" || nets[2].SSID != "Weak" {
		t.Errorf("got %+v", nets)
	}
}

func TestKnownExcludesHotspot(t *testing.T) {
	f := &fakeNmcli{answers: map[string]string{
		"NAME,UUID,TYPE": "Home:u1:802-11-wireless:0\nmusicbox-hotspot:u2:802-11-wireless:0\nlo:u3:loopback:0\nWork:u4:802-11-wireless:10\n",
		"show u1":        "Home WiFi\n",
		"show u4":        "Office\n",
	}}
	n := &NM{Iface: "wlan0", Run: f.run}
	k, _ := n.Known(context.Background())
	if len(k) != 2 || k[0].Name != "Work" || k[0].SSID != "Office" || k[1].SSID != "Home WiFi" {
		t.Errorf("got %+v", k)
	}
}

func TestConnectFailureRollsBack(t *testing.T) {
	f := &fakeNmcli{
		answers: map[string]string{
			"device show wlan0": "GENERAL.STATE:100 (connected)\nGENERAL.CONNECTION:Home\n",
			"show Home":         "Home\n",
			"NAME,UUID,TYPE":    "Home:u1:802-11-wireless:0\n",
		},
		fail: map[string]error{"device wifi connect": errors.New("Secrets were required, but not provided")},
	}
	n := &NM{Iface: "wlan0", Run: f.run}
	err := n.Connect(context.Background(), "New Net", "wrongpass", 30*time.Second)
	if err == nil || !strings.Contains(err.Error(), "New Net") {
		t.Fatalf("err = %v", err)
	}
	if !f.called("connection up id Home") {
		t.Errorf("previous network not restored: %q", f.calls)
	}
	if err := n.Connect(context.Background(), "x", "short", time.Second); err == nil {
		t.Error("7-char password accepted")
	}
}

func TestEnsureHotspotCreatesThenModifies(t *testing.T) {
	f := &fakeNmcli{fail: map[string]error{"show musicbox-hotspot": errors.New("no such connection")}}
	n := &NM{Iface: "wlan0", Run: f.run}
	h := HotspotConfig{SSID: "MusicBox-5978", PSK: "musicbox"}
	if err := n.EnsureHotspot(context.Background(), h); err != nil {
		t.Fatal(err)
	}
	if !f.called("connection add type wifi ifname wlan0 con-name musicbox-hotspot") || !f.called("802-11-wireless.mode ap") || !f.called("wifi-sec.psk musicbox") {
		t.Errorf("create: %q", f.calls)
	}
	f.fail = nil
	f.calls = nil
	n.EnsureHotspot(context.Background(), h)
	if !f.called("connection modify musicbox-hotspot") {
		t.Errorf("modify: %q", f.calls)
	}
	if err := n.EnsureHotspot(context.Background(), HotspotConfig{SSID: "x", PSK: "short"}); err == nil {
		t.Error("short hotspot password accepted")
	}
}

// --- watcher ---

type fakeDriver struct {
	mode     Mode
	known    int
	clients  int
	tryWorks bool
	started  int
	tries    int
	ensured  []HotspotConfig
}

func (d *fakeDriver) Status(context.Context) (Status, error) { return Status{Mode: d.mode}, nil }
func (d *fakeDriver) Known(context.Context) ([]Known, error) {
	return make([]Known, d.known), nil
}
func (d *fakeDriver) EnsureHotspot(_ context.Context, h HotspotConfig) error {
	d.ensured = append(d.ensured, h)
	return nil
}
func (d *fakeDriver) StartHotspot(context.Context) error {
	d.started++
	d.mode = ModeHotspot
	return nil
}
func (d *fakeDriver) TryKnown(context.Context, time.Duration) error {
	d.tries++
	if d.tryWorks {
		d.mode = ModeClient
		return nil
	}
	d.mode = ModeDisconnected
	return errors.New("no network with SSID found")
}
func (d *fakeDriver) HotspotClients(context.Context) (int, error) { return d.clients, nil }

func newWatcher(d *fakeDriver) *Watcher {
	return &Watcher{D: d, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Hotspot: func() HotspotConfig { return HotspotConfig{SSID: "MusicBox-5978", PSK: "musicbox"} }}
}

var t0 = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

func TestWatcherBootFallsBackAfterWait(t *testing.T) {
	d := &fakeDriver{mode: ModeDisconnected, known: 1}
	w := newWatcher(d)
	w.step(context.Background(), t0)
	w.step(context.Background(), t0.Add(BootWait-time.Second))
	if d.started != 0 {
		t.Fatal("hotspot started before the boot wait")
	}
	w.step(context.Background(), t0.Add(BootWait))
	if d.started != 1 || d.ensured[0].SSID != "MusicBox-5978" || w.Status().Mode != ModeHotspot {
		t.Errorf("started %d, status %+v", d.started, w.Status())
	}
}

func TestWatcherLinkLossGrace(t *testing.T) {
	d := &fakeDriver{mode: ModeClient, known: 1}
	w := newWatcher(d)
	w.step(context.Background(), t0)
	d.mode = ModeDisconnected
	w.step(context.Background(), t0.Add(LinkLossGrace-time.Second))
	if d.started != 0 {
		t.Fatal("fell back before the grace period")
	}
	w.step(context.Background(), t0.Add(LinkLossGrace))
	if d.started != 1 {
		t.Error("didn't fall back after link loss")
	}
}

func TestWatcherRetriesOnlyWithoutClients(t *testing.T) {
	d := &fakeDriver{mode: ModeDisconnected, known: 1}
	w := newWatcher(d)
	w.step(context.Background(), t0)
	w.step(context.Background(), t0.Add(BootWait)) // hotspot up
	at := t0.Add(BootWait)

	d.clients = 1
	w.step(context.Background(), at.Add(RetryEvery))
	if d.tries != 0 {
		t.Fatal("retried with a phone connected")
	}
	d.clients = 0
	w.step(context.Background(), at.Add(RetryEvery+time.Second))
	if d.tries != 0 {
		t.Fatal("retried again within RetryEvery of the last check")
	}
	w.step(context.Background(), at.Add(2*RetryEvery))
	if d.tries != 1 || d.started != 2 {
		t.Fatalf("tries %d started %d: a failed retry should bring the hotspot back", d.tries, d.started)
	}
	d.tryWorks = true
	w.step(context.Background(), at.Add(3*RetryEvery))
	if d.tries != 2 || w.Status().Mode != ModeClient {
		t.Errorf("tries %d status %+v", d.tries, w.Status())
	}
}

func TestWatcherNoRetryWithoutKnownNetworks(t *testing.T) {
	d := &fakeDriver{mode: ModeHotspot}
	w := newWatcher(d)
	w.step(context.Background(), t0)
	w.step(context.Background(), t0.Add(2*RetryEvery))
	if d.tries != 0 {
		t.Error("tried with no saved networks")
	}
}

func TestWatcherPauseAndForce(t *testing.T) {
	d := &fakeDriver{mode: ModeDisconnected, known: 1}
	w := newWatcher(d)
	resume := w.Pause()
	w.step(context.Background(), t0)
	w.step(context.Background(), t0.Add(time.Hour))
	if d.started != 0 {
		t.Fatal("acted while paused")
	}
	resume()
	d.mode = ModeClient
	w.ForceHotspot()
	w.step(context.Background(), t0.Add(2*time.Hour))
	if d.started != 1 {
		t.Error("forced hotspot didn't start")
	}
}

func TestHotspotClientsCountsOnlyAuthorized(t *testing.T) {
	dump := "Station aa:bb (on wlan0)\n\tinactive time:\t10 ms\n\tauthorized:\tno\n\tassociated:\tyes\n" +
		"Station cc:dd (on wlan0)\n\tauthorized:\tyes\n\tassociated:\tyes\n"
	f := &fakeNmcli{answers: map[string]string{"station dump": dump}}
	n := &NM{Iface: "wlan0", Run: f.run, IW: "iw"}
	if c, err := n.HotspotClients(context.Background()); err != nil || c != 1 {
		t.Errorf("clients %d %v, want 1 (the unauthorized one is still trying)", c, err)
	}
}

func TestEnsureHotspotDisablesPMF(t *testing.T) {
	f := &fakeNmcli{}
	n := &NM{Iface: "wlan0", Run: f.run}
	n.EnsureHotspot(context.Background(), HotspotConfig{SSID: "MusicBox-5978", PSK: "musicbox"})
	if !f.called("wifi-sec.pmf disable") {
		t.Errorf("calls %q", f.calls)
	}
}

func TestWatcherLetsOutsideReconnectFinish(t *testing.T) {
	d := &fakeDriver{mode: ModeClient, known: 1}
	w := newWatcher(d)
	w.step(context.Background(), t0)
	w.ForceHotspot()
	w.step(context.Background(), t0.Add(time.Minute)) // hotspot up
	// Eight minutes later something else brings the home network up; NM
	// is still connecting at the next tick.
	d.mode = ModeConnecting
	w.step(context.Background(), t0.Add(9*time.Minute))
	if d.started != 1 {
		t.Fatalf("hotspot restarted over an outside reconnect (started %d)", d.started)
	}
	w.step(context.Background(), t0.Add(9*time.Minute+LinkLossGrace))
	if d.started != 2 {
		t.Error("didn't fall back once the reconnect had its full grace period")
	}
}

func TestTryKnownRescansAndTriesEachInOrder(t *testing.T) {
	f := &fakeNmcli{
		answers: map[string]string{
			"NAME,UUID,TYPE": "Home:u1:802-11-wireless:5\nWork:u2:802-11-wireless:0\n",
			"show u1":        "Home\n", "show u2": "Office\n",
		},
		fail: map[string]error{"connection up u1": errors.New("No network with SSID 'Home' found")},
	}
	n := &NM{Iface: "wlan0", Run: f.run, NoSettle: true}
	if err := n.TryKnown(context.Background(), time.Second); err != nil {
		t.Fatalf("err %v", err)
	}
	order := []string{"connection down id musicbox-hotspot", "device wifi rescan", "connection up u1", "connection up u2"}
	i := 0
	for _, c := range f.calls {
		if i < len(order) && strings.Contains(c, order[i]) {
			i++
		}
	}
	if i != len(order) {
		t.Errorf("calls out of order or missing: %q", f.calls)
	}
	f.fail["connection up u2"] = errors.New("Secrets were required")
	if err := n.TryKnown(context.Background(), time.Second); err == nil || !strings.Contains(err.Error(), "Office") {
		t.Errorf("both failing: %v", err)
	}
}

func TestManagerScanFallsBackToRememberedList(t *testing.T) {
	f := &fakeNmcli{answers: map[string]string{
		"device wifi list": "*:Home:70:WPA2\n :MusicBox-5978:99:WPA2\n :Cafe:40:\n",
	}}
	m := &Manager{
		NM:  &NM{Iface: "wlan0", Run: f.run},
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Load: func(context.Context) (HotspotConfig, bool, error) {
			return HotspotConfig{SSID: "MusicBox-5978", PSK: "musicbox"}, true, nil
		},
	}
	ctx := context.Background()
	m.RememberNearby(ctx) // before the hotspot: live scan
	// In hotspot mode the radio can't scan.
	f.answers = nil
	f.fail = map[string]error{"device wifi list": errors.New("Scanning not allowed while in AP mode")}
	r, err := m.Scan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Cached || len(r.Networks) != 2 || r.Networks[0].SSID != "Home" || r.Networks[0].InUse {
		t.Errorf("got %+v", r)
	}
	for _, n := range r.Networks {
		if n.SSID == "MusicBox-5978" {
			t.Error("own hotspot listed")
		}
	}
	// With nothing remembered, the error comes through.
	m2 := &Manager{NM: m.NM, Log: m.Log, Load: m.Load}
	if _, err := m2.Scan(ctx); err == nil {
		t.Error("no error with no remembered list")
	}
}

func TestWatcherRunsBeforeHotspot(t *testing.T) {
	d := &fakeDriver{mode: ModeDisconnected, known: 1}
	w := newWatcher(d)
	ran := 0
	w.BeforeHotspot = func(context.Context) {
		ran++
		if d.started != 0 {
			t.Error("ran after the hotspot started")
		}
	}
	w.step(context.Background(), t0)
	w.step(context.Background(), t0.Add(BootWait))
	if ran != 1 || d.started != 1 {
		t.Errorf("ran %d started %d", ran, d.started)
	}
}
