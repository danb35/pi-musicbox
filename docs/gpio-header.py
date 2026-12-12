#!/usr/bin/env python3
"""Generate docs/gpio-header.svg: the Pi's 40-pin header and what connects
to each pin, plus per-module connection cards.

    python3 docs/gpio-header.py docs/gpio-header.svg

Edit PINS and CARDS below when a pin assignment changes, and keep them in
step with DESIGN.md §3.1 and /boot/firmware/config.txt (§3.2).
"""
import sys
from xml.sax.saxutils import escape as esc

OUT = sys.argv[1]

COL = {  # same colour code as docs/wiring.svg
    "5v": "#ef6c00", "3v3": "#c62828", "gnd": "#111111", "i2c": "#2e7d32",
    "sig": "#1565c0", "i2s": "#6a1b9a", "res": "#8a8f98", "free": "#b9bdc4",
}

# pin: (name, kind, destination text or None)
PINS = {
    1: ("3V3", "3v3", "DAC VIN"),
    2: ("5V", "5v", "← buck converter OUT+"),
    3: ("GPIO2 · SDA", "i2c", "DS3231 + INA226 SDA"),
    4: ("5V", "free", None),
    5: ("GPIO3 · SCL", "i2c", "DS3231 + INA226 SCL"),
    6: ("GND", "gnd", "DAC GND"),
    7: ("GPIO4 · 1-Wire", "sig", "DS18B20 DQ (4.7 kΩ pull-up)"),
    8: ("GPIO14 · TXD", "res", "debug console (keep free)"),
    9: ("GND", "gnd", "DS3231, INA226, DS18B20 GND"),
    10: ("GPIO15 · RXD", "res", "debug console (keep free)"),
    11: ("GPIO17", "sig", "4.7 kΩ → amp switch NPN base"),
    12: ("GPIO18 · BCK", "i2s", "DAC BCK"),
    13: ("GPIO27", "sig", "button (other side → pin 14)"),
    14: ("GND", "gnd", "button + LED cathode"),
    15: ("GPIO22", "sig", "330 Ω → status LED"),
    16: ("GPIO23", "res", "amp FAULTZ (unused on this amp)"),
    17: ("3V3", "3v3", "DS3231, INA226, DS18B20 VDD"),
    18: ("GPIO24", "free", None),
    19: ("GPIO10", "free", None),
    20: ("GND", "free", None),
    21: ("GPIO9", "free", None),
    22: ("GPIO25", "free", None),
    23: ("GPIO11", "free", None),
    24: ("GPIO8", "free", None),
    25: ("GND", "free", None),
    26: ("GPIO7", "free", None),
    27: ("ID_SD", "res", "HAT EEPROM (don't use)"),
    28: ("ID_SC", "res", "HAT EEPROM (don't use)"),
    29: ("GPIO5", "free", None),
    30: ("GND", "free", None),
    31: ("GPIO6", "free", None),
    32: ("GPIO12", "free", None),
    33: ("GPIO13", "free", None),
    34: ("GND", "free", None),
    35: ("GPIO19 · LRCK", "i2s", "DAC LRCK"),
    36: ("GPIO16", "free", None),
    37: ("GPIO26", "free", None),
    38: ("GPIO20", "free", None),
    39: ("GND", "gnd", "← buck converter OUT−"),
    40: ("GPIO21 · DIN", "i2s", "DAC DIN"),
}

