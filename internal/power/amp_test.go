package power

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"forgejo.familybrown.org/dan/pi-musicbox/internal/scheduler"
)

type fakeSwitch struct {
	mu  sync.Mutex
	log []bool
}

func (s *fakeSwitch) Set(on bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.log = append(s.log, on)
	return nil
}

type fakePlayer struct {
	mu      sync.Mutex
	playing bool
	sw      *fakeSwitch
	ampAtOp []bool // amp state seen by each Play
}

func (p *fakePlayer) Playing(context.Context) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.playing, nil
}

func (p *fakePlayer) Play(context.Context, scheduler.PlayRequest) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sw.mu.Lock()
	p.ampAtOp = append(p.ampAtOp, p.sw.log[len(p.sw.log)-1])
	p.sw.mu.Unlock()
	p.playing = true
	return nil
}

func (p *fakePlayer) Stop(context.Context, time.Duration) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.playing = false
	return nil
}

func (p *fakePlayer) PlayingPlaylist(context.Context, string) (bool, error) { return false, nil }

func (p *fakePlayer) set(v bool) { p.mu.Lock(); p.playing = v; p.mu.Unlock() }

const (
	lead = 30 * time.Millisecond
	hold = 100 * time.Millisecond
)

func setup() (*AmpPlayer, *fakePlayer) {
	sw := &fakeSwitch{}
	p := &fakePlayer{sw: sw}
	return NewAmpPlayer(p, sw, lead, hold, slog.New(slog.NewTextHandler(io.Discard, nil))), p
}

func TestAmpOnBeforePlayWithLead(t *testing.T) {
	a, p := setup()
	if a.On() {
		t.Fatal("amp on at start")
	}
	t0 := time.Now()
	if err := a.Play(context.Background(), scheduler.PlayRequest{}); err != nil {
		t.Fatal(err)
	}
	if time.Since(t0) < lead {
		t.Error("didn't wait for the amp to settle")
	}
	if !p.ampAtOp[0] {
		t.Error("amp was off when playback started")
	}
	// Already on: no second wait.
	t0 = time.Now()
	a.Play(context.Background(), scheduler.PlayRequest{})
	if time.Since(t0) >= lead {
		t.Error("waited although amp was already on")
	}
}

func TestAmpOffAfterHold(t *testing.T) {
	a, _ := setup()
	ctx := context.Background()
	a.Play(ctx, scheduler.PlayRequest{})
	a.Stop(ctx, 0)
	time.Sleep(hold / 2)
	if !a.On() {
		t.Fatal("amp off before hold elapsed")
	}
	time.Sleep(hold)
	if a.On() {
		t.Fatal("amp still on after hold")
	}
}

func TestAmpPlayDuringHoldKeepsItOn(t *testing.T) {
	a, _ := setup()
	ctx := context.Background()
	a.Play(ctx, scheduler.PlayRequest{})
	a.Stop(ctx, 0)
	time.Sleep(hold / 2)
	a.Play(ctx, scheduler.PlayRequest{})
	time.Sleep(hold)
	if !a.On() {
		t.Fatal("stale off timer switched the amp off during playback")
	}
}

func TestAmpFollowsPlaybackItDidNotStart(t *testing.T) {
	a, p := setup()
	ctx := context.Background()
	p.set(true) // another client started playing
	a.Playing(ctx)
	if !a.On() {
		t.Fatal("amp not switched on for other playback")
	}
	p.set(false) // playlist ran out
	a.Playing(ctx)
	a.Playing(ctx) // repeated polls don't extend the hold
	time.Sleep(hold + hold/2)
	if a.On() {
		t.Fatal("amp still on after playback ended")
	}
}

func TestAmpOff(t *testing.T) {
	a, _ := setup()
	a.Play(context.Background(), scheduler.PlayRequest{})
	a.Off()
	if a.On() {
		t.Fatal("Off didn't switch off")
	}
}

// mixerPlayer records the volume and amp state it sees.
type mixerPlayer struct {
	fakePlayer
	vol    int
	events []string
}

func (m *mixerPlayer) amp() string {
	m.sw.mu.Lock()
	defer m.sw.mu.Unlock()
	if m.sw.log[len(m.sw.log)-1] {
		return "on"
	}
	return "off"
}

func (m *mixerPlayer) Volume(context.Context) (int, error) { return m.vol, nil }
func (m *mixerPlayer) SetVolume(_ context.Context, v int) error {
	m.vol = v
	m.events = append(m.events, fmt.Sprintf("vol=%d amp=%s", v, m.amp()))
	return nil
}
func (m *mixerPlayer) FadeTo(_ context.Context, v int, _ time.Duration) error {
	m.vol = v
	m.events = append(m.events, fmt.Sprintf("fade=%d amp=%s", v, m.amp()))
	return nil
}

func TestAmpComesOnMutedUnderPlayback(t *testing.T) {
	sw := &fakeSwitch{}
	m := &mixerPlayer{fakePlayer: fakePlayer{sw: sw, playing: true}, vol: 70}
	a := NewAmpPlayer(m, sw, lead, hold, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t0 := time.Now()
	if ok, _ := a.Playing(context.Background()); !ok || !a.On() {
		t.Fatal("amp not on under playback")
	}
	if time.Since(t0) < lead {
		t.Error("no settle time before restoring volume")
	}
	want := []string{"vol=0 amp=off", "fade=70 amp=on"}
	if fmt.Sprint(m.events) != fmt.Sprint(want) {
		t.Errorf("events %v, want %v", m.events, want)
	}
}

func TestAmpStaysOffForOtherOutputs(t *testing.T) {
	a, p := setup()
	if err := a.Play(context.Background(), scheduler.PlayRequest{Output: "bt:AA:BB:CC:DD:EE:FF"}); err != nil {
		t.Fatal(err)
	}
	a.Playing(context.Background())
	if a.On() || len(p.ampAtOp) != 1 || p.ampAtOp[0] {
		t.Errorf("amp on for a Bluetooth output (on=%v, at play=%v)", a.On(), p.ampAtOp)
	}
	a.Play(context.Background(), scheduler.PlayRequest{Output: "dac"})
	if !a.On() {
		t.Error("amp not on for the DAC")
	}
}
