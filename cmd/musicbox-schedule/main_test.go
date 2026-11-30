package main

import (
	"strings"
	"testing"
	"time"
)

func TestExampleConfig(t *testing.T) {
	var b strings.Builder
	if err := run([]string{"-config", "example.json", "preview", "-from", "2027-01-06", "-days", "2"}, &b, time.Now()); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	if !strings.Contains(out, "Holiday evening") || !strings.Contains(out, "2027-01-07 Thu\n  (nothing)") {
		t.Errorf("unexpected preview:\n%s", out)
	}

	b.Reset()
	if err := run([]string{"-config", "example.json", "now", "-at", "2026-12-01T18:30:00-05:00"}, &b, time.Now()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "playing: true (schedule)") {
		t.Errorf("unexpected state:\n%s", b.String())
	}
}
