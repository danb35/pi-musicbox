# pi-musicbox — Design

A standalone, scheduled music player for a Raspberry Pi Zero 2 W running
Raspberry Pi OS Lite, playing local files through a PCM5102A I2S DAC, managed
from a simple mobile-friendly web UI.

**Primary application:** outdoor holiday display — music starts around sunset,
runs for a set time, and only during a seasonal date range. It runs off-grid:
a **LiFePO4 battery with solar charging** powers both the Pi and the amplifier,
so the design treats energy as a budget (§9). The design should
remain general enough to release publicly (other DACs, Bluetooth, other Pi
models).

Status: design draft, 2026-11-29.

---

## 1. Goals and non-goals

### Goals

- Play scheduled music with start/stop triggers that include **sunrise,
  sunset, civil dawn/dusk (± offset)**, **fixed times**, **durations**
  ("stop after 3 hours"), and **end of playlist**.
- Output to a **PCM5102A** DAC by default; support other targets (other I2S
  DACs, USB DACs, HDMI, 3.5 mm jack on larger Pis, Bluetooth speakers).
- Play from **local storage only** — no network dependency for playback or
  scheduling.
- Web UI usable by non-technical people on phones and desktops: upload/delete
  music, manage playlists, play immediately, manage schedules, manage Wi-Fi.
- Join known Wi-Fi networks at boot; if none work, start a **setup hotspot**
  that gives full access to the UI.
- Advertise as **`<hostname>.local`** via mDNS.
- Play common formats, especially **MP3** and **AAC** (also M4A, FLAC, OGG,
  Opus, WAV).
- Survive the abuse of outdoor use: sudden power loss, cold, weak Wi-Fi.
- Be **battery-aware**: switch the amplifier off when not playing, keep idle
  draw low, cut back or skip playback when the battery is low, and shut down
  cleanly before the BMS cuts power.

### Non-goals (for now)

- Streaming services, internet radio, or network-dependent playback.
- Multi-room sync (Snapcast could be added later as an output).
- Light-show sequencing (see §2: FPP already does that well).
- HTTPS on the LAN (see §8.4).

---

## 2. Existing projects considered

| Project | What it covers | Why not as the whole solution |
|---|---|---|
| **moOde** | MPD, I2S DACs, library, playlists, hotspot fallback, BT | Own image; dense UI; clock-radio is fixed-time only |
| **Volumio** | Similar, plugin ecosystem | Heavy (Node) for 512 MB; no solar schedules |
| **myMPD** | Very light mobile MPD client, timers, Lua scripts | UI too busy for target users; fixed-time timers |
| **Falcon Player (FPP)** | Holiday-display player with sunset-relative schedules and audio | Built around light sequencing; own image; UI aimed at display hobbyists, not casual users |
| **comitup / balena wifi-connect** | Fallback AP + Wi-Fi config with NetworkManager | Separate web server/UI on :80; breaks the single unified UI |

**Decision:** use **MPD** as the playback engine and build a thin custom
service for scheduling, Wi-Fi, outputs, and the UI. If the display ever needs
synchronized lights, FPP is the better tool for that job; this project could
then act as a simpler audio-only companion.

Optional: **myMPD** can be installed alongside at `/advanced` for power users
at negligible cost.

---

## 3. Hardware

| Item | Notes |
|---|---|
| Raspberry Pi Zero 2 W | 512 MB RAM, quad A53, single 2.4 GHz radio shared by Wi-Fi + BT, no analog audio |
| PCM5102A I2S DAC module | Line-level output only — needs an amplifier |
| DS3231 RTC module | **Required.** I2C on GPIO2/3 (no conflict with I2S) |
| Amplifier + outdoor speakers | **TPA3116D2** class-D board, 4.5–26 V, running directly from the 12.8 V battery (no converter); line level from the DAC |
| LiFePO4 battery (internal BMS) | **ABKpower 12 V 20 Ah** (12.8 V, 256 Wh): 20 A BMS, 75 A peak, M5 terminals, IP65, 7.17 × 3.03 × 6.69 in, 5 lb. No Bluetooth or data port (§9.3). No low-temperature charge protection listed (§9.5) |
| Solar panel + charge controller | MPPT with LiFePO4 profile |
| 12 V → 5 V buck converter | ≥3 A, low quiescent current, for the Pi |
| Amp power switch | P-MOSFET high-side switch on the amp's 12 V supply, turned on through an NPN by a GPIO (§9.2). The board in hand doesn't break out `SDZ` |
| Battery monitor | **INA226** module with an onboard **R002 (2 mΩ)** metal-strip shunt (±41 A range), ring-lug pads + screw terminals, on I2C. Goes in the battery **+** lead, after F1 (§3.1, §9.3) |
| DS18B20 waterproof probe | Battery temperature on 1-Wire (GPIO4), taped to the battery (§9.5) |
| Fuses (blade or ANL holders) | F1 15 A at battery +, F2 per controller, F3 5 A amp, F4 3 A buck |
| Low-voltage disconnect | ≈12.0 V cut / ≈13.2 V reconnect, or the controller's LOAD output if suitable (§9.4) |
| Optional: momentary button, LED | Play/stop, force hotspot, status (§7.7) |

### 3.1 Wiring

![Wiring diagram](docs/wiring.svg)

[`docs/wiring.svg`](docs/wiring.svg) shows both halves: the 12.8 V power
wiring (fuses, LVD, shunt, buck, amp) and the Pi's signal wiring. The tables
below are the authoritative pin list.

![GPIO header connections](docs/gpio-header.svg)

[`docs/gpio-header.svg`](docs/gpio-header.svg) is the build sheet for the
header. It shows every one of the 40 pins, as seen with the microSD end up,
and what connects to it, plus a card per module listing module pin → header
pin. Regenerate it with `python3 docs/gpio-header.py docs/gpio-header.svg`
after changing a pin.

**Power and ground pins per module** (as in `wiring.svg`; the GPIO table
below sets only the signal pins):

