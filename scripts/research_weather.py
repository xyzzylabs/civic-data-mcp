#!/usr/bin/env python3
"""Replay observed Barcelona weather from local pinned P0 and P1 files, offline."""

import argparse
from collections import Counter, defaultdict
import csv
import datetime as dt
from decimal import Decimal as D, localcontext
import gzip
import hashlib
import io
import json
from pathlib import Path
import re
import tempfile

if __package__:
    from .research_xema import MONTHS, STATIONS, ZONE, check
else:
    from research_xema import MONTHS, STATIONS, ZONE, check

UTC = dt.timezone.utc
HOUR = dt.timedelta(hours=1)
START, END = (dt.datetime(year, 1, 1, tzinfo=ZONE).astimezone(UTC) for year in (2024, 2026))
FIRST_DAY, LAST_DAY = START.date(), (END - HOUR).date()
VARIABLES = {"32": ("1000", "°C", "temperature_c"), "35": ("1300", "mm", "rain_mm")}
VALID = ("validated", "daily_consistent")


def utc(at):
    return at.isoformat().replace("+00:00", "Z")


def local_month(at):
    local = at.astimezone(ZONE)
    return f"{local.year:04}-{local.month:02}"


def verified(path, pin, size_limit=8 << 20):
    check(not path.is_symlink() and path.is_file() and 0 < path.stat().st_size <= size_limit,
          f"missing or oversized file {path.name}")
    raw = path.read_bytes()
    check(len(raw) == pin.get("bytes", len(raw)) and hashlib.sha256(raw).hexdigest() == pin["sha256"],
          f"SHA-256 or size mismatch for {path.name}")
    return raw


def response(path, pin):
    rows = json.loads(verified(path, pin))
    check(isinstance(rows, list) and 0 < len(rows) < 10000, "empty or potentially truncated response")
    return rows


def timestamp(row):
    check(row["codi_estacio"] in STATIONS, "unexpected XEMA station")
    text = row["data_lectura"]
    check(re.fullmatch(r"\d{4}-\d\d-\d\dT\d\d:(?:00|30):00(?:\.0+)?", text),
          "unexpected XEMA time or cadence")
    at = dt.datetime.fromisoformat(text).replace(tzinfo=UTC)
    check(FIRST_DAY <= at.date() <= LAST_DAY, "unexpected UTC day")
    return at


def number(text, rain=False, port=False):
    pattern = r"[+-]?[0-9]{1,6}(?:\.[0-9]{1,8})?" if port else r"[+-]?[0-9]{1,6}(?:\.[0-9]0*)?"
    if not isinstance(text, str) or not re.fullmatch(pattern, text):
        return None
    value = D(text)
    return None if rain and value < 0 else value


def load_half_hours(table, rows, month=None):
    """The supplementary query only covers the two partial UTC days at the edges."""
    for row in rows:
        at = timestamp(row)
        s, v = row["codi_estacio"], row["codi_variable"]
        check(v in VARIABLES and row["codi_base"] == "SH", "unknown variable or time base")
        if month is None:
            check(not START <= at < END, "boundary query overlaps panel")
        else:
            check(local_month(at) == month, "misfiled XEMA measurement")
        slots = table.setdefault((at.date(), s, v), {})
        slot = 2 * at.hour + at.minute // 30
        check(slot not in slots, "duplicate XEMA half-hour")
        flag = row.get("codi_estat")
        check(flag in {None, "", " ", "V", "N", "T"}, "unknown quality code")
        flag = flag if flag and flag.strip() else "U"
        value = number(row.get("valor_lectura"), v == "35")
        # A publisher rejection is never used, even in the numeric-only table.
        slots[slot] = (None if flag == "N" else value, flag)


def daily_records(rows):
    by_code = {var[0]: key for key, var in VARIABLES.items()}
    daily = {}
    for row in rows:
        at = timestamp(row)
        v = by_code.get(row["codi_variable"])
        check(v and not at.hour and not at.minute, "unexpected daily variable or time")
        key = at.date(), row["codi_estacio"], v
        check(key not in daily, "duplicate daily statistic")
        daily[key] = row
    return daily


