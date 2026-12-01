#!/bin/sh
# Build the prebuilt pi-musicbox SD-card image with pi-gen in Docker:
#
#   image/build.sh [path/to/musicbox_<version>_arm64.deb]
#
# Without an argument it uses the newest dist/musicbox_*_arm64.deb (run
# `make deb` first). Output: image/work/pi-gen/deploy/*.img.xz. Takes an hour
# or more and roughly 10 GB of Docker disk; needs Docker with --privileged
# (Docker Desktop is fine) and runs natively on arm64 hosts, under QEMU
# elsewhere.
set -eu

here=$(cd "$(dirname "$0")" && pwd)
# pi-gen's arm64 branch, pinned.
PIGEN_REPO=https://github.com/RPi-Distro/pi-gen.git
PIGEN_REF=ac7da68984dee90bee0e581a3dd2af067ec824bd

deb=${1:-$(ls -t "$here"/../dist/musicbox_*_arm64.deb 2>/dev/null | head -1)}
[ -n "$deb" ] && [ -f "$deb" ] || { echo "no .deb: run make deb first" >&2; exit 1; }
version=$(basename "$deb" | sed 's/^musicbox_\(.*\)_arm64\.deb$/\1/')

work=$here/work
pigen=$work/pi-gen
if [ ! -d "$pigen/.git" ]; then
	mkdir -p "$work"
	git init -q "$pigen"
	git -C "$pigen" remote add origin "$PIGEN_REPO"
fi
git -C "$pigen" fetch -q --depth 1 origin "$PIGEN_REF"
git -C "$pigen" checkout -q -f "$PIGEN_REF"
git -C "$pigen" clean -q -fdx -e deploy

rm -rf "$pigen/stage-musicbox"
cp -R "$here/stage-musicbox" "$pigen/"
cp "$deb" "$pigen/stage-musicbox/00-musicbox/files/musicbox.deb"
# Only the musicbox stage makes an image.
touch "$pigen/stage2/SKIP_IMAGES"
{
	cat "$here/config"
	echo "IMG_FILENAME=pi-musicbox-$(echo "$version" | tr + -)"
	echo "ARCHIVE_FILENAME=pi-musicbox-$(echo "$version" | tr + -)"
} >"$pigen/config"

cd "$pigen"
# pi-gen's PRESERVE_CONTAINER=1 and CONTINUE=1 pass through, for resuming
# after a failed build.
./build-docker.sh
ls -l deploy/
