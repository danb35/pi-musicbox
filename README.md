# pi-musicbox

A scheduled music player for a Raspberry Pi Zero 2 W. It plays your own
music at sunset (or sunrise, dusk, a fixed time…) through an I2S DAC and
amplifier or a Bluetooth speaker, runs happily off a solar-charged
battery, and is set up and run entirely from a phone.

It was built for an outdoor holiday display: "from Nov 25 to Jan 6, start
15 minutes before sunset and play the holiday playlist for four hours",
but works for anything that should play on a schedule.

> **Status:** pre-release. Everything here runs on a Pi, but hasn't yet been
> tested with the full set of external hardware (DAC, amplifier, RTC,
> battery monitor) connected. No release has been published yet, so the
> installers below need a locally built package or image for now.

## Features

- **Schedules in plain language:** start at sunrise, sunset, civil dawn or
  dusk (with an offset), or a fixed time; stop after a duration, at a
  time or event, or at the end of the playlist; limit to date ranges and
  days of the week. A 7-day preview shows the actual times.
- **Local music only:** MP3, AAC/M4A, FLAC, OGG, Opus and WAV, uploaded
  from a phone or by drag-and-drop. Playlists can be reordered by
  dragging, and files can be dropped straight into a playlist. Playback
  never depends on the internet.
- **Phone-friendly web UI** at `http://<name>.local`, with live status.
- **Setup hotspot:** if the box can't join a known Wi-Fi network, it starts
  its own (`MusicBox-XXXX`) with a captive-portal page to pick your
  network.
- **Outputs:** an I2S DAC (PCM5102A by default; others selectable), USB
  audio, HDMI where available, or a paired Bluetooth speaker, with a test
  sound.
- **Battery-aware:** switches the amplifier off when not playing, tracks
  charge with an INA226 monitor, cuts back or skips shows when the battery
  is low, and shuts down cleanly before the battery's BMS would cut power.
- **Robust outdoors:** resumes the right show after a power cut, keeps time
  with a DS3231 real-time clock, honours quiet hours and a volume cap, and
  can run with a read-only system partition to protect the SD card.
- **Optional extras:** a PIN for the web UI, and a physical button and
  status LED.

## Hardware

| Part | Notes |
|---|---|
| Raspberry Pi Zero 2 W | Other 64-bit Pis should work too |
| PCM5102A I2S DAC | Line-level output; needs an amplifier |
| DS3231 RTC module | Strongly recommended: keeps schedules right without internet |
| Amplifier + speakers | e.g. a TPA3116D2 board, its 12 V supply switched by a GPIO-driven P-MOSFET |
| Optional: INA226 + DS18B20 | Battery charge and temperature monitoring |
| Optional: button + LED | Play/stop, recovery, status |