def check_day(slots, reference, v):
    """Compare exact sums in tenths. Avoid floating-point and tie-breaking artifacts."""
    values = [value for value, _ in slots.values() if value is not None]
    if len(values) != 48:
        return "incomplete"
    if not reference or reference.get("estat") != "Representatiu":
        return "unconfirmed"
    if reference.get("unitat") != VARIABLES[v][1]:
        return "wrong_unit"
    daily = number(reference.get("valor"), v == "35")
    if daily is None:
        return "invalid_value"
    ok = abs(sum(values) - 48 * daily) <= 48 * D("0.05") if v == "32" else sum(values) == daily
    return "consistent" if ok else "mismatch"


def audit_days(table, daily):
    audit, accepted = [], set()
    for i in range((LAST_DAY - FIRST_DAY).days + 1):
        day = FIRST_DAY + dt.timedelta(days=i)
        for s in STATIONS:
            for v, (_, _, name) in VARIABLES.items():
                key = day, s, v
                slots, reference = table.get(key, {}), daily.get(key, {})
                result = check_day(slots, reference, v)
                if result == "consistent":
                    accepted.add(key)
                usable = [x for x, _ in slots.values() if x is not None]
                flags = Counter(f for _, f in slots.values())
                audit.append(dict(day_utc=day.isoformat(), station=s, variable=name,
                                  usable_slots=len(usable), absent_slots=48 - len(slots),
                                  unflagged=flags["U"], pending=flags["T"], invalid=flags["N"],
                                  validated=flags["V"], slots_sum=sum(usable) if len(usable) == 48 else None,
                                  daily_value=number(reference.get("valor"), v == "35"),
                                  daily_representative=int(reference.get("estat") == "Representatiu"),
                                  result=result))
    return audit, accepted


def station_hour(at, s, table, accepted, original):
    fields = {}
    grades = []
    for v, (_, _, name) in VARIABLES.items():
        key = at.date(), s, v
        slots = table.get(key, {})
        pair = [slots.get(at.hour * 2 + i, (None, "-")) for i in range(2)]
        codes = "".join(flag for _, flag in pair)
        grade = "missing"
        raw = None
        if all(x is not None for x, _ in pair):
            raw = sum(x for x, _ in pair) / (2 if v == "32" else 1)
            grade = "validated" if codes == "VV" else (
                "daily_consistent" if key in accepted else "numeric_only")
        baseline = original[f"{s}_{name}"]
        check((D(baseline) if baseline else None) == (raw if grade == "validated" else None),
              f"strict reading disagrees with P0 at {utc(at)} {s} {v}")
        fields[f"{s}_{name}"] = raw if grade in VALID else None
        fields[f"{s}_numeric_{name}"] = raw
        fields[f"{s}_{name}_flags"] = codes
        fields[f"{s}_{name}_quality"] = grade
        grades.append(grade)
    fields[f"{s}_quality"] = max(grades, key=(*VALID, "numeric_only", "missing").index)
    return fields


def port_hours(raw):
    """Disqualify the affected hour if it contains an off-grid interval."""
    hours = defaultdict(dict)
    previous = None
    for row in csv.DictReader(io.StringIO(raw.decode("utf-8"))):
        check(re.fullmatch(r"\d{4}-\d\d-\d\d \d\d:\d\d:\d\d", row["TIMESTAMP"]),
              "invalid port clock")
        stamp = dt.datetime.fromisoformat(row["TIMESTAMP"]).replace(tzinfo=UTC)
        check(stamp.year == 2025 and (not previous or stamp > previous),
              "unexpected, duplicate or unordered Dispensari timestamp")
        previous = stamp
        at = (stamp - dt.timedelta(seconds=1)).replace(minute=0, second=0)
        delta = int((stamp - at).total_seconds())
        hours[at][delta] = number(row["TEM_Avg"], port=True), number(row["PLU_Tot"], rain=True, port=True)
    pairs = {}
    for at, slots in hours.items():
        if set(slots) != set(range(600, 3601, 600)):
            continue
        temperatures, rain = zip(*slots.values())
        if None not in temperatures and None not in rain:
            with localcontext() as ctx:
                ctx.prec = 28
                pairs[at] = sum(temperatures) / 6, sum(rain)
    return pairs


