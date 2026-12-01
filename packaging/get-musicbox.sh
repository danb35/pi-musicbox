#!/bin/sh
# One-line installer for pi-musicbox on 64-bit Raspberry Pi OS Lite (Debian 13+):
#
#   curl -fsSL https://raw.githubusercontent.com/danb35/pi-musicbox/master/packaging/get-musicbox.sh | sudo sh
#
# Downloads the newest release's .deb from GitHub and installs it with apt,
# which pulls in MPD, BlueALSA, NetworkManager and the rest. Safe to run again to
# upgrade. Set MUSICBOX_DEB_URL to install a specific .deb instead.
set -eu

repo=danb35/pi-musicbox
say() { printf 'musicbox: %s\n' "$*"; }
die() { say "$*" >&2; exit 1; }

[ "$(id -u)" = 0 ] || die "run as root: curl -fsSL … | sudo sh"
[ "$(dpkg --print-architecture)" = arm64 ] || die "needs 64-bit Raspberry Pi OS (arm64); this is $(dpkg --print-architecture)"
. /etc/os-release
[ "${ID:-}" = debian ] || [ "${ID_LIKE:-}" = debian ] || [ "${ID:-}" = raspbian ] || die "needs Raspberry Pi OS / Debian"
case "${VERSION_ID:-0}" in 1[3-9] | [2-9][0-9]) ;; *) die "needs Debian 13 (trixie) or newer; this is ${VERSION_ID:-unknown}" ;; esac
command -v curl >/dev/null || die "curl is missing (apt install curl)"

url=${MUSICBOX_DEB_URL:-}
if [ -z "$url" ]; then
	say "looking up the latest release"
	url=$(curl -fsSL "https://api.github.com/repos/$repo/releases/latest" |
		sed -n 's/.*"browser_download_url": *"\([^"]*_arm64\.deb\)".*/\1/p' | head -1)
	[ -n "$url" ] || die "no .deb found in the latest release of $repo"
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
deb="$tmp/$(basename "$url")"
say "downloading $(basename "$url")"
curl -fsSL -o "$deb" "$url"
dpkg-deb --info "$deb" >/dev/null 2>&1 || die "the download isn't a valid .deb"
chmod 0644 "$deb"

say "installing (this pulls in MPD, BlueALSA and friends; a few minutes on a Zero 2 W)"
apt-get update -qq
DEBIAN_FRONTEND=noninteractive apt-get install -y "$deb"

say "done. Open http://$(hostname).local/ on a phone or computer on the same network."
if grep -q '^# >>> musicbox >>>' /boot/firmware/config.txt 2>/dev/null && [ ! -e /dev/i2c-1 ]; then
	say "reboot once to enable the DAC, RTC and pins: sudo reboot"
fi
