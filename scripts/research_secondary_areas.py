#!/usr/bin/env python3
"""Measure CityBikes change-event support in each P0 district during gaps.

Bike-share data by CityBikes contributors and available from https://data.citybik.es.
Only the operator can read the original area IDs and private clock.
"""

import argparse
import csv
from collections import Counter
from datetime import datetime
from functools import lru_cache
import gzip
from itertools import groupby
import json
from operator import itemgetter
import math
from pathlib import Path
import tempfile

if __package__:
    from . import research_bicing as bike
else:
    import research_bicing as bike


COLUMNS = ("hour_id", "from_utc", "district_code", "cells", "stations", "events",
           "cells_with_events", "quality", "cells_with_usable_noise",
           "cells_with_events_and_usable_noise")


def project(lat, lon):
    """Match internal/research/grid.go projected metres without rounding."""
    f = 1 / 298.257222101
    n = f / (2 - f)
    a = 0.9996 * 6378137 / (1 + n) * (1 + n*n/4 + n**4/64)
    phi, lam = math.radians(lat), math.radians(lon-3)
    e = math.sqrt(f * (2-f))
    psi = math.asinh(math.tan(phi)) - e * math.atanh(e * math.sin(phi))
    u = math.atan2(math.sinh(psi), math.cos(lam))
    v = math.asinh(math.sin(lam)/math.hypot(math.sinh(psi), math.cos(lam)))
    coeff = (n * (.5 + n*(-2/3 + n*(5/16 + n*41/180))),
             n*n*(13/48 + n*(-3/5 + n*557/1440)),
             n**3*(61/240 - n*103/140), 49561*n**4/161280)
    x, y = u, v
    for i, c in enumerate(coeff, 1):
        k = 2*i
        x += c * math.sin(k*u) * math.cosh(k*v)
        y += c * math.cos(k*u) * math.sinh(k*v)
    return 500000 + a*y, a*x


def nearby(x, y, grid):
    """Produce one bitset of distinct nearby cells for each owner."""
    masks = {}
    for i in range(math.floor((x-500)/250), math.floor((x+500)/250)+1):
        for j in range(math.floor((y-500)/250), math.floor((y+500)/250)+1):
            if (i, j) in grid and math.hypot(i*250+125-x, j*250+125-y) <= 500:
                district, bit = grid[i, j]
                masks[district] = masks.get(district, 0) | bit
    return masks


def read_grid(args):
    receipt = json.loads(bike.verified(args.districts / "receipt.json",
                                       args.districts_sha256).read_bytes())
    store = args.store / "research" / args.dataset_sha256
    p0 = json.loads(bike.verified(store / "coverage.json", args.dataset_sha256).read_bytes())
    bike.check(receipt["schema"] == "civic-research-districts/v1" and
               receipt["dataset_sha256"] == args.dataset_sha256 and
               receipt["boundary_sha256"] == p0["boundary_sha256"] and
               receipt["cells"] == p0["cells"], "district receipt mismatch")
    file = next(f for f in p0["months"][0]["files"] if f["kind"] == "private")
    path = bike.verified(store / "00-private.csv.gz", file["sha256"], file["bytes"])
    with gzip.open(path, "rt", encoding="utf-8", newline="") as src:
        centres = {r["opaque_id"]: (int(r["east_m"]), int(r["north_m"]))
                   for r in csv.DictReader(src) if r["kind"] == "area"}
    owners, grid, lookup = Counter(), {}, {}
    path = bike.verified(args.districts / "grid.csv", receipt["file_sha256"]["grid.csv"])
    with path.open(encoding="utf-8", newline="") as src:
        for row in csv.DictReader(src):
            district = row["district_code"]
            x, y = centres.pop(row["area_id"])
            cell = x//250, y//250
            bike.check(x % 250 == y % 250 == 125 and cell not in grid, "bad centre")
            grid[cell] = (district, 1 << owners[district])
            lookup[row["area_id"]] = grid[cell]
            owners[district] += 1
    bike.check(not centres and len(grid) == receipt["cells"] and
               set(owners) == {f"{i:02}" for i in range(1, 11)}, "incomplete grid")
    return owners, grid, lookup, p0