The full parts list, power wiring (battery, solar, fuses, buck converter)
and reasoning are in [DESIGN.md §3](DESIGN.md#3-hardware). The wiring at a
glance:

- [`docs/wiring.svg`](docs/wiring.svg): power and signal wiring
- [`docs/gpio-header.svg`](docs/gpio-header.svg): every pin on the 40-pin
  header and what connects to it

| Function | GPIO (pin) |
|---|---|
| I2C SDA / SCL (RTC, INA226) | 2 (3) / 3 (5) |
| 1-Wire (DS18B20) | 4 (7) |
| Amp power switch | 17 (11) |
| I2S BCK / LRCK / DIN (DAC) | 18 (12) / 19 (35) / 21 (40) |
| Status LED | 22 (15) |
| Amp fault (`FAULTZ`, optional) | 23 (16) |
| Button | 27 (13) |

None of the add-ons are required to try it: without a DAC it can play
through a USB audio adapter or a Bluetooth speaker.

## Installing

There are two ways to install: a ready-made SD-card image, or a package
for an existing Raspberry Pi OS Lite install.

### Option 1: SD-card image (recommended)

The image is 64-bit Raspberry Pi OS Lite (Debian 13 "trixie") with
pi-musicbox installed. On first boot it gives the music its own partition
(`/data`), which is what makes the "Protect the SD card" option possible.

1. Get the image (`pi-musicbox-<version>.img.xz`). Until releases are
   published, [build it](#building-from-source).
2. Flash it with [Raspberry Pi Imager](https://www.raspberrypi.com/software/)
   ("Use custom") or any image writer.
3. Optional: to log in over SSH, add a user before first boot by editing
   `user-data` on the card's `bootfs` partition (cloud-init format), e.g.

   ```yaml
   #cloud-config
   users:
   - name: alice
     groups: users,adm,sudo,audio,netdev,video,gpio,i2c,spi
     shell: /bin/bash
     lock_passwd: true
     sudo: ALL=(ALL) NOPASSWD:ALL
     ssh_authorized_keys:
     - "ssh-ed25519 AAAA… alice@laptop"
   runcmd:
   - [ systemctl, enable, --now, ssh ]
   ```

   Without this, there is no login and SSH is off; everything is done from
   the web UI.
4. Put the card in the Pi and power it on. The first boot takes a few
   minutes. Then follow [First-time setup](#first-time-setup).

### Option 2: on an existing Raspberry Pi OS Lite

Needs 64-bit Raspberry Pi OS Lite based on Debian 13 (trixie) or newer.

Once a release is published, one line installs or upgrades it:

```bash
curl -fsSL https://raw.githubusercontent.com/danb35/pi-musicbox/master/packaging/get-musicbox.sh | sudo sh
```

With a package you built or downloaded yourself:

```bash
sudo apt install ./musicbox_<version>_arm64.deb
```

This pulls in MPD, BlueALSA, NetworkManager and the rest. It sets
up the DAC, RTC and pins in `/boot/firmware/config.txt`, so reboot once
afterwards. Then open `http://<hostname>.local/`.

The web UI is served by musicboxd itself on port 80, so the Pi shouldn't
run another web server.

On this kind of install `/data` lives on the system partition, so the
read-only option isn't available. Removing the package keeps your music
and settings in `/data`.

## First-time setup

1. **Connect it to Wi-Fi.** If the box doesn't know any network nearby,
   about a minute after boot it starts a hotspot called `MusicBox-XXXX`,
   with the password **`musicbox`**. Join it from a phone; a setup page
   should open by itself (if not, browse to `http://10.42.0.1/`). Pick
   your network, enter its password, and the box switches over.
   (If you set up Wi-Fi when flashing the card, it joins that directly.)
2. **Open the UI** at `http://musicbox.local/` (or whatever you named it)
   from a phone or computer on the same network.
3. **Settings → Location and time:** search for your town. Sunrise and sunset times
   come from this, and schedules use its time zone.
4. **Settings → Speaker:** choose the output and play the test sound.
5. **Music:** upload some songs, then make a playlist under **Playlists**.
6. **Schedules:** add a schedule and check the 7-day preview.

Also worth a look in Settings: the setup hotspot's name and password, the
device name, quiet hours, a volume limit, and a PIN.

## Day to day

- **Home** shows what's playing, the next show, and status chips for Wi-Fi,
  clock, output and battery. Play, stop and volume are there too. Playing
  or stopping by hand takes over from the schedule until its next start
  or stop (or until you tap Resume schedule).
- **Button** (if fitted): a short press plays or stops. Holding it for
  10 seconds is the recovery path: it turns off the PIN and starts the
  setup hotspot.
- **Status LED** (if fitted): solid while playing, a short blip every few
  seconds when idle.
- **Battery** (with an INA226): the Battery page shows charge, a 7-day
  history and the low-battery settings: when to turn shows down and
  shorten them, skip them, or shut down.

### Turning it off

Use **Settings → Shut down** before unplugging the box, so the SD card
isn't damaged. The music fades out and the Pi powers off; its green
light flashes slowly several times, comes on for a second, then goes out.
Unplug it after that. It can't be turned back on from the UI: unplug it
and plug it back in. No shows play while it's off.

### Forgot the PIN?

Hold the button for 10 seconds, or put the SD card in a computer and
create an empty file called `musicbox-reset-pin` (or
`musicbox-reset-pin.txt`) on the `bootfs` partition, then boot the box.
The PIN is turned off within a minute.

### Protect the SD card (read-only mode)

On the SD-card image, **Settings → Protect the SD card** makes the system
partition read-only after a reboot: changes to it are discarded at every
restart, so sudden power loss can't corrupt it. Music, playlists,
schedules and settings live on `/data` and are kept as normal.

While it's on, changes that live on the system partition (joining or
forgetting Wi-Fi networks, renaming the box, pairing speakers, changing
the DAC) are refused with an explanation; turn it off, make the change,
and turn it back on.

## Troubleshooting

- **Can't find `musicbox.local`:** some Android phones and older Windows
  machines don't resolve `.local` names. Use the box's IP address from
  your router instead.
- **No hotspot:** the box only starts it when it can't reach a known
  network, after about a minute. Holding the button for 10 seconds forces
  it.
- **Logs** (with SSH): `journalctl -u musicboxd`, `journalctl -u mpd`.

## Building from source

Requirements: Go (see `go.mod`) and Docker. The web UI is built with Node
in Docker, and the package with `dpkg-deb` in a Debian container.

```bash
make test   # go vet + tests
make deb    # dist/musicbox_<version>_arm64.deb
```

Dev builds are versioned `<VERSION>+git<sha>`; `make deb RELEASE=1` uses
[`VERSION`](VERSION) alone.

The SD-card image is built with [pi-gen](https://github.com/RPi-Distro/pi-gen)
in Docker (natively on arm64 hosts such as Apple Silicon Macs, under QEMU
elsewhere). It takes the better part of an hour and about 10 GB of Docker
disk:

```bash
make deb
image/build.sh   # image/work/pi-gen/deploy/pi-musicbox-<version>.img.xz
```

### Layout

| Path | What's there |
|---|---|
| `cmd/musicboxd` | The service: web server, scheduler, MPD control, API, Wi-Fi, power, button/LED |
| `cmd/musicbox-helper` | The few root-only actions (DAC overlay, read-only switch, PIN reset) |
| `cmd/musicbox-schedule` | CLI that prints what a schedule file would do |
| `internal/` | Go packages (scheduler, mpd, api, store, netwatch, power, outputs, …) |
| `web/` | The Svelte web UI |
| `packaging/` | The `.deb`: systemd units, MPD config, polkit rules, installer |
| `image/` | pi-gen stage and build script for the SD-card image |
| `docs/` | Wiring diagrams |

[DESIGN.md](DESIGN.md) is the detailed design: architecture, scheduler
rules, networking, power management, and a log of decisions.

## License

[GPL-3.0](LICENSE).

## Credits

- City data for the location search: © [GeoNames](https://www.geonames.org/),
  licensed under [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/).
- Built on [MPD](https://www.musicpd.org/),
  [BlueALSA](https://github.com/arkq/bluez-alsa),
  [NetworkManager](https://networkmanager.dev/) and
  [Svelte](https://svelte.dev/).
