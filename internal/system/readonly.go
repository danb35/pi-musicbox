package system

import (
	"os"
	"strings"
)

// Read-only root (DESIGN.md §11): raspi-config's overlay file system makes
// / an overlay whose writes vanish at reboot. Everything the music box must
// keep lives in /data, which stays writable.

// ReadOnlyNow reports whether / is mounted as an overlay right now.
func ReadOnlyNow() bool {
	b, err := os.ReadFile("/proc/mounts")
	if err != nil {
		return false
	}
	return rootIsOverlay(string(b))
}

func rootIsOverlay(mounts string) bool {
	for _, l := range strings.Split(mounts, "\n") {
		f := strings.Fields(l)
		if len(f) >= 3 && f[1] == "/" {
			return f[2] == "overlay"
		}
	}
	return false
}

// ReadOnlyNext reports whether the next boot will be read-only: raspi-config
// adds overlayroot=tmpfs to cmdline.txt.
func ReadOnlyNext() bool {
	b, err := os.ReadFile("/boot/firmware/cmdline.txt")
	if err != nil {
		return false
	}
	return cmdlineOverlay(string(b))
}

func cmdlineOverlay(cmdline string) bool {
	for _, f := range strings.Fields(cmdline) {
		if f == "overlayroot=tmpfs" {
			return true
		}
	}
	return false
}

// DataSeparate reports whether /data is its own mount. Read-only mode is
// only safe then: on the root file system /data would be read-only too,
// and music, schedules and settings would vanish at every reboot.
func DataSeparate() bool {
	b, err := os.ReadFile("/proc/mounts")
	if err != nil {
		return false
	}
	return hasMount(string(b), "/data")
}

func hasMount(mounts, point string) bool {
	for _, l := range strings.Split(mounts, "\n") {
		if f := strings.Fields(l); len(f) >= 2 && f[1] == point {
			return true
		}
	}
	return false
}