# Module cards: (title, subtitle, rows[(module pin, kind, header pin, note)], notes[])
CARDS = [
    ("12 V → 5 V buck converter", "powers the Pi (fuse F4 on its input, see wiring.svg)", [
        ("OUT+ (5 V)", "5v", 2, "or pin 4"),
        ("OUT− (GND)", "gnd", 39, "any GND pin"),
    ], ["Use either the header or the PWR micro-USB, not both."]),
    ("PCM5102A DAC", "I2S, hifiberry-dac overlay", [
        ("VIN", "3v3", 1, "or 5 V if it has a regulator"),
        ("GND", "gnd", 6, ""),
        ("BCK", "i2s", 12, ""),
        ("LRCK / LCK", "i2s", 35, ""),
        ("DIN", "i2s", 40, ""),
    ], ["Module jumpers: SCK → GND (internal PLL); XSMT → 3V3 (else muted);",
        "FMT, FLT, DEMP → GND. Line out (L, R, GND) → amp input."]),
    ("DS3231 RTC", "I2C 0x68", [
        ("VCC", "3v3", 17, ""),
        ("SDA", "i2c", 3, ""),
        ("SCL", "i2c", 5, ""),
        ("GND", "gnd", 9, ""),
    ], ["Pass-through header on its far end → INA226 (or splice the four wires).",
        "ZS-042 boards charge the coin cell: remove the diode with a CR2032."]),
    ("INA226 battery monitor", "I2C 0x40 (A0, A1 open)", [
        ("VCC", "3v3", 17, "via DS3231"),
        ("SDA", "i2c", 3, "via DS3231"),
        ("SCL", "i2c", 5, "via DS3231"),
        ("GND", "gnd", 9, "via DS3231"),
    ], ["Shunt pads in the battery + lead: battery side IN+, load side IN−",
        "(power wiring: wiring.svg). Link V+ to Current +."]),
    ("DS18B20 temperature probe", "1-Wire, taped to the battery", [
        ("VDD (red)", "3v3", 17, "shared with DS3231"),
        ("DQ (yellow)", "sig", 7, ""),
        ("GND (black)", "gnd", 9, "shared with DS3231"),
    ], ["4.7 kΩ resistor between DQ and VDD. Wire colours vary; check the probe."]),
    ("Amp power switch", "P-MOSFET high-side switch in the amp's 12 V feed (DESIGN §3.1, §9.2)", [
        ("NPN base", "sig", 11, "through 4.7 kΩ; 100 kΩ base → GND"),
    ], ["P-MOSFET (e.g. IRF4905): source → F3 (battery +), drain → amp VCC;",
        "10 kΩ gate → source holds it off. NPN (2N2222/2N3904): collector →",
        "1 kΩ → gate, emitter → GND. GPIO17 high = amp on; off while the Pi",
        "boots, crashes or is unpowered. Power wiring: wiring.svg."]),
    ("Button and status LED (optional)", "panel controls (DESIGN §7.7)", [
        ("Button", "sig", 13, ""),
        ("Button", "gnd", 14, "shared with LED"),
        ("LED anode", "sig", 15, "through 330 Ω"),
        ("LED cathode", "gnd", 14, "shared with button"),
    ], []),
]

W, H = 1200, 0  # height set from content
ROW, Y0 = 27, 118
XL, XR = 318, 345          # pin centres (odd, even)
R = 10.5
PILL_W, PILL_H = 268, 20

o = []
def a(s): o.append(s)

a(f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {W} {H}" width="{W}" height="{H}" '
  'font-family="-apple-system, \'Segoe UI\', Helvetica, Arial, sans-serif" font-size="12">')
a('''  <style>
    .h     { font-size: 17px; font-weight: 700; fill: #111; }
    .title { font-size: 14px; font-weight: 600; fill: #111; }
    .sub   { font-size: 11px; fill: #444; }
    .lbl   { font-size: 11px; fill: #222; }
    .name  { font-size: 11px; font-weight: 600; fill: #111; }
    .muted { font-size: 11px; fill: #8a8f98; }
    .num   { font-size: 9.5px; font-weight: 700; text-anchor: middle; }
    .card  { fill: #f6f7f9; stroke: #333; stroke-width: 1.2; }
    .hdr   { fill: #1d1f24; }
  </style>''')
a(f'  <rect x="0" y="0" width="{W}" height="{H}" fill="#ffffff"/>')
a('  <text x="24" y="34" class="h">pi-musicbox: GPIO header connections</text>')
a('  <text x="24" y="54" class="sub">Raspberry Pi Zero 2 W, 40-pin header, seen from the component side with the microSD end at the top (pin 1 top-left, square pad).</text>')
a('  <text x="24" y="70" class="sub">Left of the header: odd pins (inner row). Right: even pins (board edge). Power-side wiring (fuses, LVD, shunt, amp supply) is in wiring.svg.</text>')

