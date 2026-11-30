// Command musicbox-helper does the few things musicboxd can't do as an
// unprivileged user. It runs as root only from musicbox-dac@<overlay>.service,
// which polkit lets the musicbox user start (DESIGN.md §5.3, §12).
//
//	musicbox-helper set-dac <overlay>   set the I2S DAC overlay in config.txt
//
// The overlay must be on a fixed whitelist, and only the DAC line inside
// install-pi.sh's marked block in config.txt is changed. A reboot applies it.
package main

import (
	"fmt"
	"os"

	"forgejo.familybrown.org/dan/pi-musicbox/internal/outputs"
)

const (
	configTxt = "/boot/firmware/config.txt"
	dacFile   = "/etc/musicbox/dac" // remembered for install-pi.sh
)

func main() {
	if len(os.Args) != 3 || os.Args[1] != "set-dac" {
		fmt.Fprintln(os.Stderr, "usage: musicbox-helper set-dac <overlay>")
		os.Exit(2)
	}
	if err := setDAC(os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, "musicbox-helper:", err)
		os.Exit(1)
	}
}

func setDAC(name string) error {
	if !outputs.ValidOverlay(name) {
		return fmt.Errorf("unknown DAC overlay %q", name)
	}
	b, err := os.ReadFile(configTxt)
	if err != nil {
		return err
	}
	out, err := outputs.SetOverlay(string(b), name)
	if err != nil {
		return err
	}
	if out != string(b) {
		if err := outputs.WriteFileAtomic(configTxt, []byte(out), 0o755); err != nil {
			return err
		}
	}
	if err := os.MkdirAll("/etc/musicbox", 0o755); err != nil {
		return err
	}
	if err := outputs.WriteFileAtomic(dacFile, []byte(name+"\n"), 0o644); err != nil {
		return err
	}
	fmt.Printf("DAC overlay set to %s; reboot to apply\n", name)
	return nil
}
