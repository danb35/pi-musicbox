// Package system changes device-level settings that need privileges,
// through polkit-authorized tools rather than root (DESIGN.md §5.3).
package system

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
)

var hostnameRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// ValidHostname reports whether name works as a hostname and an mDNS name:
// one DNS label, lowercase letters, digits and hyphens (§8.4).
func ValidHostname(name string) error {
	if !hostnameRE.MatchString(name) {
		return fmt.Errorf("device name must be 1–63 lowercase letters, digits or hyphens, not starting or ending with a hyphen")
	}
	return nil
}

// Hostname returns the current hostname.
func Hostname() string {
	h, _ := os.Hostname()
	return h
}

// Runner runs a command; tests replace it.
type Runner func(ctx context.Context, name string, args ...string) error

func run(ctx context.Context, name string, args ...string) error {
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return fmt.Errorf("%s: %s", name, msg)
		}
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

// SetHostname changes the hostname (hostnamectl, allowed by polkit) and
// tells Avahi, which doesn't follow hostname changes on its own, so
// <name>.local moves at once. The musicbox user may call Avahi's
// SetHostName as a member of netdev.
func SetHostname(ctx context.Context, name string, r Runner) error {
	if err := ValidHostname(name); err != nil {
		return err
	}
	if r == nil {
		r = run
	}
	if err := r(ctx, "hostnamectl", "set-hostname", name); err != nil {
		return err
	}
	if err := r(ctx, "avahi-set-host-name", name); err != nil {
		return fmt.Errorf("hostname changed, but mDNS wasn't updated (reboot to apply): %w", err)
	}
	return nil
}