# header body
top, bot = Y0 - 18, Y0 + 19 * ROW + 18
a(f'  <rect x="{XL-17}" y="{top}" width="{XR-XL+34}" height="{bot-top}" rx="5" class="hdr"/>')
a(f'  <text x="{(XL+XR)/2}" y="{top-8}" class="sub" text-anchor="middle">microSD end</text>')

def pill(x_edge, y, side, name, kind, dest):
    col = COL[kind]
    used = dest is not None and kind not in ("free",)
    w = PILL_W
    x = x_edge - w if side == "L" else x_edge
    if kind == "free":
        tx = x_edge - 8 if side == "L" else x_edge + 8
        anchor = "end" if side == "L" else "start"
        label = f'{name}  · spare' if name in ("GND", "5V", "3V3") else f'{name}  · free'
        a(f'  <text x="{tx}" y="{y+4}" class="muted" text-anchor="{anchor}">{esc(label)}</text>')
        return
    if kind == "res":
        a(f'  <rect x="{x}" y="{y-PILL_H/2}" width="{w}" height="{PILL_H}" rx="10" fill="#f3f4f6" stroke="{col}" stroke-width="1" stroke-dasharray="3 2"/>')
    else:
        a(f'  <rect x="{x}" y="{y-PILL_H/2}" width="{w}" height="{PILL_H}" rx="10" fill="#ffffff" stroke="{col}" stroke-width="1.6"/>')
        # colour tab on the header side
        tabx = x_edge - 14 if side == "L" else x_edge
        a(f'  <rect x="{tabx}" y="{y-PILL_H/2}" width="14" height="{PILL_H}" rx="0" fill="{col}"/>')
    if side == "L":
        a(f'  <text x="{x_edge-20}" y="{y+4}" text-anchor="end"><tspan class="name">{esc(name)}</tspan><tspan class="lbl" dx="8">{esc(dest)}</tspan></text>')
    else:
        a(f'  <text x="{x_edge+20}" y="{y+4}"><tspan class="name">{esc(name)}</tspan><tspan class="lbl" dx="8">{esc(dest)}</tspan></text>')

for row in range(20):
    y = Y0 + row * ROW
    for pin, x, side in ((2 * row + 1, XL, "L"), (2 * row + 2, XR, "R")):
        name, kind, dest = PINS[pin]
        col = COL[kind]
        free = kind == "free"
        fill = "#ffffff" if free else col
        stroke = "#9aa0a6" if free else col
        txt = "#6b7079" if free else "#ffffff"
        shape = (f'<rect x="{x-R}" y="{y-R}" width="{2*R}" height="{2*R}" rx="2"' if pin == 1
                 else f'<circle cx="{x}" cy="{y}" r="{R}"')
        a(f'  {shape} fill="{fill}" stroke="{stroke}" stroke-width="1.5"/>')
        a(f'  <text x="{x}" y="{y+3.4}" class="num" fill="{txt}">{pin}</text>')
        # leader from pin to pill
        if side == "L":
            a(f'  <path d="M{x-R} {y} H{XL-26}" stroke="{stroke}" stroke-width="1.5"/>')
            pill(XL - 26, y, "L", name, kind, dest)
        else:
            a(f'  <path d="M{x+R} {y} H{XR+26}" stroke="{stroke}" stroke-width="1.5"/>')
            pill(XR + 26, y, "R", name, kind, dest)

# legend
ly = bot + 34
a(f'  <text x="24" y="{ly}" class="title">Key</text>')
legend = [("5v", "5 V"), ("3v3", "3.3 V"), ("gnd", "Ground"), ("i2c", "I2C bus"),
          ("i2s", "I2S audio (DAC)"), ("sig", "GPIO signal / 1-Wire"), ("res", "Reserved"), ("free", "Free for later")]