def hours(src, missing):
    csv_rows = csv.DictReader(src)
    bike.check(tuple(csv_rows.fieldnames) == bike.HOURLY, "unexpected clock columns")
    expected = {}
    for row in csv_rows:
        key, when = row["hour_id"], bike.utc(row["utc"])
        bike.check(key not in expected and missing.get(when) == (key, row["month"]),
                   "unexpected or repeated gap hour")
        reason = row["reason"]
        counts = row["citybikes_stations"], row["citybikes_events"]
        if reason == "secondary_events_only":
            stations, events = map(int, counts)
            bike.check(events >= stations > 0, "invalid event counts")
        else:
            bike.check(reason in ("no_secondary_archive", "no_secondary_events") and
                       counts == ("", ""), "invalid missing reason")
            stations = events = 0
        expected[key] = (when, reason, stations, events)
    bike.check(len(expected) == len(missing), "omitted gap hour")
    return expected


def support(src, expected, grid):
    @lru_cache(maxsize=4096)
    def locate(lat, lon):
        bike.check(41 <= lat <= 42 and 2 <= lon <= 3, "invalid station coordinates")
        return nearby(*project(lat, lon), grid)

    rows = csv.DictReader(src)
    bike.check(tuple(rows.fieldnames) == bike.STATIONS, "unexpected station columns")
    totals, buckets = {}, {}
    previous = None
    for row in rows:
        key = row["hour_id"]
        bike.check(key in expected, "station outside primary gaps")
        when = expected[key][0]
        sid, events = int(row["station_id"]), int(row["events"])
        bike.check(sid > 0 and events > 0 and (previous is None or previous < (when, sid)),
                   "invalid, repeated or unsorted station-hour")
        previous = when, sid
        first, last = row["first_utc"], row["last_utc"]
        bike.check(first.endswith("Z") and last.endswith("Z") and
                   when <= datetime.fromisoformat(first[:-1]) <= datetime.fromisoformat(last[:-1])
                   < when + bike.HOUR, "station timestamp outside gap hour")
        total = totals.setdefault(key, [0, 0])
        total[0] += 1
        total[1] += events
        hits = locate(float(row["latitude"]), float(row["longitude"]))
        for district, mask in hits.items():
            bucket = buckets.setdefault((key, district), [0, 0, 0])
            bucket[0] += 1
            bucket[1] += events
            bucket[2] |= mask
    for key, (_, _, stations, events) in expected.items():
        bike.check(totals.get(key, [0, 0]) == [stations, events],
                   "station totals disagree with the secondary clock")
    return buckets


def noise_month(src, keys, lookup):
    """Keep local support only for elapsed P0 gap hours, including empty cells."""
    reader = csv.reader(src)
    header = next(reader)
    area, hour, usable, reporting = map(header.index, ("area_id", "hour_id", "noise_usable",
                                                       "bicing_reporting"))
    seen = set()
    masks = {}
    for key, rows in groupby(reader, key=itemgetter(hour)):
        if key not in keys:
            continue
        bike.check(key not in seen, "split or repeated panel hour")
        seen.add(key)
        areas = set()
        for row in rows:
            token = row[area]
            bike.check(token in lookup and token not in areas and row[reporting] == "0",
                       "bad grid or non-gap primary observation")
            areas.add(token)
            count = int(row[usable])
            bike.check(count >= 0, "negative noise count")
            if count:
                district, bit = lookup[token]
                pair = key, district
                masks[pair] = masks.get(pair, 0) | bit
        bike.check(len(areas) == len(lookup), "incomplete gap-hour panel")
    bike.check(seen == keys, "missing gap hour in panel")
    return masks


def noise_support(args, p0, missing, lookup):
    store = args.store / "research" / args.dataset_sha256
    masks = {}
    for i, month in enumerate(p0["months"]):
        keys = {key for key, name in missing.values() if name == month["month"]}
        if not keys:
            continue
        file = next(f for f in month["files"] if f["kind"] == "panel")
        path = bike.verified(store / f"{i:02}-panel.csv.gz", file["sha256"], file["bytes"])
        with gzip.open(path, "rt", encoding="utf-8", newline="") as src:
            masks.update(noise_month(src, keys, lookup))
    return masks


