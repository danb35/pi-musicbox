package outputs

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
)

const cfg = `[all]
dtparam=audio=on
dtoverlay=vc4-kms-v3d
# >>> musicbox >>>
# musicbox: DAC, RTC, amp switch and other pins (DESIGN.md §3.2)
[all]
dtparam=audio=off
dtoverlay=hifiberry-dac
dtparam=i2c_arm=on
dtoverlay=i2c-rtc,ds3231
dtoverlay=w1-gpio
# <<< musicbox <<<
`

func TestOverlay(t *testing.T) {
	if got := CurrentOverlay(cfg); got != "hifiberry-dac" {
		t.Fatalf("current %q", got)
	}
	out, err := SetOverlay(cfg, "iqaudio-dacplus")
	if err != nil {
		t.Fatal(err)
	}
	if CurrentOverlay(out) != "iqaudio-dacplus" || !strings.Contains(out, "dtoverlay=vc4-kms-v3d") || !strings.Contains(out, "dtoverlay=i2c-rtc,ds3231") {
		t.Errorf("changed too much:\n%s", out)
	}
	out, _ = SetOverlay(out, NoDAC)
	if CurrentOverlay(out) != NoDAC {
		t.Errorf("none: %s", out)
	}
	out, _ = SetOverlay(out, "hifiberry-dac")
	if out != cfg {
		t.Errorf("round trip changed the file:\n%s", out)
	}
	if _, err := SetOverlay(cfg, "evil\ndtoverlay=x"); err == nil {
		t.Error("non-whitelisted overlay accepted")
	}
	if _, err := SetOverlay("[all]\ndtoverlay=hifiberry-dac\n", "justboom-dac"); err == nil {
		t.Error("changed a line outside the musicbox block")
	}
}

func TestTestSoundIsAValidWAV(t *testing.T) {
	b := TestSound()
	if string(b[:4]) != "RIFF" || string(b[8:16]) != "WAVEfmt " {
		t.Fatal("bad header")
	}
	var size uint32
	binary.Read(bytes.NewReader(b[40:44]), binary.LittleEndian, &size)
	if int(size) != len(b)-44 {
		t.Errorf("data size %d, file %d", size, len(b))
	}
	if secs := float64(size) / 4 / 44100; secs < 1.5 || secs > 2.5 {
		t.Errorf("%.1f s long", secs)
	}
}