lx, ly2 = 24, ly + 22
for i, (k, t) in enumerate(legend):
    x = lx + (i % 4) * 150
    y = ly2 + (i // 4) * 24
    if k == "free":
        a(f'  <circle cx="{x+8}" cy="{y}" r="8" fill="#fff" stroke="#9aa0a6" stroke-width="1.5"/>')
    elif k == "res":
        a(f'  <circle cx="{x+8}" cy="{y}" r="8" fill="{COL[k]}"/>')
    else:
        a(f'  <circle cx="{x+8}" cy="{y}" r="8" fill="{COL[k]}"/>')
    a(f'  <text x="{x+22}" y="{y+4}" class="lbl">{esc(t)}</text>')

# notes under legend
ny = ly2 + 62
notes = [
    "• Shared pins: the DS3231, INA226 and DS18B20 share 3V3 (pin 17) and GND (pin 9); the DS3231 and INA226",
    "   also share SDA and SCL (pins 3, 5). Splice once near the header, or use the DS3231's pass-through.",
    "• Button and LED share GND pin 14. Same assignments as wiring.svg.",
    "• The Pi's GPIOs are 3.3 V only. Nothing from the 12.8 V side may reach a GPIO: GPIO17 only drives the",
    "   NPN's base, never the MOSFET gate (which sits at 12.8 V) directly (DESIGN §9.2).",
    "• Pins come from /boot/firmware/config.txt (DESIGN §3.2): I2S 18/19/21 (hifiberry-dac), I2C 2/3,",
    "   1-Wire 4 (w1-gpio), amp switch 17 (op, dl), LED 22, FAULTZ 23 and button 27 (inputs, pull-up).",
    "• Free for later: GPIO 5, 6, 12, 13, 16, 20, 24, 25, 26 and the SPI pins 7–11;",
    "   spare 5V pin 4 and GND pins 20, 25, 30, 34.",
]
for i, n in enumerate(notes):
    a(f'  <text x="24" y="{ny + i*16}" class="lbl">{esc(n)}</text>')

# module cards
cx, cw = 680, 496
y = 92
a(f'  <text x="{cx}" y="{y-4}" class="title">Connections by module</text>')
y += 8
for title, subtitle, rows, cnotes in CARDS:
    h = 46 + len(rows) * 22 + len(cnotes) * 15 + (6 if cnotes else 0)
    a(f'  <rect x="{cx}" y="{y}" width="{cw}" height="{h}" rx="6" class="card"/>')
    a(f'  <text x="{cx+12}" y="{y+20}" class="title">{esc(title)}</text>')
    a(f'  <text x="{cx+12}" y="{y+35}" class="sub">{esc(subtitle)}</text>')
    ry = y + 54
    for mp, kind, hp, note in rows:
        col = COL[kind]
        a(f'  <text x="{cx+12}" y="{ry+4}" class="name">{esc(mp)}</text>')
        a(f'  <path d="M{cx+110} {ry} H{cx+176}" stroke="{col}" stroke-width="2.5"/>')
        a(f'  <circle cx="{cx+188}" cy="{ry}" r="{R}" fill="{col}"/>')
        a(f'  <text x="{cx+188}" y="{ry+3.4}" class="num" fill="#ffffff">{hp}</text>')
        pname = PINS[hp][0]
        a(f'  <text x="{cx+204}" y="{ry+4}" class="lbl">pin {hp} · {esc(pname)}</text>')
        if note:
            a(f'  <text x="{cx+cw-12}" y="{ry+4}" class="sub" text-anchor="end">{esc(note)}</text>')
        ry += 22
    for n in cnotes:
        a(f'  <text x="{cx+12}" y="{ry+2}" class="sub">{esc(n)}</text>')
        ry += 15
    y += h + 10

H = max(y, ny + len(notes) * 16) + 24
o[0] = o[0].replace('viewBox="0 0 1200 0" width="1200" height="0"', f'viewBox="0 0 {W} {H}" width="{W}" height="{H}"')
o[2] = f'  <rect x="0" y="0" width="{W}" height="{H}" fill="#ffffff"/>'
a('</svg>')
open(OUT, "w").write("\n".join(o) + "\n")
print("cards end y =", y, "notes end y =", ny + len(notes) * 16, "H =", H)
