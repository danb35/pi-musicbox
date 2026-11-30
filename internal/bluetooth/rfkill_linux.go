package bluetooth

import "os"

// setBlocked soft-blocks or unblocks every Bluetooth radio through
// /dev/rfkill (an rfkill_event with op CHANGE_ALL). musicbox can write it
// as a member of netdev (udev rule from install-pi.sh).
func setBlocked(block bool) error {
	f, err := os.OpenFile("/dev/rfkill", os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	var soft byte
	if block {
		soft = 1
	}
	const typeBluetooth, opChangeAll = 2, 3
	ev := [8]byte{0, 0, 0, 0, typeBluetooth, opChangeAll, soft, 0}
	_, err = f.Write(ev[:])
	return err
}
