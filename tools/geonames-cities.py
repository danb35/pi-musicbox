#!/usr/bin/env python3
"""Trim GeoNames' cities15000.txt into internal/geo/cities.tsv.gz for the
location search (DESIGN.md §6.5).

    curl -O https://download.geonames.org/export/dump/cities15000.zip
    unzip cities15000.zip
    python3 tools/geonames-cities.py cities15000.txt internal/geo/cities.tsv.gz

Columns: name, ASCII name, country code, admin1 code, latitude, longitude,
time zone, population; most populous first. Data © GeoNames (geonames.org),
CC BY 4.0.
"""
import gzip
import sys

src, dst = sys.argv[1], sys.argv[2]
rows = []
with open(src, encoding="utf-8") as f:
    for line in f:
        c = line.rstrip("\n").split("\t")
        name, ascii_, lat, lon, cc, admin1, pop, tz = c[1], c[2], c[4], c[5], c[8], c[10], c[14], c[17]
        if not tz or "\t" in name:
            continue
        rows.append((int(pop or 0), name, ascii_, cc, admin1, f"{float(lat):.4f}", f"{float(lon):.4f}", tz))
rows.sort(key=lambda r: -r[0])
with gzip.open(dst, "wt", encoding="utf-8", compresslevel=9) as out:
    for pop, name, ascii_, cc, admin1, lat, lon, tz in rows:
        out.write("\t".join([name, ascii_, cc, admin1, lat, lon, tz, str(pop)]) + "\n")
print(f"{len(rows)} cities → {dst}")
