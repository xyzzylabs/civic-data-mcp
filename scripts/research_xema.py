#!/usr/bin/env python3
"""Replay 24 pinned XEMA editions without networking, writing stable JSON to stdout.

Run python3 scripts/research_xema.py <audit-directory> --civic bin/civic.
The directory contains manifest.json and raw/xema-YYYY-MM.json. A replay
uses an empty temporary store and does not change the pinned files.
"""

import argparse
import csv
from decimal import Decimal
import gzip
import datetime as dt
import hashlib
import json
from pathlib import Path
import re
import subprocess
import sys
import tempfile
from zoneinfo import ZoneInfo


STATIONS = ("D5", "X4", "X8")
MONTHS = [f"{year}-{month:02}" for year in (2024, 2025) for month in range(1, 13)]
ZONE = ZoneInfo("Europe/Madrid")
SCHEMA = "barcelona-xema-audit/v1"


def check(ok, msg):
    if not ok:
        raise ValueError(msg)


def simultaneous(raw, station_rows, start_utc, hours, hourly=None):
    """Count complete UTC hours from the raw slots, independently of the CLI."""
    slots = {}
    sums = {}
    wet = set()
    for row in json.loads(raw):
        if row.get("codi_estat") != "V":
            continue
        value = row.get("valor_lectura") or ""
        if not re.fullmatch(r"[+-]?[0-9]+(?:\.[0-9]0*)?", value):
            continue
        var = row["codi_variable"]
        if var == "35" and float(value) < 0:
            continue
        at = dt.datetime.fromisoformat(row["data_lectura"]).replace(tzinfo=dt.timezone.utc)
        sec = int((at - start_utc).total_seconds())
        check(row["codi_base"] == "SH" and 0 <= sec < hours * 3600 and sec % 1800 == 0,
              "invalid half-hour")
        if var == "35" and float(value) > 0:
            wet.add(sec // 3600)
        key = (row["codi_estacio"], var, sec // 3600)
        mask = 1 << ((sec % 3600) // 1800)
        check(slots.get(key, 0) & mask == 0, "conflicting or duplicate XEMA slot")
        slots[key] = slots.get(key, 0) | mask
        sums[key] = sums.get(key, Decimal(0)) + Decimal(value)
    sets = {(s, v): {h for h in range(hours) if slots.get((s, v, h)) == 3}
            for s in STATIONS for v in ("32", "35")}
    check([r["weather_station"] for r in station_rows] == list(STATIONS), "station mismatch")
    for row in station_rows:
        s = row["weather_station"]
        t, p = sets[s, "32"], sets[s, "35"]
        check((row["temperature_hours"], row["precipitation_hours"], row["complete_hours"])
              == (len(t), len(p), len(t & p)), f"independent coverage mismatch for {s}")
    t, p = (set.intersection(*(sets[s, v] for s in STATIONS)) for v in ("32", "35"))
    if hourly is not None:
        for h in range(hours):
            at = start_utc + dt.timedelta(hours=h)
            values = [sums[(s, v, h)] / (2 if v == "32" else 1)
                      if h in sets[s, v] else ""
                      for s in STATIONS for v in ("32", "35")]
            hourly[at] = [*values, int(h in t and h in p),
                          int(h in wet) if h in p else ""]
    return {"temperature_hours": len(t), "precipitation_hours": len(p), "complete_hours": len(t & p),
            "positive_precipitation_hours": len(p & wet), "zero_precipitation_hours": len(p - wet)}


def month_report(exe, raw_dir, work, month, entry, hourly):
    def civic(*args, request=None):
        data = None if request is None else json.dumps(request).encode()
        return json.loads(subprocess.check_output([exe, "-store", work / "store", *args], input=data))

    pin = civic("xema-source", month)
    check(entry["month"] == month and pin["file"] == f"xema-{month}.json", "wrong edition")
    file = raw_dir / pin["file"]
    check(file.is_file() and not file.is_symlink() and 0 < file.stat().st_size <= 4 << 20,
          f"{month} missing or invalid file")
    raw = file.read_bytes()
    pin["sha256"] = hashlib.sha256(raw).hexdigest()
    check(all(entry[k] == v for k, v in pin.items()) and entry["bytes"] == len(raw),
          f"{month} digest, source or size mismatch")
    manifest = work / "pin.json"
    manifest.write_text(json.dumps({"access_date": entry["access_date"], "inputs": [pin]}))
    receipt = civic("import", "-month", month, "-manifest", manifest, "-archive", file)
    start = dt.datetime.fromisoformat(month + "-01").replace(tzinfo=ZONE)
    end = (start + dt.timedelta(days=32)).replace(day=1)
    start_utc = start.astimezone(dt.timezone.utc)
    hours = int((end.astimezone(dt.timezone.utc) - start_utc).total_seconds() // 3600)
    request = dict(snapshot_id=receipt["snapshot_id"], timezone=ZONE.key, grain="hour",
                   start=start.isoformat(), end=end.isoformat())
    coverage = civic("get_weather_coverage", request=request)
    check(coverage["hours"] == hours and coverage["slots_per_hour_per_variable"] == 2,
          f"{month} wrong window")
    rows = coverage["stations"]
    return {"month": month, "hours": hours, "snapshot_id": receipt["snapshot_id"],
            "evidence_id": coverage["evidence_id"], "stations": rows,
            "all_stations": simultaneous(raw, rows, start_utc, hours, hourly)}


def hourly_table(args, hourly):
    """Attach validated weather via the private clock without exporting the clock."""
    data = json.loads(subprocess.check_output(
        [args.civic, "-store", args.store, "get_research_coverage"],
        input=json.dumps({"dataset_sha256": args.dataset_sha256}).encode()))
    check([m["month"] for m in data["months"]] == MONTHS, "unexpected panel months")
    directory = args.store / "research" / args.dataset_sha256
    result = []
    step = dt.timedelta(hours=1)
    for i, month in enumerate(data["months"]):
        missing = set()
        for source in ("noise", "bicing"):
            for gap in month[source].get("gaps", []):
                start, end = [dt.datetime.fromisoformat(gap[k].replace("Z", "+00:00"))
                              for k in ("from_utc", "until_utc")]
                while start < end:
                    missing.add(start)
                    start += step
        with gzip.open(directory / f"{i:02}-private.csv.gz", "rt", newline="") as f:
            for row in csv.DictReader(f):
                if row["kind"] == "hour":
                    at = dt.datetime.fromisoformat(row["utc"].replace("Z", "+00:00"))
                    check(at in hourly, "unmapped or duplicate panel hour")
                    result.append([row["opaque_id"], int(at not in missing), *hourly.pop(at)])
    check(not hourly and len(result) == data["hours"], "incomplete clock mapping")
    with args.hourly_out.open("x", encoding="utf-8", newline="") as f:
        writer = csv.writer(f)
        writer.writerow(["hour_id", "both_networks_reporting_citywide",
                         *[s + suffix for s in STATIONS for suffix in ("_temperature_c", "_rain_mm")],
                         "xema_complete", "wet"])
        writer.writerows(result)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("audit", type=Path)
    parser.add_argument("--civic", type=Path, default=Path("bin/civic"))
    parser.add_argument("--store", type=Path)
    parser.add_argument("--dataset-sha256")
    parser.add_argument("--hourly-out", type=Path)
    args = parser.parse_args()
    if sum(bool(x) for x in (args.store, args.dataset_sha256, args.hourly_out)) not in (0, 3):
        parser.error("supply --store, --dataset-sha256 and --hourly-out together")
    hourly = {} if args.hourly_out else None
    manifest = (args.audit / "manifest.json").read_bytes()
    plan = json.loads(manifest)
    check(plan["schema"] == SCHEMA and [p["month"] for p in plan["months"]] == MONTHS,
          "expected consecutive monthly XEMA pins for all of 2024 and 2025")
    with tempfile.TemporaryDirectory(prefix="xema-") as tmp:
        months = [month_report(args.civic.resolve(), args.audit / "raw", Path(tmp), m, p, hourly)
                  for m, p in zip(MONTHS, plan["months"])]

    def totals(rows):
        return {key: sum(row[key] for row in rows)
                for key in ("temperature_hours", "precipitation_hours", "complete_hours",
                            "positive_precipitation_hours", "zero_precipitation_hours")}

    result = {"schema": SCHEMA, "manifest_sha256": hashlib.sha256(manifest).hexdigest(),
              "hours": sum(m["hours"] for m in months), "months": months,
              "rule": "Each hour requires two valid V-flagged SH intervals per station and variable. "
                      "All stations means the same UTC hour at D5, X4 and X8. Combined rain requires three complete series and any positive total. No imputation.",
              "all_stations": totals([m["all_stations"] for m in months]),
              "stations": {s: totals([m["stations"][i] for m in months])
                           for i, s in enumerate(STATIONS)}}
    if args.hourly_out:
        hourly_table(args, hourly)
    json.dump(result, sys.stdout, sort_keys=True, indent=2)
    print()


if __name__ == "__main__":
    main()
