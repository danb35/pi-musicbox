package outputs

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Overlay is an I2S DAC device-tree overlay that can be picked in the UI
// (§12). NoDAC means none (USB, HDMI or Bluetooth only).
type Overlay struct {
	Name  string `json:"name"`
	Label string `json:"label"`
}

// NoDAC is the "no I2S DAC" choice.
const NoDAC = "none"

// Overlays is the whitelist; nothing else is ever written to config.txt.
var Overlays = []Overlay{
	{"hifiberry-dac", "PCM5102A / HiFiBerry DAC (default)"},
	{"hifiberry-dacplus", "HiFiBerry DAC+ (PCM5122)"},
	{"iqaudio-dacplus", "IQaudio DAC+ / Raspberry Pi DAC+"},
	{"allo-boss-dac-pcm512x-audio", "Allo Boss DAC"},
	{"justboom-dac", "JustBoom DAC"},
	{NoDAC, "No I2S DAC (USB, HDMI or Bluetooth only)"},
}

// ValidOverlay reports whether name is on the whitelist.
func ValidOverlay(name string) bool {
	for _, o := range Overlays {
		if o.Name == name {
			return true
		}
	}
	return false
}

// Markers delimit the block install-pi.sh adds to config.txt.
const (
	blockBegin = "# >>> musicbox >>>"
	blockEnd   = "# <<< musicbox <<<"
	noDACLine  = "# no I2S DAC (musicbox)"
)

var overlayLine = regexp.MustCompile(`^dtoverlay=([a-z0-9-]+)$`)

// CurrentOverlay returns the DAC overlay set in config.txt's musicbox
// block ("none" if it's disabled), or "" if there's no block.
func CurrentOverlay(configTxt string) string {
	in := false
	for _, l := range strings.Split(configTxt, "\n") {
		l = strings.TrimSpace(l)
		switch {
		case l == blockBegin:
			in = true
		case l == blockEnd:
			in = false
		case in && l == noDACLine:
			return NoDAC
		case in:
			if m := overlayLine.FindStringSubmatch(l); m != nil && ValidOverlay(m[1]) {
				return m[1]
			}
		}
	}
	return ""
}

// SetOverlay returns configTxt with the musicbox block's DAC line set to
// name. It only touches that one line.
func SetOverlay(configTxt, name string) (string, error) {
	if !ValidOverlay(name) {
		return "", fmt.Errorf("unknown DAC overlay %q", name)
	}
	repl := "dtoverlay=" + name
	if name == NoDAC {
		repl = noDACLine
	}
	lines := strings.Split(configTxt, "\n")
	in, done := false, false
	for i, l := range lines {
		t := strings.TrimSpace(l)
		switch {
		case t == blockBegin:
			in = true
		case t == blockEnd:
			in = false
		case in && !done && (t == noDACLine || overlayLine.MatchString(t) && ValidOverlay(overlayLine.FindStringSubmatch(t)[1])):
			lines[i] = repl
			done = true
		}
	}
	if !done {
		return "", errors.New("config.txt has no musicbox block with a DAC line (run install-pi.sh)")
	}
	return strings.Join(lines, "\n"), nil
}

// WriteFileAtomic writes data to path via a temp file, fsync and rename.
// Works on the FAT boot partition too.
func WriteFileAtomic(path string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".musicbox-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	os.Chmod(tmp.Name(), mode) // FAT ignores modes
	return os.Rename(tmp.Name(), path)
}
