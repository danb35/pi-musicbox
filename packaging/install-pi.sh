#!/bin/sh
# Install pi-musicbox (Phase 1) on Raspberry Pi OS Lite (Bookworm or later).
# Run as root from the unpacked release directory:  sudo ./install-pi.sh
# Safe to run again; it won't overwrite /etc/musicbox/schedules.json.
set -eu

here=$(cd "$(dirname "$0")" && pwd)
[ "$(id -u)" = 0 ] || { echo "run as root (sudo $0)" >&2; exit 1; }
[ -x "$here/bin/musicboxd" ] || { echo "bin/musicboxd missing; run from the release directory" >&2; exit 1; }

step() { printf '\n== %s\n' "$*"; }

step "Packages"
apt-get update
apt-get install -y --no-install-recommends mpd mpc util-linux-extra i2c-tools caddy \
	avahi-utils libnss-myhostname iw bluez-alsa-utils libasound2-plugin-bluez
# fake-hwclock fights the DS3231 (DESIGN.md §3.2).
apt-get purge -y fake-hwclock || true

step "User"
id musicbox >/dev/null 2>&1 ||
	useradd --system --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin musicbox
usermod -a -G audio,gpio,i2c,netdev musicbox

step "Boot config"
CONFIG=/boot/firmware/config.txt
begin='# >>> musicbox >>>'
end='# <<< musicbox <<<'
cp -n "$CONFIG" "$CONFIG.pre-musicbox" 2>/dev/null || true
tmp=$(mktemp)
awk -v b="$begin" -v e="$end" '$0==b{skip=1} !skip{print} $0==e{skip=0}' "$CONFIG" >"$tmp"
# Keep the DAC chosen in the UI (musicbox-helper records it).
dac=hifiberry-dac
[ -r /etc/musicbox/dac ] && dac=$(cat /etc/musicbox/dac)
case "$dac" in
hifiberry-dac | hifiberry-dacplus | iqaudio-dacplus | allo-boss-dac-pcm512x-audio | justboom-dac) dacline="dtoverlay=$dac" ;;
none) dacline="# no I2S DAC (musicbox)" ;;
*) dacline="dtoverlay=hifiberry-dac" ;;
esac
{ echo "$begin"; sed "s|^dtoverlay=hifiberry-dac\$|$dacline|" "$here/packaging/boot/config.txt.musicbox"; echo "$end"; } >>"$tmp"
if cmp -s "$tmp" "$CONFIG"; then
	rm "$tmp"
else
	cat "$tmp" >"$CONFIG" && rm "$tmp"
	reboot_needed=1
fi

step "Networking (Wi-Fi, hotspot, device name)"
install -m 0644 "$here/packaging/polkit/50-musicbox.rules" /etc/polkit-1/rules.d/
install -D -m 0644 "$here/packaging/nm/musicbox-captive.conf" /etc/NetworkManager/dnsmasq-shared.d/musicbox-captive.conf
# Resolve our own name without /etc/hosts, so renaming from the UI doesn't
# leave a stale 127.0.1.1 entry (sudo would then complain).
if ! grep -q '^hosts:.*myhostname' /etc/nsswitch.conf; then
	sed -i 's/^hosts:\([[:space:]]*\)files/hosts:\1files myhostname/' /etc/nsswitch.conf
fi
sed -i '/^127\.0\.1\.1[[:space:]]/d' /etc/hosts

step "Battery monitor (I2C)"
install -m 0644 "$here/packaging/modules-load.d/musicbox.conf" /etc/modules-load.d/musicbox.conf
modprobe i2c-dev || true

step "Data directories"
install -d -m 0755 /data
install -d -o musicbox -g audio -m 2775 /data/music
install -d -o musicbox -g musicbox -m 0750 /data/musicbox
install -d -o mpd -g audio -m 2775 /data/playlists
install -d -o mpd -g audio -m 0755 /data/mpd
# Generated MPD outputs and the test sound: written by musicboxd, read by
# MPD (group audio).
install -d -o musicbox -g audio -m 2750 /data/musicbox-mpd

step "MPD"
[ -e /etc/mpd.conf.orig ] || cp /etc/mpd.conf /etc/mpd.conf.orig
install -m 0644 "$here/packaging/mpd/mpd.conf" /etc/mpd.conf
install -D -m 0644 "$here/packaging/systemd/mpd.socket.d/musicbox.conf" /etc/systemd/system/mpd.socket.d/musicbox.conf

step "Logs in RAM"
install -D -m 0644 "$here/packaging/journald/musicbox.conf" /etc/systemd/journald.conf.d/musicbox.conf

step "RTC"
install -m 0644 "$here/packaging/udev/90-musicbox-rtc.rules" /etc/udev/rules.d/
install -m 0644 "$here/packaging/udev/91-musicbox-rfkill.rules" /etc/udev/rules.d/
udevadm trigger --subsystem-match=misc --sysname-match=rfkill 2>/dev/null || true
for u in musicbox-rtc.service musicbox-rtc-save.service musicbox-rtc-save.timer; do
	install -m 0644 "$here/packaging/systemd/$u" /etc/systemd/system/
done

step "musicboxd"
install -m 0755 "$here/bin/musicboxd" "$here/bin/musicbox-schedule" "$here/bin/musicbox-helper" /usr/bin/
install -m 0644 "$here/packaging/systemd/musicbox-dac@.service" /etc/systemd/system/
install -m 0644 "$here/packaging/systemd/musicbox-pin-reset.path" "$here/packaging/systemd/musicbox-pin-reset.service" /etc/systemd/system/
install -m 0644 "$here/packaging/systemd/musicbox-overlay@.service" /etc/systemd/system/
install -d -m 0755 /etc/musicbox
[ -e /etc/musicbox/schedules.json ] ||
	install -m 0644 "$here/schedules.example.json" /etc/musicbox/schedules.json
install -m 0644 "$here/packaging/systemd/musicboxd.service" /etc/systemd/system/

step "Web UI"
rm -rf /usr/share/musicbox/web
install -d -m 0755 /usr/share/musicbox
cp -R "$here/web" /usr/share/musicbox/web
chmod -R a+rX /usr/share/musicbox/web
[ -e /etc/caddy/Caddyfile.orig ] || cp /etc/caddy/Caddyfile /etc/caddy/Caddyfile.orig 2>/dev/null || true
install -m 0644 "$here/packaging/caddy/Caddyfile" /etc/caddy/Caddyfile
# Caddy reaches musicboxd's socket through the musicbox group.
usermod -a -G musicbox caddy

step "Services"
systemctl daemon-reload
udevadm control --reload
systemctl enable mpd.socket musicbox-rtc-save.timer musicboxd.service
systemctl enable --now musicbox-pin-reset.path
systemctl enable --now bluealsa.service 2>/dev/null || true
systemctl restart systemd-journald
# Restarting mpd.socket while mpd.service runs is refused, leaving MPD
# without socket activation (#8): stop both, then start them.
systemctl stop mpd.service mpd.socket
systemctl start mpd.socket mpd.service
systemctl restart musicboxd.service
systemctl enable caddy.service
systemctl restart caddy.service

step "Done"
echo "Schedules and settings live in /data/musicbox/musicbox.db. On first start musicboxd"
echo "imports /etc/musicbox/schedules.json if present; after that, edit them in the web UI."
echo "Logs:   journalctl -u musicboxd -f"
echo "Open:   http://$(hostname).local/"
if [ "${reboot_needed:-}" ]; then
	echo
	echo "config.txt changed (backup: $CONFIG.pre-musicbox). Reboot to enable the DAC, RTC and pins: sudo reboot"
fi
