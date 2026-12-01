// Command musicbox-helper does the few things musicboxd can't do as an
// unprivileged user. It runs as root only from musicbox-dac@<overlay>.service,
// which polkit lets the musicbox user start (DESIGN.md §5.3, §12).
//
//	musicbox-helper set-dac <overlay>   set the I2S DAC overlay in config.txt
//	musicbox-helper overlay on|off      read-only root at next boot (§11)
//	musicbox-helper reset-pin           turn the PIN off (§8.3), from
//	                                    musicbox-pin-reset.path
//
// The overlay must be on a fixed whitelist, and only the DAC line inside
// install-pi.sh's marked block in config.txt is changed. A reboot applies it.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"strconv"

	"forgejo.familybrown.org/dan/pi-musicbox/internal/outputs"
)

const (
	configTxt = "/boot/firmware/config.txt"
	dacFile   = "/etc/musicbox/dac" // remembered for install-pi.sh
)

func main() {
	var err error
	switch {
	case len(os.Args) == 3 && os.Args[1] == "set-dac":
		err = setDAC(os.Args[2])
	case len(os.Args) == 2 && os.Args[1] == "reset-pin":
		err = resetPIN()
	case len(os.Args) == 3 && os.Args[1] == "overlay" && (os.Args[2] == "on" || os.Args[2] == "off"):
		err = overlay(os.Args[2] == "on")
	default:
		fmt.Fprintln(os.Stderr, "usage: musicbox-helper set-dac <overlay> | reset-pin | overlay on|off")
		os.Exit(2)
	}
	if err != nil {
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

// The PIN reset file someone creates on the boot partition from another
// computer (Windows Notepad adds .txt), and the marker musicboxd watches for.
var resetFiles = []string{"/boot/firmware/musicbox-reset-pin", "/boot/firmware/musicbox-reset-pin.txt"}

const resetMarker = "/data/musicbox/reset-pin"

// resetPIN deletes the reset file (so it works once) and leaves a marker
// for musicboxd, which owns the database, to clear the PIN.
func resetPIN() error {
	found := false
	for _, f := range resetFiles {
		if err := os.Remove(f); err == nil {
			found = true
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	if !found {
		return nil
	}
	if err := os.WriteFile(resetMarker, nil, 0o644); err != nil {
		return err
	}
	if u, err := user.Lookup("musicbox"); err == nil {
		uid, _ := strconv.Atoi(u.Uid)
		gid, _ := strconv.Atoi(u.Gid)
		os.Chown(resetMarker, uid, gid)
	}
	fmt.Println("PIN reset requested")
	return nil
}

// overlay turns raspi-config's overlay file system on or off for the next
// boot. raspi-config does the work (cmdline.txt, the overlayroot package,
// the initramfs); "0" means enable in its non-interactive convention.
func overlay(on bool) error {
	arg := "1"
	if on {
		arg = "0"
	}
	cmd := exec.Command("raspi-config", "nonint", "do_overlayfs", arg)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("raspi-config do_overlayfs %s: %w", arg, err)
	}
	return nil
}
