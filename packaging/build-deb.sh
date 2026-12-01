#!/bin/sh
# Assemble the musicbox .deb from built artifacts. Runs in a Debian
# container (make deb): needs dpkg-deb.
#   build-deb.sh <version> <bin dir> <web dir> <out dir>
set -eu
ver=$1 bin=$2 web=$3 out=$4
src=$(cd "$(dirname "$0")" && pwd)
root=$(mktemp -d)/musicbox

d() { install -d "$root/$1"; }
f() { install -D -m "$1" "$2" "$root/$3"; }

for b in musicboxd musicbox-schedule musicbox-helper; do f 0755 "$bin/$b" usr/bin/$b; done
d usr/share/musicbox && cp -R "$web" "$root/usr/share/musicbox/web" && chmod -R a+rX "$root/usr/share/musicbox/web"
f 0644 "$src/boot/config.txt.musicbox" usr/share/musicbox/config.txt.musicbox
f 0755 "$src/setup" usr/lib/musicbox/setup
for u in musicboxd.service musicbox-rtc.service musicbox-rtc-save.service musicbox-rtc-save.timer \
	musicbox-dac@.service musicbox-pin-reset.path musicbox-pin-reset.service musicbox-overlay@.service; do
	f 0644 "$src/systemd/$u" usr/lib/systemd/system/$u
done
f 0644 "$src/systemd/mpd.service.d/musicbox.conf" usr/lib/systemd/system/mpd.service.d/musicbox.conf
f 0644 "$src/systemd/mpd.socket.d/musicbox.conf" usr/lib/systemd/system/mpd.socket.d/musicbox.conf
f 0644 "$src/systemd/caddy.service.d/musicbox.conf" usr/lib/systemd/system/caddy.service.d/musicbox.conf
f 0644 "$src/udev/90-musicbox-rtc.rules" usr/lib/udev/rules.d/90-musicbox-rtc.rules
f 0644 "$src/udev/91-musicbox-rfkill.rules" usr/lib/udev/rules.d/91-musicbox-rfkill.rules
f 0644 "$src/polkit/50-musicbox.rules" usr/share/polkit-1/rules.d/50-musicbox.rules
f 0644 "$src/modules-load.d/musicbox.conf" usr/lib/modules-load.d/musicbox.conf
f 0644 "$src/journald/musicbox.conf" usr/lib/systemd/journald.conf.d/musicbox.conf
f 0644 "$src/nm/musicbox-captive.conf" etc/NetworkManager/dnsmasq-shared.d/musicbox-captive.conf
f 0644 "$src/mpd/mpd.conf" etc/musicbox/mpd.conf
f 0644 "$src/caddy/Caddyfile" etc/musicbox/Caddyfile

d DEBIAN
size=$(du -sk "$root" | cut -f1)
sed -e "s/@VERSION@/$ver/" -e "s/@SIZE@/$size/" "$src/deb/control" >"$root/DEBIAN/control"
install -m 0644 "$src/deb/conffiles" "$root/DEBIAN/conffiles"
for s in preinst postinst prerm postrm; do install -m 0755 "$src/deb/$s" "$root/DEBIAN/$s"; done

mkdir -p "$out"
dpkg-deb --root-owner-group -Zxz --build "$root" "$out/musicbox_${ver}_arm64.deb"
