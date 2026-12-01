#!/bin/bash -e
# Install the musicbox .deb (copied into files/ by image/build.sh) and set
# up the first-boot /data partition.

install -m 644 files/musicbox.deb "${ROOTFS_DIR}/tmp/musicbox.deb"
on_chroot <<- 'CHROOT'
	apt-get update
	DEBIAN_FRONTEND=noninteractive apt-get install -y /tmp/musicbox.deb
	rm -f /tmp/musicbox.deb
	apt-get clean
CHROOT

# /data gets its own partition at first boot (so read-only mode can protect
# the system, DESIGN.md §11), which means root mustn't grow to fill the card:
# drop the initramfs resize and let musicbox-data-partition size both.
sed -i 's/ resize\b//' "${ROOTFS_DIR}/boot/firmware/cmdline.txt"
install -D -m 755 files/musicbox-data-partition "${ROOTFS_DIR}/usr/lib/musicbox/musicbox-data-partition"
install -m 644 files/musicbox-data-partition.service "${ROOTFS_DIR}/etc/systemd/system/"
on_chroot <<- 'CHROOT'
	systemctl enable musicbox-data-partition.service
CHROOT

# Without a Wi-Fi country pi-gen leaves Wi-Fi off, but the box needs it for
# its setup hotspot. The hotspot is 2.4 GHz, which the kernel's world
# regulatory domain allows; Imager's country setting still applies on top.
mkdir -p "${ROOTFS_DIR}/var/lib/NetworkManager"
printf '[main]\nWirelessEnabled=true\n' > "${ROOTFS_DIR}/var/lib/NetworkManager/NetworkManager.state"