| Module | Power | Ground |
|---|---|---|
| Buck converter (5 V in) | 5V [2] (or [4]) | GND [39] |
| PCM5102A DAC | 3V3 [1] (5 V if the module has a regulator) | GND [6] |
| DS3231, INA226, DS18B20 (shared; splice near the header or use the DS3231's pass-through) | 3V3 [17] | GND [9] |
| Button and status LED (shared) | — | GND [14] |

Spare: 5V [4], GND [20], [25], [30], [34]. The amp's control lines share
ground through the non-isolated buck converter and the DAC's audio ground,
so they don't need a separate header ground.

**GPIO allocation** (physical pin in brackets):

| Function | GPIO | Notes |
|---|---|---|
| I2C SDA / SCL | 2 [3] / 3 [5] | DS3231 (0x68) + INA226 (0x40) |
| 1-Wire | 4 [7] | DS18B20; 4.7 kΩ pull-up to 3V3 |
| Amp power switch | 17 [11] | High = amp on; through 4.7 kΩ to the NPN's base, 100 kΩ base → GND |
| I2S BCK / LRCK / DIN | 18 [12] / 19 [35] / 21 [40] | PCM5102A |
| Status LED | 22 [15] | Through 330 Ω to GND |
| Amp `FAULTZ` (optional) | 23 [16] | Open-drain from amp; internal pull-up. Not broken out on the board in hand: leave unconnected |
| Button | 27 [13] | To GND; internal pull-up |
| 3V3 | [1], [17] | DAC, RTC, INA226, DS18B20 |
| 5 V in | [2] or PWR micro-USB | From the buck converter |

Free for later: GPIO 5, 6, 12, 13, 16, 20, 24, 25, 26 (GPIO 14/15 UART kept
free for a debug console).

**PCM5102A** (typical purple/red breakout):

| DAC pin | Pi pin |
|---|---|
| VIN | 3.3 V or 5 V (per module; most have an onboard regulator) |
| GND | GND |
| BCK | GPIO18 (pin 12) |
| LRCK / LCK | GPIO19 (pin 35) |
| DIN | GPIO21 (pin 40) |
| SCK | GND (use internal PLL) — often a solder jumper |
| XSMT | High (3.3 V) or the DAC stays muted — often a solder jumper |
| FMT, FLT, DEMP | Low (defaults) |

**DS3231:** VCC→3.3 V, GND→GND, SDA→GPIO2 (pin 3), SCL→GPIO3 (pin 5).

**DS18B20:** VDD→3.3 V, GND→GND, DQ→GPIO4 (pin 7), with a 4.7 kΩ resistor
from DQ to 3.3 V. Use the waterproof (stainless-sleeve) version and tape or
strap it to the battery case. Readable at
`/sys/bus/w1/devices/28-*/temperature` (millidegrees C); no Go library
needed.

**Grounds and fuses:** every negative (controller BAT−, LVD, amp, buck)
goes to battery −. The shunt is in the + lead (below), so nothing on the
negative side is special. The buck must be non-isolated, so the Pi, DAC and
amp share that ground.
Fuse each branch from the battery + side as in the diagram, and size wire to
its fuse.

**Amp switch:** a P-MOSFET high-side switch in the amp's + supply, after
F3 (§9.2):

| Part | Connection |
|---|---|
| P-MOSFET (e.g. IRF4905, TO-220, 55 V) | Source → F3 (battery +); drain → amp VCC |
| 10 kΩ | MOSFET gate → source (holds it off) |
| NPN (2N2222 / 2N3904) | Collector → 1 kΩ → MOSFET gate; emitter → GND |
| 4.7 kΩ | GPIO17 (pin 11, configurable) → NPN base |
| 100 kΩ | NPN base → GND |
| Optional 1 µF | MOSFET gate → source: slower turn-on, less inrush into the amp's capacitors |

GPIO17 high turns the NPN on, which pulls the gate to 0 V (V<sub>GS</sub>
≈ −12.8 V, within the ±20 V rating) and powers the amp. With the GPIO
floating or low, or the Pi unpowered, the 10 kΩ holds the MOSFET off, so the
amp stays off while the Pi boots, if it crashes, and after the battery
policy shuts it down. Switch the + side, not the ground: the amp's input
ground is shared with the DAC's, so a switched ground would leave the amp
grounded through the audio cable.

**INA226 module:** header VCC→3.3 V, GND→GND, SDA/SCL shared with the
DS3231 (DS3231 0x68, INA226 0x40 with the A0/A1 pads open).

- **Shunt:** the module's onboard **R002** (2 mΩ) metal-strip shunt; no
  external shunt needed. Range ±41 A (INA226 full scale 81.92 mV), resolution
  ~1.25 mA per bit — far finer than coulomb counting needs. Worst-case
  currents here: ~5–6 A briefly with the amp driven hard into 4 Ω, ~7 A
  charging from a 100 W panel. At 7 A the shunt dissipates ~0.1 W.
- **High-side placement:** battery + → F1 → module → node A (LVD, and F2 to
  the controller's BAT+).
- **Voltage input:** it's separate from the shunt, and not on the 4-pin
  header. On the board in hand it's the `V+` screw terminal (INA226 `VBUS`).
  Link `V+` to `Current +`, the terminal beside it, which is the battery side
  of the shunt. It carries almost no current, so thin wire is fine. Without
  it the voltage reads ~0 V. Leave `V−` empty: it's the module's ground,
  already connected through the header's GND pin. Never use it as a return
  for a load. (Earlier versions of this section said VBUS was tied to the
  shunt on the board; on this one it isn't.)
- **Verify on the bench:** with the module powered from 3.3 V and 12 V on the
  shunt, read the bus-voltage register (`i2cget -y 1 0x40 0x02 w`, bytes
  swapped, ×1.25 mV) and confirm it matches the battery. If it reads 0,
  check the `V+` link.
- **Polarity:** battery side = IN+, load side = IN− → discharge reads
  positive. Check which terminal is which on the board; the software sign
  is a setting either way.
- **Connections:** use ring lugs on the two bolt pads for the battery current
  (the screw terminals are fine at these currents, but lugs are more robust
  for a season outdoors). The controller's BAT+ must be on the **load side**
  so charging current is measured too.
- The battery's 20 A BMS limit is the hard ceiling; normal loads stay well
  under half of it.

### 3.2 `/boot/firmware/config.txt`

```ini
dtparam=audio=off
dtoverlay=hifiberry-dac
dtparam=i2c_arm=on
dtoverlay=i2c-rtc,ds3231
gpio=17=op,dl            # amp power switch: output, driven low (off) from firmware boot
gpio=22=op,dl            # status LED off until musicboxd starts
gpio=23,27=ip,pu         # amp FAULTZ and button: inputs with pull-ups
dtoverlay=w1-gpio        # 1-Wire on GPIO4 (default) for the DS18B20
dtparam=act_led_trigger=none
dtparam=act_led_activelow=on   # ACT LED off (Zero 2 W); saves a little, less glow at night
```
Then remove `fake-hwclock` so it doesn't fight the RTC
(`apt purge fake-hwclock`), and let `systemd-timesyncd` correct the RTC
whenever a network is available.

The `musicbox` package (§14 Phase 7) does all of this on a fresh Pi OS
Lite. Its `postinst` runs [`/usr/lib/musicbox/setup`](packaging/setup),
which:
- adds the block above between markers in `config.txt`, keeping a DAC
  chosen in the UI;
- sets up the `musicbox` user and the `/data` directories;
- enables the services.

It `Conflicts:` with `fake-hwclock`. It also ships the RTC units, and an MPD
drop-in pointing at `/etc/musicbox/mpd.conf`, so the `mpd` package's own
config is left alone. (Phases 1–6 used a `packaging/install-pi.sh` script that
overwrote them; the package's `preinst` cleans up after it.)

- **RTC read at boot:** Debian's hwclock udev hook does nothing under
  systemd, so a udev rule starts `musicbox-rtc.service`
  (`hwclock --hctosys`) as soon as `/dev/rtc0` appears.
- **RTC write:** an hourly timer runs `hwclock --systohc`, but only while
  `timedatectl` reports NTP-synchronized, so a wrong system clock is never
  saved to the RTC.
- **MPD** keeps Debian's socket activation, limited to the unix socket and
  `127.0.0.1:6600` (not the LAN). `restore_paused` is on, so after a power
  cut it waits for `musicboxd` rather than resuming on its own.

---

## 4. Architecture

```
                         ┌───────────────── Pi Zero 2 W ─────────────────┐
 Phone / laptop  ──HTTP──► musicboxd (Go) :80                             │
 (hostname.local or      │  ├─ /              → static UI (Svelte build)  │
  10.42.0.1 in hotspot)  │  ├─ /api/…         → API, /api/events (SSE)    │
                         │  ├─ captive-portal probes → redirect to /      │
                         │  ├─ library / uploads    → /data/music         │
                         │  ├─ playlists            → MPD stored playlists│
                         │  ├─ scheduler (solar + fixed + duration)       │
                         │  ├─ netwatch             → NetworkManager D-Bus│
                         │  ├─ outputs / Bluetooth  → MPD, BlueZ D-Bus    │
                         │  ├─ power    → amp GPIO, INA226 (I2C)          │
                         │  ├─ system (hostname, tz, time, reboot)        │
                         │  └─ settings  → /data/musicbox/musicbox.db     │
                         │            │ MPD protocol (unix socket)        │
                         │           MPD ──► ALSA ──► I2S ──► PCM5102A    │
                         │             └──► BlueALSA ──► BT speaker       │
                         │  avahi-daemon (mDNS)   NM + dnsmasq (hotspot)  │
                         └────────────────────────────────────────────────┘
```

### 4.1 Components

| Component | Source | Role |
|---|---|---|
| MPD | Debian package | Decoding, playback, outputs, software volume, stored playlists |
| musicboxd | **this project (Go)** | Web server (UI, API, captive portal), scheduler, Wi-Fi, outputs, system settings |
| Web UI | **this project (Svelte)** | Static SPA, built at release time |
| NetworkManager | Pi OS default | Wi-Fi client profiles + hotspot (with `dnsmasq-base`) |
| avahi-daemon | Pi OS default | `hostname.local` |
| BlueZ + BlueALSA | Debian (`bluez`, `bluez-alsa-utils`) | Bluetooth A2DP output without PipeWire |
| systemd-timesyncd | Pi OS default | NTP when online; keeps RTC accurate |

### 4.2 Resource budget (approx.)

MPD ~20–65 MB (depends on the library), musicboxd ~15–25 MB,
NM/avahi/BlueALSA ~20 MB. (Caddy, used until 2026-12-01, took ~35 MB.)
Comfortable within 512 MB. 64-bit Pi OS Lite is fine; 32-bit would save a
little RAM if ever needed.

---

## 5. Backend: musicboxd (Go)

### 5.1 Why Go

Single static binary, low memory, trivial cross-compilation
(`GOOS=linux GOARCH=arm64`), and clean packaging as a `.deb` for public
release.

### 5.2 Libraries (candidates)

| Need | Library | Notes |
|---|---|---|
| HTTP routing | `net/http` (Go 1.22+ patterns) | No framework needed |
| MPD client | `github.com/fhs/gompd/v2` | Includes `idle` watcher |
| Solar times | `github.com/sixdouglas/suncalc` | Port of suncalc.js; gives sunrise/sunset **and** dawn/dusk. Validate against NOAA for a few dates/latitudes |
| D-Bus | `github.com/godbus/dbus/v5` | Base for NM, BlueZ, hostnamed, timedated, logind |
| NetworkManager | `github.com/Wifx/gonetworkmanager/v2` | Or direct D-Bus calls |
| Tag reading | `github.com/dhowden/tag` | Titles/artists/duration for the UI (MPD also provides this) |
| SQLite | `modernc.org/sqlite` | Pure Go — no cgo, keeps cross-compiling easy |
| PIN hashing | `golang.org/x/crypto/argon2` or `bcrypt` | |
| GPIO | `github.com/warthog618/go-gpiocdev` | Character-device GPIO (no sysfs) for amp switch, button, LED |
| I2C | `periph.io/x/conn` + `periph.io/x/devices` | INA226 (driver included) |

Timezones come from the system tzdata (`time.LoadLocation`); embed
`time/tzdata` as a fallback.

### 5.3 Process model

- Runs as system user `musicbox` (group `musicbox`; supplementary `audio`,
  `gpio`, `i2c`), via systemd unit.
- **Serves HTTP on port 80 itself** (`internal/web`), with only
  `CAP_NET_BIND_SERVICE` granted by the unit:
  - `/api/…` goes to the API, never compressed: `/api/events` is a live
    stream (issue #40).
  - Everything else is the UI from `/usr/share/musicbox/web`. Unknown
    paths get `index.html` (single-page app), but a missing
    `/assets/…` file is a 404. Assets are cached for a year (their names
    carry a hash), `index.html` is revalidated, and text files over 512
    bytes are gzipped once and kept in memory.
  - Captive-portal probes from hotspot clients redirect to the UI (§8.2).
  - No read or write timeouts (slow uploads, the open stream); 10 s to read
    request headers.
  - This replaced Caddy (2026-12-01): Debian 13's Caddy 2.6 buffered the
    stream through its gzip encoder and crashed on `systemctl reload`
    with streams open, and it cost ~35 MB for a job this small.
  - `musicboxd -listen 127.0.0.1:8080 -web web/dist` runs it unprivileged
    for development; `-listen unix:/path` also works.
- Talks to MPD over `/run/mpd/socket`.
- Privileged actions via **polkit rules** for the `musicbox` user:
  NetworkManager, BlueZ, `org.freedesktop.hostname1`,
  `org.freedesktop.timedate1`, `org.freedesktop.login1` (reboot, power off).
- One small root helper, `musicbox-helper`, edits the DAC overlay in
  `/boot/firmware/config.txt`. *As built (Phase 5):* not through sudo, which
  the unit's `NoNewPrivileges=yes` rules out. Instead `musicboxd` starts
  the oneshot unit `musicbox-dac@<overlay>.service`; polkit allows the
  `musicbox` user to start only units matching that name. The helper
  accepts only whitelisted overlays and changes only the DAC line in the
  installer's marked block.
- MPD's outputs need no root: `/etc/mpd.conf` includes
  `/data/musicbox-mpd/outputs.conf` (owned by `musicbox`, readable by group
  `audio`). `musicboxd` writes that file and restarts MPD; polkit allows
  only `restart` of `mpd.service`.

### 5.4 API sketch

```
GET    /api/status                     now playing, volume, output, next event, clock state
GET    /api/events                     SSE stream (driven by MPD idle + scheduler)
POST   /api/play        {playlist, shuffle?, volume?}
POST   /api/stop
POST   /api/resume                     clear a manual override (§6.4)
POST   /api/next                       skip to the next song (from the top after the last one; 409 if stopped)
POST   /api/volume      {level}
GET    /api/library     ?q=
POST   /api/library     multipart upload (one file per request; progress client-side)
DELETE /api/library/{id}
GET    /api/playlists               POST /api/playlists
PUT    /api/playlists/{name}        DELETE /api/playlists/{name}
GET    /api/schedules               POST /api/schedules
PUT    /api/schedules/{id}          DELETE /api/schedules/{id}
POST   /api/schedules/{id}/run      play its playlist now, as a manual Play
GET    /api/schedules/preview       ?days=7  → resolved start/stop times
GET    /api/wifi                    current state, saved networks, hotspot settings
GET    /api/wifi/scan               networks in range
POST   /api/wifi/connect {ssid, psk}   202; joins in the background (§8.2 step 5)
DELETE /api/wifi/known/{name}       forget a saved network
PUT    /api/wifi/hotspot {ssid, psk}
POST   /api/wifi/hotspot/start      start the hotspot now
PUT    /api/system/hostname {hostname}
GET    /api/outputs                 outputs, default, DAC overlay state
PUT    /api/outputs/default {id}    output for manual Play
POST   /api/outputs/test {id}       test chime (409 while music plays)
PUT    /api/outputs/dac {overlay}   via the root helper; reboot to apply
GET    /api/bluetooth               POST /api/bluetooth/scan (15 s, 202)
POST   /api/bluetooth/{mac}/pair    POST /api/bluetooth/{mac}/connect   DELETE /api/bluetooth/{mac}
GET    /api/power                   battery SoC/voltage/current, charging, amp state, policy level
PUT    /api/power/settings          thresholds, amp GPIO, monitor type
GET    /api/system                  PUT /api/system {hostname, timezone, location}
POST   /api/system/time  {browser_time}   (only applied if clock unsynced, §6.5)
POST   /api/system/reboot           POST /api/system/shutdown (both fade out first, 202)
POST   /api/auth/login   {pin}      (only when a PIN is set)
```

Implemented in Phase 2 (`internal/api`): status, events, play/stop/resume/
volume, library, playlists, schedules (+ preview and run), and
`GET/PUT /api/system` for location, quiet hours and max volume (hostname and
clock come with Phase 3). Conventions:

- JSON in and out; unknown fields are rejected. Errors are
  `{"error": "..."}` with 400 (invalid input), 404, 409 or 500.
- `GET /api/events` sends a full `status` event on connect and after every
  change: player, mixer, playlists, library, schedules, settings. Bursts
  are coalesced (150 ms). It also sends a heartbeat comment every 25 s.
- `POST /api/play` checks the playlist exists. Volume defaults to the
  current volume, repeat to on. `POST /api/volume` is capped at
  `max_volume`.
- Renaming a playlist updates the schedules that use it. Deleting one that
  schedules use is refused (409), listing them.
- Uploads go to the top of `/data/music` with sanitized names. Only audio
  extensions are accepted, a name clash gets " (2)", and the free-space
  check runs before writing. Each upload is written to a temp file, fsynced
  and renamed. Deleting a song removes it from every playlist first and
  returns their names (§7.3).
- The preview flags windows that overlap another or touch quiet hours.

---

## 6. Scheduler

### 6.1 Data model

Stored in SQLite (shown as YAML for readability):

```yaml
id: 3
name: Holiday evening
enabled: true
days: [mon, tue, wed, thu, fri, sat, sun]
date_range: {from: "11-25", to: "01-06"}       # optional; recurs yearly; may wrap new year
start: {kind: solar, event: sunset, offset: -15m}
stop:  {kind: duration, value: 4h}
#  start kinds: time {at: "17:00"} | solar {event, offset}
#  stop kinds:  time | solar | duration {value} | end_of_playlist
playlist: Holiday Mix
shuffle: true
repeat: true
volume: 70
fade_in: 30s
fade_out: 30s
output: dac                                    # or a specific output id
fallback_output: dac                           # if output unavailable (e.g. BT speaker off)
```

Solar events: `sunrise`, `sunset`, `civil_dawn`, `civil_dusk`.

**Date range is first-class**, not an afterthought — it's what makes a
holiday display "set it up once in November and forget it."

Global settings that affect all schedules:

- `quiet_hours`: optional hard window (e.g. 22:00–07:00) during which nothing
  plays regardless of schedules — a neighbor-friendliness guard.
- `max_volume`: optional cap.
- **Battery policy** (§9.4): may lower volume, shorten, or skip a window. The
  reconciler treats it as one more input to the desired state, and the UI
  says why ("Skipped tonight: battery at 18%").

### 6.2 Engine

- No cron — solar times change daily.
- A single goroutine owns the schedule state:
  1. Compute every schedule's resolved windows for yesterday, today and
     tomorrow (yesterday catches windows that cross midnight).
  2. Determine the desired state *now* (which schedule, if any, should be
     playing).
  3. Reconcile with MPD (start/stop/fade).
  4. Sleep until `min(next transition, 60 s)`, or until woken by a schedule
     edit, manual action, or clock change.
- Reconciliation-based (desired vs. actual) rather than event-based, so it is
  naturally correct after **reboots, power cuts, clock corrections, and
  edits**. If power returns at 18:30 inside a 16:15–20:15 window, playback
  resumes at 18:30.
- **Whose playback it is:** the reconciler only stops playback it started
  (or that a manual Stop targets), so another MPD client such as myMPD can
  be used between shows. Quiet hours suppress *schedules*; they don't stop
  someone else's playback.
- **Playback that ends on its own** (end of playlist, an empty or missing
  playlist, another client pressing stop) ends that window for the night:
  the reconciler doesn't fight it or retry every tick. A missing MPD is
  different: it retries every 5 s and starts the show when MPD is back.
- A daemon restart mid-show carries on: if MPD is already playing exactly
  the window's stored playlist, the reconciler adopts it instead of
  restarting it. The amp still goes off when the old process exits (§9.2).
  The new one mutes MPD, switches the amp on, waits the lead time and
  ramps the volume back over 2 s, so the amp never comes on into
  full-volume audio. Measured on the Pi: about 0.2 s with the amp off,
  then 3.5 s back to full volume. Windows that ended early are saved in
  the database (pruned after two days), so a reboot doesn't restart a show
  whose playlist already ran out.
- Fades are software volume ramps over MPD's `setvol` in 200 ms steps. A
  scheduled stop starts its fade-out at the stop time. Stopping restores the
  previous volume after `stop`, so the next client isn't silent.

### 6.3 Edge cases

| Case | Behaviour |
|---|---|
| Stop before start (e.g. sunset → 01:00) | Stop is on the following day |
| DST transitions | All computation in tz-aware `time.Time` in the configured zone |
| Sun doesn't rise/set (polar) | Skip that day; UI shows a warning on the schedule |
| Overlapping schedules | UI warns on save; at runtime the later-starting window wins |
| Date range wraps year (11-25 → 01-06) | Handled explicitly |
| Duration stop with end-of-playlist and no repeat | Stops at whichever comes first |
| Output unavailable at start | Use `fallback_output`, log + show in UI |
| Start time skipped by DST (02:30 on spring-forward night) | Moved forward by the gap (03:30), never earlier |
| Stop is only end-of-playlist | Safety cap of 12 h after start |
| Weekday / date-range filter vs. a window crossing midnight | Filters apply to the day the window **starts**; a window starting on the last day of the range runs to its stop |
| Quiet hours vs. manual Play | Quiet hours only suppress schedules; a deliberate manual Play still works |

### 6.4 Manual override

- Manual **Play** or **Stop** suspends scheduler control until the next
  scheduled transition. The home screen says so plainly:
  "Playing manually — schedule resumes at 4:12 PM."
- A "Resume schedule" button clears the override immediately.
- "Next scheduled transition" means the next window start or stop, however
  far away. Quiet-hours edges don't count, because quiet hours only
  suppress schedules. If the next show is beyond the scheduler's
  yesterday–tomorrow horizon, the override's end is filled in as soon as
  the show comes into view.

### 6.5 Location and clock

- Location (lat/lon) is required for solar triggers. *Implemented:* the
  city search below, plus manual lat/lon and a time-zone picker (with
  "use this phone's time zone").
- Set via **city search**
  against a bundled GeoNames `cities15000` extract (~2 MB, embedded), with
  manual lat/lon as fallback. Browser geolocation is not available over plain
  HTTP.
  *Implemented:* `GET /api/system/cities?q=` searches the embedded GeoNames
  list (34,255 towns over 15,000 people; 905 KB gzipped, loaded on first
  search). It ignores accents ("zurich" finds Zürich) and ranks exact names,
  then names starting with the query, then word matches, larger towns first;
  "Springfield, IL" narrows by state or country code. Picking a result fills
  in latitude, longitude and time zone. The data is rebuilt with
  `tools/geonames-cities.py`; the GeoNames credit (CC BY 4.0) is shown under
  the results and in the README.
- Timezone defaults from the chosen city, editable.
- The **DS3231 RTC** keeps time across power loss without network. NTP
  corrects it whenever online.
- Belt-and-braces: the UI sends browser time on load. If `timedatectl`
  reports the clock unsynchronized *and* it differs by >60 s, musicboxd sets
  it (and the RTC). If the RTC is missing or reports an implausible time
  (before the build date), the UI shows a persistent "Clock may be wrong"
  banner and schedules show a warning.

---

## 7. Web UI

### 7.1 Principles

- Plain language ("Speaker", "Wi-Fi", "Music", never "ALSA" or "MPD").
- Large touch targets; works one-handed on a phone in the cold.
- Every schedule shows what it will **actually do**, in real times.
- Confirm only destructive actions.
- Static Svelte SPA served by musicboxd; live updates over SSE.
- **Implemented (Phase 2)** in `web/` with Svelte 5 + Vite. Routing is
  hash-based (`#/schedules/3`), so the server needs no route knowledge;
  the server still falls back to `index.html`. Times are always shown in the
  music box's time zone, not the phone's. Light and dark follow the phone.
  Built with Node in Docker (`make web`, image pinned to
  `node:24.22.3-alpine`), so a release needs only Go and Docker; the build
  output is about 100 KB of JS (35 KB gzipped).

### 7.2 Home

- Big Play/Stop, volume slider, current song.
- "Play now" playlist picker.
- Next-event card: "Holiday evening starts today at 4:12 PM (15 min before
  sunset) and plays for 4 hours."
- Status chips: Wi-Fi / hotspot, clock OK, output, **battery** (% and
  charging/discharging, if a monitor is configured).

### 7.3 Music

- Upload via phone file picker or desktop drag-and-drop, per-file progress.
- Search, delete, free-space indicator.
- Deleting a song removes it from playlists (with a note listing which).

### 7.4 Playlists

- Create / rename / delete; add songs via checkboxes; drag to reorder by a
  ⠿ handle. The handle uses pointer events, so it works on phones as well
  as with a mouse; rows slide aside, the page scrolls near the screen
  edge, and the arrow keys move a focused handle.
- **Upload straight into a playlist:** drop audio files on the playlist
  (or use "Upload into this playlist" on a phone). Each file is uploaded to
  the library with progress and appended to the playlist. For an existing
  playlist each file is saved into it as soon as it's uploaded, so leaving
  without pressing Save doesn't lose it (issue #38). A new playlist still
  needs Save, since it doesn't exist until it's named.
- Stored as MPD stored playlists (m3u in `/data/playlists`) — portable and
  inspectable.

### 7.4a Desktop song tables

On a window 800 px or wider (`screen.wide` in `web/src/lib/songs.svelte.js`)
the Music and Playlists pages use more width (1040 px) and show songs as a
table. Phones keep the two-line lists above; on a small screen the
columns and checkboxes would be too busy.

- **Columns:** Title, Artist, Album, Time. Click a heading to sort by it,
  and again to reverse; songs missing that field sort last.
- **Music:** checkboxes (with select-all for what the search shows) and
  **Delete selected**, which reports the playlists the songs were also
  removed from. Selection only ever acts on the songs currently shown.
- **Playlist editor:** the playlist's own table keeps the drag handles.
  Sorting by a heading *reorders the playlist* (Save keeps it); the
  heading shows the sort only while the order still matches it. Selected
  songs can be **removed from the playlist** (Save keeps it, like ✕) or
  **deleted from music** (confirmed, from every playlist, at once).
- **Add songs:** the same columns. Sorting there only changes the view.

### 7.5 Schedules

- Sentence-style builder:
  *Start* **[at sunset ▾] [15 min ▾] [before ▾]**
  *Stop* **[after ▾] [4 hours ▾]**
  *Between* **[Nov 25] and [Jan 6]** *on* **[every day ▾]**
  *Play* **[Holiday Mix ▾]** *shuffled* ☑ *volume* ━━●━━
- **7-day preview** with concrete times beneath the builder. It updates
  as the form changes, through `POST /api/schedules/preview` on the
  unsaved schedule.
- Enable/disable toggle per schedule; "Run now" to test.

### 7.6 Settings

- **Wi-Fi:** current connection + signal, scan list, join, forget, priority;
  hotspot name and password.
- **Speaker:** output picker, "Play test sound", Bluetooth pair/forget, DAC
  model (reboot required).
- **Location & time:** city, timezone, clock status.
- **Quiet hours / max volume.**
- **Power:** battery status and a 7-day history chart (SoC at start and end of
  each night's show, energy used per show); low-battery thresholds; amp
  switch on/off delays; battery capacity (Ah); monitor type (INA226 / none).
  *Implemented (Phase 4)* as a Battery page (`#/power`, linked from
  Settings and from the Home battery chip). It has status, a one-series
  chart of charge (voltage while estimating) with dashed Conserve/Skip
  lines and a hover crosshair, a per-show table (charge start → end, Wh)
  and the settings. Amp on/off delays are still `musicboxd` flags.
- **Device name** (hostname).
- **PIN:** off by default; when set, required for everything except viewing
  status (see §8.3).
- **Restart or shut down.** *Implemented (`internal/api/powerdown.go`).* Both
  ask first, then stop the music with its fade (waiting at most 20 s) and run
  `systemctl reboot` or `poweroff`. The shutdown question says the box stays
  off until it's unplugged and plugged back in, and names the running or next
  show. Status carries `going_down`, so every open page shows a "Shutting
  down" or "Restarting" screen until a fresh status arrives. The fade uses a
  manual stop, which isn't kept across a boot, so a show still in its window
  carries on afterwards. If a PIN is set, both need it.
  The page reopens the live stream itself (3 s after an error, or when the
  25 s pings stop), because browsers' own EventSource retry can give up for
  good on some errors. After a power cycle expect up to two minutes: about
  40 s to boot and join Wi-Fi, then the browser has to find the box again.

### 7.7 Optional physical controls

- Button: short press = play/stop (manual override); hold 10 s = force setup
  hotspot (recovery path if Wi-Fi details change).
- LED: solid = playing, slow blink = idle, fast blink = hotspot mode.

*Implemented (Phase 6, `internal/panel`):*
- **Short press** (< 1.5 s): stop if playing. If a show was stopped by
  hand inside its window, resume the schedule. Otherwise play the next
  show's playlist (or the first playlist) on the default output, at the
  current volume (capped by `max_volume`).
- **10 s hold:** recovery. The PIN is turned off (§8.3) and the setup
  hotspot starts (§8.2); the LED flashes rapidly for 2 s to confirm.
  Presses between 1.5 s and 10 s do nothing, so a long press doesn't
  stop the music by mistake.
- **Button input:** debounced 30 ms in the kernel, using the GPIO
  character device's edge events.
- **LED:** follows MPD's actual playing state. When idle it gives a short
  80 ms blip every 3 s, rather than a 50 % blink, to save power.
- **Amp FAULTZ** (GPIO23, open drain, internal pull-up): polled every 2 s.
  When it's low, the status reports `amp_fault` and Home explains it.
- **Pins:** each can be moved or turned off with a flag (`-button-gpio`,
  `-led-gpio`, `-faultz-gpio`).
- **Tested on the Pi** with pins driven by `pinctrl` (no hardware fitted):
  the LED blips idle and is solid while playing, two presses played then
  stopped, and FAULTZ low raised and then cleared the warning.

---

## 8. Networking

### 8.1 Known networks

Each known network is a NetworkManager connection profile (autoconnect,
priority). Profiles created by Raspberry Pi Imager's OS customisation land
there too, so pre-seeding Wi-Fi at flash time works with no extra steps.

### 8.2 netwatch (part of musicboxd)

1. At boot, wait up to **45 s** for NM to bring a Wi-Fi client connection to
   `connected`.
2. If none, activate the **hotspot profile**:
   - `802-11-wireless.mode=ap`, `ipv4.method=shared` (NM runs dnsmasq for
     DHCP), address `10.42.0.1`.
   - SSID `MusicBox-XXXX` (last 4 of MAC), **WPA2** with the fixed default
     password **`musicbox`** (decided 2026-11-30), documented and changeable
     in the UI. Because it's WPA2-protected, hotspot mode gets **full UI
     access**, not just a Wi-Fi page. Anyone who knows the project's default
     can join a box whose owner hasn't changed it; Settings shows the
     password so it can be changed and written on a label.
   - Profile details: WPA2-only (`proto rsn`, CCMP), 2.4 GHz, IPv6 off,
     **PMF disabled**. brcmfmac's AP mode rejects correct passwords with
     PMF on (#16). Never autoconnected; the watcher brings it up.
3. **Captive portal:**
   - `/etc/NetworkManager/dnsmasq-shared.d/musicbox-captive.conf`:
     `address=/#/10.42.0.1` (all DNS → the Pi).
   - musicboxd answers OS connectivity probes (`/generate_204`,
     `/hotspot-detect.html`, `/ncsi.txt`, `/connecttest.txt`, …) with a
     redirect to `http://10.42.0.1/`, so phones pop up the UI. Only
     requests from `10.42.0.0/24` are redirected. Verified with a phone:
     joining pops up the UI.
   - While the hotspot is on, Home leads with **"Connect the music box to
     Wi-Fi"**: a list of nearby networks to tap, plus "Other network…" for
     a hidden SSID. The radio can't scan while it's an access point, so the
     watcher scans just before bringing the hotspot up and remembers the
     list. In hotspot mode a live scan is tried first, and the remembered
     list (with its time) is the fallback.
4. **Retry known networks** every 5 min while in hotspot mode — but only when
   no hotspot clients are associated (the single radio can't scan without
   disrupting the AP). Concurrent AP+STA via a virtual `uap0` interface is
   avoided as unreliable on brcmfmac.
   - Only **authorized** stations count as clients (`iw station dump`). A
     phone retrying a wrong password would otherwise hold the box on the
     hotspot forever (#17).
   - A retry takes the hotspot down, waits 2 s, rescans, waits 4 s, then
     brings up each saved network in priority order. Trying at once fails
     within seconds because NM has no scan results right after AP mode
     (#19).
   - If something else takes the interface off the hotspot, the link-loss
     grace restarts from that moment (#18).
5. **Safe switching:** joining a new network from the UI shows, before acting:
   "MusicBox will now join *HomeWiFi*. Reconnect your phone to *HomeWiFi* and
   go to **http://musicbox.local**." musicboxd then tries the new profile for
   30 s; on failure it reverts to the previous connection or the hotspot.
6. **Link loss while running:** if a client connection drops and doesn't
   return within 5 min, fall back to the hotspot. Playback is unaffected
   either way.

### 8.3 Authentication

- Default: no PIN (trusted LAN, WPA2 hotspot).
- Optional numeric PIN (4–8 digits), hashed in SQLite. When set, a session
  cookie (HttpOnly, SameSite=Strict, long-lived) is issued on login; status
  and the next-event card remain visible without it, everything else
  requires it.
- Rate-limit PIN attempts (e.g. exponential backoff after 5 failures).
- PIN reset: hold the physical button 10 s (if fitted), or delete a file on
  the boot partition (`/boot/firmware/musicbox-reset-pin`) from another
  computer.

*Implemented (Phase 6, `internal/auth`):*
- **Storage:** the PIN is bcrypt-hashed. Sessions are random 256-bit tokens
  stored only as SHA-256 hashes (at most 50), lasting a year. Both live in
  the settings table.
- **Cookie:** `musicbox_session` is HttpOnly and SameSite=Strict, so it
  also blocks cross-site requests. It can't be Secure, because the box is
  plain HTTP (§8.4).
- **Without the PIN:** `GET /api/status`, `GET /api/events` and
  `GET /api/auth`, plus login and logout. Everything else returns
  `401 {"pin_required": true}`, and the UI's in-page PIN dialog takes it
  from there. It works in captive-portal sheets too.
- **Changing the PIN** (or turning it off) needs a session and logs out
  every other phone.
- **Rate limit:** 5 free tries, then the wait doubles from 1 s up to
  15 min. It's device-wide, not per client: simpler, and at worst it
  delays the owner briefly.
- **Reset:** the reset works by *creating* the file (`musicbox-reset-pin`,
  or `musicbox-reset-pin.txt` as Notepad saves it).
  `musicbox-pin-reset.path` starts the root helper, which deletes the file
  (so it works once) and leaves a marker; `musicboxd` clears the PIN within
  30 s. Tested on the Pi: 14 s. The button hold is in the button/LED work.

### 8.4 mDNS and HTTPS

- `avahi-daemon` advertises `<hostname>.local`. Renaming runs
  `hostnamectl set-hostname` (allowed for `musicbox` by polkit), then
  `avahi-set-host-name`, because Avahi doesn't follow hostname changes on
  its own (`musicbox` is in `netdev`, which Avahi lets call SetHostName).
  `libnss-myhostname` resolves the device's own name, and the installer
  removes the `127.0.1.1` line from `/etc/hosts`, so renaming never leaves
  a stale entry (sudo would complain). Verified: `music` → `music-test` →
  `music`, each resolving from another machine at once.
- Still to do: advertise `_http._tcp` so the device shows up in Bonjour
  browsers.
- Plain HTTP only. `tls internal` would trigger certificate warnings that are
  worse for the target users than the risk on a home LAN. Consequences
  accepted: no browser geolocation, no installable PWA.

---

## 9. Power: LiFePO4 battery with solar charging

The Pi and amplifier both run from one LiFePO4 battery charged by solar. The
holiday season has the **shortest days and weakest sun** of the year, exactly
when the display runs, so the design assumes energy is scarce.

### 9.1 Energy budget (worked example — replace with measured values)

| Load | Draw | Hours/day | Wh/day |
|---|---|---|---|
| Pi Zero 2 W idle, Wi-Fi on (incl. buck losses) | ~0.8–1.0 W | 24 | ~20–24 |
| Pi while playing | ~1.2 W | 4 | (included above, +~1) |
| Class-D amp, moderate outdoor volume | ~5–15 W average | 4 | ~20–60 |
| Amp idle if left on (why it gets switched off) | ~0.5–2 W | 20 | ~10–40 |
| **Total with amp switching** | | | **~40–85 Wh/day** |

- The Pi is a fixed ~20+ Wh/day tax, because the Zero 2 W has no real sleep
  state. The amp dominates while playing; **volume is the main lever**.
- Size battery and panel so that several overcast December days in a row
  don't drain it. Rule of thumb: battery ≥ 3 days' consumption; panel sized
  for the worst-month sun hours at the site, not the average.

**With the 20 Ah battery:** ~256 Wh nominal; using 90% → 10% leaves ~205 Wh.
Ignoring solar, that's about **2½ days at the high end** of the estimate
(85 Wh/day) or **5 days at the low end** (40 Wh/day). The Pi alone (~22 Wh/day)
would take ~9 days. Practical consequences:

- Amp volume decides whether this is comfortable or marginal; the first
  week's measured per-show energy (§7.6) will tell.
- The Conserve level (§9.4) is likely to engage after a couple of dull days,
  which is the intended behaviour rather than a fault.
- Panel and controller must replace roughly a full day's use on a typical
  December day. As a rough guide, 50–85 Wh/day at ~2 effective sun hours
  needs a ~30–50 W panel before losses; 50–100 W gives margin.
- The Power page's per-show energy history (§7.6) is there to replace these
  estimates with real numbers after the first week.

### 9.2 Amplifier power switching

- musicboxd drives the amp switch GPIO:
  - **On** ~1–2 s *before* playback starts (lets the amp settle, avoids a
    thump), then start with a fade-in.
  - **Off** after fade-out plus a configurable hold time (default 30 s), so
    short gaps (manual stop/start, track changes) don't cycle it.
- Firmware sets the GPIO low at boot (§3.2) and the circuit has a pull-down,
  so the amp is off until musicboxd decides otherwise, and goes off again if
  musicboxd crashes and the GPIO is released (the unit's `ExecStopPost` also
  forces it low).
- A "Test sound" in Settings turns the amp on for the test.
- **Implemented** (`internal/power`): the amp follows MPD's state, not just
  the scheduler's own starts and stops. Playback started by another client
  switches it on straight away (no lead). Playback that ends on its own
  switches it off after the hold. `musicboxd -amp-gpio -1` disables the
  switch for an amp without one.
- If the amp has an enable/standby pin, drive that instead of switching its
  supply: lower inrush and no thump.

#### This amp

The board in hand is a common **TPA3116D2** 2 × 50 W board with a volume
knob, a 3.5 mm jack and screw terminals (`IN-R / GND / IN-L` on the input
side; `R+ R− VCC GND L+ L−` on the output side). It accepts 4.5–26 V, so it
runs straight off the battery.

- **No `SDZ`/`FAULTZ` access:** the chip's shutdown (`SDZ`, pin 1) and fault
  (`FAULTZ`, pin 2) pins aren't broken out, and the chip is under a heatsink
  bonded to its top pad, so the originally planned `SDZ` rework isn't
  practical (decided 2026-12-01).
- **Switch the supply instead** with the P-MOSFET high-side switch in §3.1:
  the gate is pulled up to the battery (off by default), and an NPN driven by
  GPIO17 turns it on. Same polarity as `SDZ` would have had (GPIO high = amp
  on), so `internal/power` needs no change.
  - **Off draw is zero,** not just the chip's shutdown current: the board's
    always-on power LED goes dark with the rest.
  - **Turn-on pop:** the 1.5 s lead and the software fade-in (above) start
    playback from silence after the amp has settled. Turn-off comes 30 s
    after the music ends, so at most a small click.
  - **Inrush:** the board's input capacitors charge when the switch closes.
    F3 (5 A) is sized for that. A 1 µF gate–source capacitor slows the
    turn-on if it ever trips.
- **`FAULTZ`:** not available. GPIO23 stays unconnected; its internal pull-up
  reads "no fault", so the amp-fault warning simply never shows.
- **Volume knob:** set it near the top and control volume in the app. Back it
  off only if 100 % in the app distorts.
- **Power at 12.8 V:** roughly 2 × 15–20 W into 4 Ω at the clipping point,
  much less at normal listening levels. Average draw is set by volume,
  which matters more than the amp's rating.
- **If a board with an enable pin is used instead** (`SDZ`, `EN` or
  `MUTE` on a header): drive that pin from GPIO17 through ~1 kΩ, with a
  ~100 kΩ pull-down and the board's own pull-up to the supply removed, and
  leave the amp powered. Never connect a GPIO to a pin that's still pulled
  up to 12 V.

### 9.3 Battery monitoring

The ABKpower battery's internal BMS has **no Bluetooth, app, or data port**
(none listed by the manufacturer), so the Pi can't ask the battery anything.
The monitor is an **INA226 shunt monitor** that the Pi reads directly. Other
batteries that do expose BMS data (often over Bluetooth LE) could be
supported later through the same interface.

Pluggable `power.Monitor` interface:

| Monitor | Gives | Notes |
|---|---|---|
| **INA226 (I2C)** — default | Pack voltage, current in/out, energy | SoC by coulomb counting (below); battery temperature comes separately from the DS18B20 |
| **BMS over BLE** — public-release extra | SoC, cell voltages, temperature, BMS state | Not applicable to the ABKpower battery. For other batteries with BLE and a known protocol (many use JBD or similar). Reads every ~60 s on the shared Wi-Fi/BT radio are fine |
| **None** | Nothing | Battery features hidden; schedules run as configured |

**Why not voltage alone:** LiFePO4's voltage curve is nearly flat from ~90%
down to ~20% (≈13.0–13.3 V at rest), and it sags under amp load and rises
while charging. Voltage can reliably flag *nearly full* and *nearly empty*,
but not much in between.

**SoC by coulomb counting:**
- Integrate current every second (INA226 averaging handles the amp's audio
  ripple); capacity (Ah) and a charge efficiency (~99%) are settings.
- **Re-anchor to 100%** when voltage stays at the charge controller's
  absorption level with charge current tapering below a threshold (default
  2% of capacity = 0.4 A for 20 Ah) for several minutes.
  - The absorption voltage is a setting. The controller's actual values
    aren't known yet, so the default is a conservative **≥ 14.0 V**, which
    any LiFePO4 profile reaches (typical absorption 14.2–14.6 V, float
    13.5–13.6 V). Set it to the controller's real absorption voltage once it
    arrives.
  - If the controller drops to float before the taper condition is seen,
    also accept "held ≥ float voltage for 30 min with charge current under
    the threshold" as full.
- Capacity default: **20 Ah**.
- **Voltage safety floor:** regardless of the counted SoC, resting voltage
  below ~12.8 V or loaded voltage below ~12.0 V forces the Skip/Shutdown
  levels in §9.4. This catches counting drift and covers the period before
  the first full charge.
- Until the first re-anchor after install, SoC shows as "estimating" and only
  the voltage floor applies.
- Store the running SoC on `/data` every few minutes so it survives reboots
  (with RTC time, the gap is short and small).

Readings every 10 s for the UI; history (1-minute averages, 30 days) in
SQLite on `/data`, a few hundred KB.

**Implemented (Phase 4, `internal/power`).**
- **Driver:** a small INA226 driver over `/dev/i2c-1` (no library). It
  checks the chip's manufacturer and die IDs (any die revision), then averages 128 samples
  with 1.1 ms conversions, about 280 ms per reading, smoothing the amp's
  audio ripple. Current comes from the shunt-voltage register (2.5 µV/bit
  ÷ 2 mΩ = 1.25 mA/bit), so no calibration register is needed.
- **Monitor setting:** `auto` (the default) uses an INA226 if one answers
  and retries every minute; `ina226` reports an error if none does; `none`
  turns battery features off. The package loads `i2c-dev`, because
  `dtparam=i2c_arm=on` alone leaves no `/dev/i2c-1`.
- **Charge estimate:**
  - It is sampled every second and saved to the database every 5 min and
    at exit.
  - A gap over 2 min (daemon not running) isn't integrated.
  - The float re-anchor needs |current| < 2% of capacity, not just a low
    charge current, so a resting battery isn't counted as full.
- **Missing sensor:** once a sensor has been found, the database remembers
  it. If it then stops answering, or isn't there at boot, the Home page shows
  "No sensor" and the Battery page says low-battery protection is off, even
  on `auto`. Setting the monitor to None silences it. (Found on the test box,
  where a loose 3.3 V wire made the sensor vanish from the UI.)
- **No battery seen:** a reading under 8 V can't be a battery that's running
  the Pi, so it means the sensor's VBUS wire is missing or loose (issue #47).
  The UI shows a warning, and the estimate, history and low-battery policy
  ignore the reading; otherwise the Pi would shut down after every boot.
- **Temperature:** the DS18B20 is read only from family-28 devices.
- **Bare 1-Wire bus:** without the probe and its 4.7 kΩ resistor, GPIO4
  floats (the `w1-gpio` overlay sets no pull). The kernel's bus search then
  keeps finding phantom `00-…` devices and used ~8 % of a core on the test
  Pi (issue #43). `musicboxd.service` sets the internal pull-up
  (`ExecStartPre=+pinctrl set 4 pu`), so an empty bus stays idle. It's
  harmless with the probe fitted.
### 9.4 Low-battery policy

Thresholds on estimated SoC, with the voltage floor from §9.3 as a backstop;
all configurable, with hysteresis so it doesn't flap:

| Level | Default | Behaviour |
|---|---|---|
| Normal | > 40% | Schedules run as configured |
| Conserve | ≤ 40% | Volume capped (default 70% of scheduled), windows shortened (default to 50%) |
| Skip | ≤ 20% | Scheduled shows don't start; manual play still allowed with a warning |
| Shutdown | ≤ 10%, or loaded voltage < ~11.8 V for 30 s | Amp off, clean `poweroff` |

- A show already running when the level drops finishes its fade and stops at
  Skip or below. Conserve takes effect at the next show.
- **Clean shutdown matters:** the internal BMS's low-voltage disconnect is an
  abrupt power cut, and repeated ones are hard on the SD card (§11). It also
  may need a charger connected to "wake" the battery afterwards, depending on
  the BMS. The order must always be: Pi shuts down → LVD (below) cuts →
  internal BMS cutoff never reached.
- **Coming back:** after `poweroff` the Pi stays off until power is cycled.
  Two options, to decide (§16):
  1. **Low-voltage disconnect (LVD) module** with hysteresis between the
     battery and the 5 V buck: cuts at ~12.0 V, reconnects at ~13.2 V once
     solar has recharged it. musicboxd shuts down *before* the LVD trips; the
     LVD then removes power and restores it later, and the Pi boots normally.
     Simple and cheap.
  2. **Power-management HAT** (Witty Pi-style) with its own RTC and wake
     logic. More capable, more cost and complexity; it would replace the
     DS3231.
- Without the INA226, the only protection is the LVD/BMS cutoff, and
  shutdowns are abrupt — another reason to fit one.

**Implemented (Phase 4).**
- **Hysteresis:** leaving a level needs the charge to rise 5 points above
  its threshold.
- **Voltage floor:** the floor (resting < 12.8 V or loaded < 12.0 V)
  **latches** until the battery rests at ≥ 13.2 V. Otherwise stopping a
  show removes the load, the voltage recovers and the show restarts.
- **Conserve** scales volume (×0.7) and window length (×0.5) only for
  windows that start after Conserve began.
- **Skip and Shutdown** stop a running show with its fade, and the status
  says why ("Battery low: … is paused (battery at 18%)"). Manual Play still
  works.
- **Shutdown:** waits 20 s for the fade, saves the charge estimate, then
  runs `systemctl poweroff` (allowed for `musicbox` by polkit, login1). It
  can be turned off in Settings, with a warning.

### 9.5 Cold-weather charging

LiFePO4 **must not be charged below 0 °C**; doing so plates lithium and
permanently damages the cells.

**This deployment:** the battery isn't expected to see freezing
temperatures, so no extra hardware is planned. The ABKpower BMS lists
over-charge, over-discharge, short-circuit and over-heat protection, but
**not** low-temperature charge cutoff. Its quoted −4 °F to 140 °F range is an
operating range, not a charging range. So treat this battery as having no
cold-charge protection, and revisit if the display ever moves somewhere
colder. Options then: a
charge controller with a battery temperature sensor, or a self-heating
battery.

The **DS18B20 probe** on the battery (§3.1) is fitted regardless. musicboxd
shows battery temperature on the Power page and logs it with the battery
history. It can't prevent cold charging (that has to be hardware), but it
can warn: "Battery below 0 °C while charging" if it ever happens, and "Battery
hot" above ~50 °C (the BMS's over-heat protection is the hard limit; an
enclosure in direct sun can get there).

For a public release, this section becomes a documented requirement for
anyone deploying where it freezes.

*Implemented (Phase 4):* the temperature is shown on the Battery page,
logged with the history, and raises warnings ("below 0 °C while
charging", "hot" above 50 °C) on the Battery page and Home.

### 9.6 Other power savings

- Disable HDMI output at boot, ACT LED off (§3.2).
- Keep Wi-Fi on (it's how the device is managed); NM Wi-Fi power save on.
  Option for later: **Wi-Fi off overnight** outside a management window, with
  the button (§7.7) to wake it. Saves ~0.2–0.3 W, at the cost of
  manageability.
- Hotspot mode keeps the radio busier than client mode; after 30 min in
  hotspot mode with no clients, idle-retry known networks as in §8.2.
- Bluetooth off unless a BT output is configured. *As built:* Pi OS
  soft-blocks the radio by default. `musicboxd` unblocks it (rfkill, group
  `netdev` via a udev rule) when you look for, pair or connect a speaker,
  or at startup if one is paired. It blocks it again when the last
  speaker is forgotten.

## 10. Outdoor / holiday-display considerations

- **Always powered:** with the battery, the Pi runs continuously and the
  schedule does everything; power cuts only happen through the low-battery
  path (§9.4). The reconciliation scheduler (§6.2) still resumes correctly
  after any cut.
- **Temperature:** the Pi Zero 2 W and DS3231 tolerate typical winter
  temperatures; the bigger risks are condensation, SD-card reliability, and
  the battery (§9.5). Use a sealed enclosure with a desiccant pack, a
  quality/industrial SD card, and keep the Pi powered (self-heating helps).
  Keep the battery in its own insulated box if practical.
- **Wi-Fi range:** the Zero 2 W has a small PCB antenna and no external
  connector. Expect marginal signal outdoors. Playback never depends on it;
  the hotspot fallback means it's always manageable from a phone standing
  next to it.
- **Neighbors:** quiet hours and max volume (§6.1) guard against
  misconfigured schedules.

---

## 11. Storage and reliability

- **Partitions:** standard boot + root, plus a **`/data`** partition (ext4,
  `noatime`, `commit=60`) holding music, playlists, the SQLite DB, and MPD's
  database/state.
- **journald** `Storage=volatile` (logs in RAM); an optional "Download logs"
  button in Settings.
- **SQLite** (`/data/musicbox/musicbox.db`, owned by `musicbox`) in WAL
  mode with `synchronous=NORMAL`; config files written atomically (temp →
  fsync → rename). Schedules are stored as JSON documents in the API's
  format, so new schedule fields don't need schema migrations. Settings and
  "finished window" records have their own tables, and the schema version
  is in `PRAGMA user_version`. On first start, if the database is empty,
  musicboxd imports `/etc/musicbox/schedules.json` (the Phase 1 file
  format), if it exists.
- **Optional read-only root** via raspi-config's overlay FS; all writes then
  go to `/data`. Updates require temporarily disabling the overlay.
  *Implemented (Phase 6):*
  - **Switch:** Settings → "Protect the SD card" runs `raspi-config nonint
    do_overlayfs` through the root helper (`musicbox-overlay@on|off.service`,
    polkit), for the next boot, with a Restart button.
  - **Only with a separate `/data`:** it can only be turned on when `/data`
    is its own partition. On a card where the package was installed onto
    an existing Pi OS, `/data`
    sits on the root partition, and read-only mode would silently lose
    music, schedules and settings at every reboot, so the switch refuses and
    says why. The prebuilt image (Phase 7) must give `/data` its own
    partition.
  - **Root only:** raspi-config writes `overlayroot=tmpfs`, which overlays
    every filesystem below `/`, `/data` included, so writes there would
    vanish at reboot too (issue #35). The helper switches it to
    `overlayroot=tmpfs:recurse=0` (root only) after raspi-config turns it on,
    and back to the plain form, which raspi-config can remove, before turning
    it off.
  - **Blocked while read-only:** changes that live outside `/data`: joining
    or forgetting Wi-Fi (`/etc/netplan`), renaming (`/etc/hostname`),
    pairing or forgetting speakers (`/var/lib/bluetooth`) and the DAC
    (`config.txt`). The API refuses them with 409 and an explanation,
    rather than letting them vanish at the next reboot. Hotspot settings
    still work: they're in the database and the profile is rebuilt at
    startup.
- Optional: auto-mount a USB stick read-only as an extra music source.
- Uploads check free space first and reject files over a sane limit (e.g.
  500 MB).

---

## 12. Audio configuration

- MPD `mpd.conf` is **generated** by musicboxd from a template and the set of
  configured outputs; switching active outputs at runtime uses the MPD
  protocol (`enableoutput` / `disableoutput`), not file edits.
- PCM5102A has no hardware mixer → `mixer_type "software"`.
- `always_on "yes"` on the DAC output to avoid open/close pops; scheduled
  starts/stops use software fades.
- ReplayGain `auto` if tags are present, to even out mixed-source music.
- Supported targets:
  - I2S DAC overlays (dropdown): `hifiberry-dac` (PCM5102A),
    `hifiberry-dacplus`, `iqaudio-dacplus`, `allo-boss-dac-pcm512x-audio`,
    `justboom-dac`, … — changing it edits `config.txt` and reboots.
  - USB DACs (detected by ALSA card name, hotplug-aware).
  - HDMI and the 3.5 mm jack on Pi 3/4/5.
  - Bluetooth via BlueALSA: scan/pair/trust/connect from the UI; trusted
    devices reconnect at boot. Caveat: Wi-Fi and BT share one radio on the
    Zero 2 W — BT audio may stutter during heavy Wi-Fi traffic (uploads).

**Implemented (Phase 5, `internal/outputs`, `internal/bluetooth`).**
- **Detection:** outputs come from `/proc/asound/cards` every 10 s
  (USB hot-plug), plus paired Bluetooth speakers. Each is classified as
  `dac` (the first I2S card), `usb:<card>`, `hdmi`, `headphones` or
  `bt:<MAC>`. The ID is also MPD's output name.
- **MPD restarts:** MPD only reads outputs at start, so when the set changes
  `musicboxd` rewrites `outputs.conf` and restarts MPD, but **only when
  nothing is playing** (the UI says "new speakers become available when
  the music stops"). Connecting and disconnecting a paired speaker doesn't
  change the file.
- **Choosing an output for a show:** a show (or manual Play) picks its
  output via the schedule's `output`, then `fallback_output`, then the
  default output, then the DAC. A paired speaker that's off gets one
  15 s connection attempt first. MPD then enables that output and
  disables the rest.
- **Amp:** it switches on only for the DAC, its only input. A Bluetooth,
  USB or HDMI show leaves it off.
- **Test sound:** a three-note chime generated in Go (no binary in the
  repo), written to `/data/musicbox-mpd/test-sound.wav` and played as a
  manual Play (`file://`).
- **Pairing:** Bluetooth pairing uses an agent that accepts without input:
  speakers have no keypad, and only someone using the UI can start a
  pairing. Scanning looks for classic-Bluetooth (A2DP) devices, which
  appear only in pairing mode.
- **DAC choice:** reinstalling or upgrading the package keeps the chosen DAC overlay
  (`/etc/musicbox/dac`) when re-run.

---

## 13. Repository layout (planned)

```
cmd/musicboxd/          main daemon
cmd/musicbox-helper/    tiny root helper (config.txt, mpd.conf)
internal/api/           HTTP handlers, auth, SSE
internal/scheduler/     schedule model, solar resolution, reconciler
internal/mpd/           MPD client wrapper + idle watcher
internal/netwatch/      NetworkManager integration, hotspot logic
internal/outputs/       output discovery, mpd.conf templating, BlueZ
internal/power/         amp GPIO, Monitor interface (ina226, none), DS18B20, SoC estimator, battery policy
internal/system/        hostname, timezone, clock, reboot
internal/store/         SQLite schema + migrations
web/                    Svelte SPA
packaging/
  debian/               .deb packaging
  systemd/              unit files
  polkit/               rules
  mpd/mpd.conf.tmpl
  nm/                   hotspot profile template, captive.conf
image/                  pi-gen config, stage and build script for the SD-card image
DESIGN.md
```

---

## 14. Phases

1. **Base:** OS config, DAC + RTC, MPD, **amp GPIO switching**, scheduler
   with a CLI and unit tests for solar resolution, midnight/date-range wrap,
   DST, and power-loss resume. Measure real Pi and amp draw to firm up §9.1.
2. **Web UI:** library, playlists, schedules with 7-day preview, playback.
3. **Networking:** netwatch, hotspot, captive portal, Wi-Fi settings, mDNS
   hostname changes.
4. **Power:** INA226 monitor, coulomb-counting SoC with full-charge
   re-anchor and voltage floor, low-battery policy, clean shutdown, Power page
   with history. (A BLE BMS reader is a later public-release extra; the
   ABKpower battery has no data link.)
5. **Outputs:** output selection, test sound, Bluetooth, DAC overlay picker.
6. **Hardening:** PIN, quiet hours, read-only root option, physical button/LED.
7. **Release:** `.deb` + one-line installer for existing Pi OS Lite; prebuilt
   image via `rpi-image-gen`/`pi-gen`.
   *Implemented:*
   - **`make deb`** builds `musicbox_<version>_arm64.deb`. Go is
     cross-compiled, and the UI and `dpkg-deb` run in pinned Docker images,
     so only Go and Docker are needed. Dev builds are `<VERSION>+git<sha>`;
     `RELEASE=1` uses `VERSION`.
   - **Layout:** binaries in `/usr/bin`; units, drop-ins, udev, polkit and
     modules-load files under `/usr/lib` or `/usr/share`; conffiles in
     `/etc/musicbox` plus the captive-portal DNS file.
   - **Dependencies:** `Depends:` pulls in MPD, BlueALSA, avahi,
     NetworkManager and polkit; raspi-config is only `Recommends:`.
   - **Data:** removing the package keeps `/data`. Purging also removes the
     `config.txt` block.
   - **Installer:** [`packaging/get-musicbox.sh`](packaging/get-musicbox.sh)
     is the one-line installer (`curl … | sudo sh`). It checks arm64 and
     Debian 13+, fetches the latest release `.deb` from the public GitHub
     mirror, and installs it with apt.
   - **Tested on the Pi:** installing over the old script-installed layout,
     reinstalling, removing (data kept), installing again, and the
     installer via a local `file://` URL. The GitHub lookup awaits a
     published release.
   - **SD-card image:** `image/build.sh` builds `pi-musicbox-<version>.img.xz`
     with pi-gen (its `arm64` branch, pinned) in Docker: Pi OS Lite (stages
     0–2) plus a `stage-musicbox` that installs the `.deb`. Hostname
     `musicbox`; no login user or SSH is baked in. Raspberry Pi Imager's OS
     customisation (user, SSH, Wi-Fi, country) still applies through
     cloud-init.
   - **`/data` partition:** the image drops the initramfs `resize`, so root
     doesn't grow to fill the card. Instead, on first boot
     `musicbox-data-partition.service` (before MPD and musicboxd) grows root
     to 4 GiB (6 GiB on 16 GB cards and up) and gives the rest of the card
     to `/data` as partition 3 (ext4, label `musicdata`, `nofail`). It
     copies the package's `/data` skeleton onto the new partition. Cards
     too small for 1 GiB of `/data` keep it on root.
   - **overlayroot** is preinstalled, so turning read-only on is quick and
     needs no internet (raspi-config would otherwise install it and rebuild
     the initramfs, over a minute on a Zero 2 W).
   - **Wi-Fi without a country:** pi-gen leaves Wi-Fi off when no country is
     set, but the setup hotspot needs it, so the image turns it on. The
     hotspot is 2.4 GHz, which the kernel's world regulatory domain allows;
     a country set in Imager applies on top.

---

## 15. Decisions log

| Date | Decision |
|---|---|
| 2026-11-29 | MPD as playback engine; custom thin service + UI rather than moOde/Volumio/FPP |
| 2026-11-29 | Backend in **Go**; frontend Svelte SPA served by Caddy |
| 2026-11-29 | Primary use: outdoor holiday display → date ranges first-class, quiet hours, power-loss resume |
| 2026-11-29 | **DS3231 RTC required** (ordered) |
| 2026-11-29 | Optional PIN, **off by default**; hotspot is WPA2 with full UI access |
| 2026-11-29 | Plain HTTP on LAN; no HTTPS |
| 2026-11-29 | BlueALSA (not PipeWire) for Bluetooth |
| 2026-11-29 | Off-grid: LiFePO4 + solar powers Pi and amp → amp switched by GPIO with playback, battery monitor + low-battery policy, clean shutdown before BMS cutoff |
| 2026-11-29 | Amp is a TPA3116D2 board on the battery directly → switched via `SDZ` (reworked to default-off pull-down), not by cutting its supply |
| 2026-11-29 | Battery has an internal BMS (no Daly) → INA226 shunt monitor is the primary battery monitor; BLE BMS reading only as a possible later addition |
| 2026-11-29 | Wiring diagram in `docs/wiring.svg`; DS18B20 battery-temperature probe fitted on GPIO4; fused branches; single ground (superseded 11-30: all negatives at battery −, shunt in + lead) |
| 2026-11-30 | INA226 module with onboard R002 (2 mΩ) shunt replaces the external 20 A / 75 mV shunt; shunt moves to the battery + lead because the module has no separate VBUS pin |
| 2026-11-30 | Scheduler core in `internal/scheduler` (pure, no I/O) plus `musicbox-schedule` CLI reading a JSON schedule file; DST, end-of-playlist cap and filter-on-start-day rules added to §6.3 |
| 2026-11-30 | `musicboxd` Phase 1: reconcile loop (`internal/scheduler`) driving MPD (`internal/mpd`, gompd) from a JSON schedule file reloaded on SIGHUP, until the SQLite store and API exist. Reconciler only stops its own playback; self-ended playback ends the window (§6.2) |
| 2026-11-30 | Amp switch on GPIO17 via the GPIO character device (go-gpiocdev), following MPD playback with 1.5 s lead and 30 s hold; released as input with pull-down on exit, plus `pinctrl` in `ExecStopPost`. OS setup is a re-runnable `install-pi.sh` from a `make dist` tarball; RTC handled by a udev-triggered `hwclock --hctosys` and an hourly NTP-gated `--systohc` |
| 2026-11-30 | Phase 2 store: SQLite at `/data/musicbox/musicbox.db`, schedules as JSON documents; location may be unset (solar schedules then skipped with a warning) |
| 2026-11-30 | Phase 2 API on a unix socket (group `musicbox`, Caddy joins it); SSE carries full status snapshots; playlist renames follow into schedules, deletes of in-use playlists refused |
| 2026-11-30 | Phase 2 UI: Svelte 5 SPA with hash routing, built in Docker; Caddy 2.6 (Debian 13) serves it and proxies `/api` to the unix socket. City search for location deferred: lat/lon + time zone picker for now |
| 2026-11-30 | Phase 3: Wi-Fi via `nmcli` (not raw D-Bus): NM's own stable client, easy to parse and test. Polkit rule grants the `musicbox` user NetworkManager and hostname1. Hotspot password is a **fixed default `musicbox`**, changeable (resolves §16) |
| 2026-11-30 | Phase 4: own INA226 driver over i2c-dev (no periph dependency); monitor `auto` by default; voltage floor latches until 13.2 V resting; Conserve applies to shows starting after it begins. Untested against real hardware until the INA226 and DS18B20 are wired |
| 2026-11-30 | Phase 5: MPD outputs via an included file written by `musicboxd` (no root); DAC overlay via a polkit-started root oneshot unit instead of sudo (incompatible with `NoNewPrivileges`); Bluetooth radio off until used; amp only for the DAC output |
| 2026-12-01 | Optional PIN: bcrypt + hashed long-lived session cookies, device-wide backoff; reset by creating a file on the boot partition (path unit → root helper → marker) |
| 2026-12-01 | City search from embedded GeoNames cities15000 (CC BY 4.0, credited in UI and README) |
| 2026-12-01 | Read-only root switch only with a separate /data partition (prebuilt image); system changes refused while read-only rather than silently lost |
| 2026-12-01 | Phase 7 packaging: a .deb replaces install-pi.sh; own MPD/Caddy configs in /etc/musicbox via unit drop-ins instead of overwriting the mpd and caddy packages' conffiles; one-line installer fetches from the public GitHub mirror |
| 2026-12-01 | SD image with pi-gen in Docker; `/data` as partition 3 made on first boot (root capped at 4–6 GiB) rather than at build time, so the download stays small and the card's size is known; Wi-Fi on by default for the hotspot |
| 2026-12-01 | The amp board in hand doesn't break out `SDZ` (chip under a bonded heatsink) → switch its 12 V supply with a P-MOSFET high-side switch driven through an NPN from GPIO17 instead; same GPIO polarity, no software change, zero off draw |
| 2026-12-01 | **musicboxd serves the UI itself on port 80; Caddy dropped** (issue #40). Debian's Caddy 2.6 gzipped the SSE stream (UI stuck on "Connecting…") and panicked on reload; a Go handler does the same job in ~200 lines and saves ~35 MB. Upgrades from 0.1.x stop and disable Caddy and remove the old Caddyfile; VERSION 0.2.0 |
| 2026-12-04 | Restart and Shut down buttons in Settings: without them the only clean way to turn the box off was SSH, and pulling the plug risks the SD card |
| 2026-11-29 | Battery is ABKpower 12 V 20 Ah (~205 Wh usable, 20 A BMS, no data port, no low-temp charge cutoff listed); no freezing expected, so no cold-charge hardware; INA226 shunt (see 11-30 entry); re-anchor voltage defaults to 14.0 V until the controller's values are known |

## 16. Open questions

- Confirm `suncalc` accuracy against NOAA values at the deployment latitude
  (London and New York reference values agree within 2 min; see
  `internal/scheduler` tests — add the deployment site once known).
- Charge controller (on order): model, and its absorption/float voltages.
  Set the SoC re-anchor voltage from these when it arrives (§9.3).
- Recovery after low-battery shutdown: LVD module or power-management HAT
  (§9.4)?
- Battery and panel sizing once real draw is measured (§9.1).
- Project name — `pi-musicbox` is a placeholder.
