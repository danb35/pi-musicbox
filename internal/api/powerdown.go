package api

import (
	"context"
	"net/http"
	"time"
)

// Values of statusJSON.GoingDown.
const (
	goingReboot   = "reboot"
	goingShutdown = "shutdown"
)

// How long a restart or shutdown waits for the music to fade out, and how
// often it looks; variables so tests can shorten them.
var (
	fadeWait = 20 * time.Second
	fadePoll = 250 * time.Millisecond
)

func (s *Server) reboot(w http.ResponseWriter, r *http.Request) {
	s.goDown(w, goingReboot, s.Reboot)
}

func (s *Server) shutdown(w http.ResponseWriter, r *http.Request) {
	s.goDown(w, goingShutdown, s.PowerOff)
}

// goDown answers 202, tells every open page, fades the music out and then
// runs do. Stopping is a manual override, which isn't kept across a boot,
// so a show still in its window carries on when the box is back.
func (s *Server) goDown(w http.ResponseWriter, what string, do func() error) {
	if do == nil {
		httpError(w, http.StatusNotImplemented, "not available on this device")
		return
	}
	if !s.goingDown.CompareAndSwap(nil, &what) {
		httpError(w, http.StatusConflict, "The music box is already restarting or shutting down.")
		return
	}
	s.Log.Info("going down", "what", what)
	w.WriteHeader(http.StatusAccepted)
	s.Notify()
	go func() {
		time.Sleep(fadePoll) // let the response and the status go out
		stopped := s.fadeOut()
		if err := do(); err != nil {
			s.Log.Error(what, "err", err)
			s.goingDown.Store(nil)
			if stopped {
				s.Control.Resume()
			}
			s.Notify()
		}
	}()
}

// fadeOut stops the music, if any is playing, and waits for it to end. It
// gives up after fadeWait: a long fade or a stuck player mustn't keep the
// box from going down. It reports whether it stopped anything.
func (s *Server) fadeOut() bool {
	ctx, cancel := context.WithTimeout(context.Background(), fadeWait)
	defer cancel()
	playing := func() bool {
		st, err := s.Music.Status(ctx)
		return err == nil && st.State == "play"
	}
	if !playing() {
		return false
	}
	s.Control.Stop()
	for playing() {
		select {
		case <-ctx.Done():
			return true
		case <-time.After(fadePoll):
		}
	}
	return true
}