def write_rows(dst, owners, expected, buckets, noise):
    writer = csv.writer(dst, lineterminator="\n")
    writer.writerow(COLUMNS)
    spatial = supported = sound = joint = joint_hours = 0
    for key, (when, reason, city, _) in sorted(expected.items(), key=lambda item: item[1][0]):
        covered = concurrent = 0
        for district, n in sorted(owners.items()):
            status = reason
            audible = noise.get((key, district), 0)
            noise_cells = bin(audible).count("1")
            sound += noise_cells
            if city:
                stations, events, mask = buckets.get((key, district), (0, 0, 0))
                cells = bin(mask).count("1")
                bike.check(cells <= n, "excess cell support")
                if not cells:
                    status = "no_local_secondary_events"
                covered += cells
                both = bin(mask & audible).count("1")
                concurrent += both
            else:
                stations = events = cells = both = ""
            writer.writerow((key, bike.stamp(when), district, n, stations, events, cells, status,
                             noise_cells, both))
        spatial += covered
        joint += concurrent
        joint_hours += int(concurrent > 0)
        supported += int(covered > 0)
    return spatial, supported, sound, joint, joint_hours


def run(args):
    bike.check(args.store.name == "store", "expected the private P0 store directory")
    bike.check(not args.out.exists() and not args.out.is_symlink(), "choose a new destination")
    missing, _ = bike.primary(args.store.parent, args.dataset_sha256)
    owners, grid, lookup, p0 = read_grid(args)
    source = json.loads(bike.verified(args.bicing / "summary.json", args.bicing_sha256).read_bytes())
    bike.check(source["schema"] == bike.SCHEMA and source["dataset_sha256"] == args.dataset_sha256
               and source["attribution"] == bike.ATTRIBUTION and
               source["primary_gap_hours"] == len(missing), "secondary receipt mismatch")
    clock = bike.verified(args.bicing / "hourly.csv", source["files"]["hourly.csv"])
    stations = bike.verified(args.bicing / "stations.csv.gz", source["files"]["stations.csv.gz"])
    with clock.open(encoding="utf-8", newline="") as src:
        expected = hours(src, missing)
    with gzip.open(stations, "rt", encoding="utf-8", newline="") as src:
        buckets = support(src, expected, grid)
    noise = noise_support(args, p0, missing, lookup)
    with tempfile.TemporaryDirectory(dir=args.out.parent) as tmp:
        stage = Path(tmp) / "data"
        stage.mkdir(mode=0o700)
        path = stage / "hourly.csv"
        with path.open("x", encoding="utf-8", newline="") as out:
            spatial, supported, sound, joint, joint_hours = write_rows(
                out, owners, expected, buckets, noise)
        report = dict(schema="civic-research-secondary-areas/v1", dataset_sha256=args.dataset_sha256,
                      districts_sha256=args.districts_sha256, bicing_sha256=args.bicing_sha256,
                      primary_gap_hours=len(missing), primary_hours_restored=0,
                      hours_with_nearby_events=supported, cell_hours=len(missing)*len(grid),
                      cell_hours_with_events=spatial, cell_hours_with_usable_noise=sound,
                      cell_hours_with_events_and_usable_noise=joint,
                      hours_with_events_and_usable_noise=joint_hours, attribution=bike.ATTRIBUTION,
                      policy="Events count once per supported district within 500 m of cell centres. "
                             "District station and event counts may overlap. No primary imputation.",
                      files={"hourly.csv": bike.digest(path)})
        (stage / "summary.json").write_text(json.dumps(report, indent=2, sort_keys=True)+"\n",
                                            encoding="utf-8")
        stage.rename(args.out)
    return report


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ("store", "districts", "bicing", "out"):
        parser.add_argument("--"+name, type=Path, required=True)
    for name in ("dataset", "districts", "bicing"):
        parser.add_argument("--"+name+"-sha256", required=True)
    print(json.dumps(run(parser.parse_args()), indent=2, sort_keys=True))