def clock(base, digest):
    check(re.fullmatch("[0-9a-f]{64}", digest), "invalid panel identifier")
    root = base / "store" / "research" / digest
    data = json.loads(verified(root / "coverage.json", {"sha256": digest}))
    check([m["month"] for m in data["months"]] == MONTHS, "unexpected months")
    result = {}
    next_hour = START
    for i, month in enumerate(data["months"]):
        pin, = [f for f in month["files"] if f["kind"] == "private"]
        raw = verified(root / f"{i:02}-private.csv.gz", pin)
        with gzip.open(io.BytesIO(raw), "rt", encoding="utf-8") as f:
            for row in csv.DictReader(f):
                if row["kind"] != "hour":
                    continue
                key = row["opaque_id"]
                check(key not in result and row["utc"] == utc(next_hour)
                      and local_month(next_hour) == month["month"],
                      "nonconsecutive or duplicate clock entry")
                result[key] = next_hour
                next_hour += HOUR
    check(next_hour == END, "incomplete panel clock")
    return result


def hourly_record(original, at, table, accepted, port):
    row = dict(hour_id=original["hour_id"], utc=utc(at),
               both_networks_reporting_citywide=int(original["both_networks_reporting_citywide"]))
    for s in STATIONS:
        row.update(station_hour(at, s, table, accepted, original))
    quality = [row[f"{s}_quality"] for s in STATIONS]
    row["xema_complete"] = int(all(q == "validated" for q in quality))
    row["observed_complete"] = int(all(q in VALID for q in quality))
    row["observed_any"] = int(any(q in VALID for q in quality))
    row["numeric_complete"] = int(all(q != "missing" for q in quality))
    row["numeric_any"] = int(any(q != "missing" for q in quality))
    check(row["xema_complete"] == int(original["xema_complete"]), "P0 aggregate mismatch")
    row["xema_wet"] = original["wet"]
    rain = [row[f"{s}_rain_mm"] for s in STATIONS]
    row["observed_wet"] = int(any(rain)) if None not in rain else None
    row["port_temperature_c"], row["port_rain_mm"] = port.get(at, (None, None))
    row["port_complete"] = int(at in port)
    row["port_quality"] = "unflagged" if at in port else "missing"
    row["observed_or_port"] = int(row["observed_any"] or at in port)
    row["numeric_or_port"] = int(row["numeric_any"] or at in port)
    return row


def summary(rows):
    flags = ["xema_complete", "observed_complete", "observed_any", "numeric_complete",
             "numeric_any", "port_complete", "observed_or_port", "numeric_or_port"]
    counts = {k: sum(row[k] for row in rows) for k in flags}
    counts["hours"] = len(rows)
    counts["both_networks_reporting_citywide"] = sum(r["both_networks_reporting_citywide"] for r in rows)
    for k in flags:
        counts[k + "_with_networks"] = sum(r[k] * r["both_networks_reporting_citywide"] for r in rows)
    counts["observed_wet_hours"] = sum(r["observed_wet"] == 1 for r in rows)
    counts["observed_dry_hours"] = sum(r["observed_wet"] == 0 for r in rows)
    counts["observed_unknown_hours"] = sum(r["observed_wet"] is None for r in rows)
    counts["port_wet_hours"] = sum(r["port_rain_mm"] > 0 for r in rows if r["port_complete"])
    for s in STATIONS:
        for grade in (*VALID, "numeric_only", "missing"):
            counts[f"{s}_{grade}"] = sum(r[f"{s}_quality"] == grade for r in rows)
    return counts


def generate(base, sources, pin):
    manifest = json.loads(verified(sources / "manifest.json", {"sha256": pin}))
    check(manifest["schema"] == "barcelona-weather-inputs/v1", "unknown input version")
    baseline = manifest["baseline"]
    supplement = manifest["supplement"]
    ref = json.loads(verified(base / "xema/manifest.json", baseline["xema/manifest.json"]))
    check([f["month"] for f in ref["months"]] == MONTHS, "unexpected XEMA month list")
    slots = {}
    for entry in ref["months"]:
        month = entry["month"]
        name = f"xema-{month}.json"
        check(entry["file"] == name, "wrong XEMA file")
        load_half_hours(slots, response(base / "xema/raw" / name, entry), month)
    load_half_hours(slots, response(sources / "raw/boundaries.json", supplement["raw/boundaries.json"]))
    daily = daily_records(response(sources / "raw/daily.json", supplement["raw/daily.json"]))
    checks, accepted = audit_days(slots, daily)
    report = json.loads(verified(base / "weather/coverage.json", baseline["weather/coverage.json"]))
    port_info = report["sources"]["2025"]
    port_id = port_info["snapshot_id"]
    check(re.fullmatch("[0-9a-f]{64}", port_id), "invalid port snapshot ID")
    port = port_hours(verified(base / "port-store" / port_id / "source.csv", port_info["input"]))

    times = clock(base, manifest["dataset_sha256"])
    old = verified(base / "xema/hourly.csv", baseline["xema/hourly.csv"])
    rows, monthly = [], {month: [] for month in MONTHS}
    for original in csv.DictReader(io.StringIO(old.decode("utf-8"))):
        at = times.pop(original["hour_id"], None)
        check(at and at == START + len(rows) * HOUR, "unmapped or reordered P0 hour")
        row = hourly_record(original, at, slots, accepted, port)
        rows.append(row)
        monthly[local_month(at)].append(row)
    check(not times, "missing P0 hours")
    periods = [dict(month=m, **summary(batch)) for m, batch in monthly.items()]
    check(len(report["months"]) == len(periods), "incomplete port calendar")
    for m, old_month in zip(periods, report["months"]):
        check((m["month"], m["hours"]) == (old_month["month"], old_month["expected_hours"]),
              "P0 port calendar mismatch")
        if old_month["coverage"]:
            cov = old_month["coverage"]
            check((m["port_complete"], m["port_wet_hours"]) == (cov["complete_hours"], cov["wet_hours"]),
                  "Dispensari reference agreement failed")
    periods_by_year = {str(y): summary([r for m, batch in monthly.items()
                                      if m.startswith(str(y)) for r in batch]) for y in [2024, 2025]}
    stats = dict(schema="barcelona-observed-weather/v1", dataset_sha256=manifest["dataset_sha256"],
                 manifest_sha256=pin, port=port_info, totals=summary(rows), years=periods_by_year,
                 daily_checks={k: dict(Counter(r["result"] for r in checks if r["variable"] == k))
                               for _, _, k in VARIABLES.values()})
    return {"hourly.csv": rows, "daily_checks.csv": checks, "monthly.csv": periods}, stats


def replay(base, sources, output, pin):
    check(not output.exists() and not output.is_symlink(), "choose a new output directory")
    tables, stats = generate(base, sources, pin)
    with tempfile.TemporaryDirectory(dir=output.parent, prefix="weather-") as tmp:
        stage = Path(tmp) / "results"
        stage.mkdir(mode=0o700)
        stats["sha256"] = {}
        for file, rows in tables.items():
            dest = stage / file
            with dest.open("x", encoding="utf-8", newline="") as out:
                writer = csv.DictWriter(out, fieldnames=rows[0].keys())
                writer.writeheader()
                writer.writerows(rows)
            stats["sha256"][file] = hashlib.sha256(dest.read_bytes()).hexdigest()
        (stage / "summary.json").write_text(json.dumps(stats, sort_keys=True, indent=2) + "\n",
                                            encoding="utf-8")
        stage.rename(output)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("baseline", type=Path)
    parser.add_argument("sources", type=Path)
    parser.add_argument("output", type=Path)
    parser.add_argument("--manifest-sha256", required=True)
    args = parser.parse_args()
    replay(args.baseline, args.sources, args.output, args.manifest_sha256)
