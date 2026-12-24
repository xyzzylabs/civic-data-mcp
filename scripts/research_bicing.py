#!/usr/bin/env python3
"""Check Bicing gaps against adjacent publications and CityBikes change events.

Bike-share data by CityBikes contributors and available from https://data.citybik.es.
Full offline replay needs DuckDB and bsdtar. Verification needs only Python.
"""
import argparse
import csv
from datetime import datetime, timedelta, timezone
import gzip
import hashlib
import io
import json
from pathlib import Path
import re
import subprocess
import tempfile
from zoneinfo import ZoneInfo


ZONE = ZoneInfo("Europe/Madrid")
HOUR = timedelta(hours=1)
SCHEMA = "bicing-secondary/v1"
ATTRIBUTION = "Bike-share data by CityBikes contributors and available from https://data.citybik.es."
HOURLY = ("hour_id", "utc", "month", "reason", "citybikes_events", "citybikes_stations",
          "citybikes_stations_span30", "source_file")
STATIONS = ("hour_id", "station_id", "latitude", "longitude", "events", "first_utc",
            "last_utc", "first_bikes", "last_bikes", "span_seconds")


def check(ok, message):
    if not ok:
        raise ValueError(message)


def digest(path):
    check(not path.is_symlink() and path.is_file(), f"expected regular file {path.name}")
    h = hashlib.sha256()
    with path.open("rb") as f:
        for chunk in iter(lambda: f.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def verified(path, sha, size=None):
    if size is not None:
        check(path.stat().st_size == size, f"size mismatch for {path.name}")
    check(digest(path) == sha, f"SHA-256 mismatch for {path.name}")
    return path


def utc(s):
    when = datetime.strptime(s, "%Y-%m-%dT%H:%M:%SZ")
    check(when.minute == when.second == 0, "partial hour")
    return when


def stamp(when):
    return when.strftime("%Y-%m-%dT%H:%M:%SZ")


def series(begin, end):
    while begin < end:
        yield begin
        begin += HOUR


def primary(base, dataset):
    check(re.fullmatch(r"[a-f0-9]{64}", dataset), "invalid dataset hash")
    store = base / "store" / "research" / dataset
    p0 = json.loads(verified(store / "coverage.json", dataset).read_bytes())
    inputs = json.loads(verified(store / "inputs.json", p0["index_id"]).read_bytes())
    plan = inputs["plan"]["months"]
    check(len(plan) == len(p0["months"]) == 24, "expected two years")
    missing, periods, ids = {}, [], set()
    for i, month in enumerate(p0["months"]):
        label = f"{2024 + i // 12}-{1 + i % 12:02}"
        check(label == month["month"] == plan[i]["month"], "month mismatch")
        start = datetime.fromisoformat(label+"-01").replace(tzinfo=ZONE)
        end = (start + timedelta(days=32)).replace(day=1)
        lo, hi = (t.astimezone(timezone.utc).replace(tzinfo=None) for t in (start, end))
        period = set(series(lo, hi))
        gaps = set()
        for span in month["bicing"].get("gaps") or []:
            begin, end = utc(span["from_utc"]), utc(span["until_utc"])
            check(lo <= begin < end <= hi, "gap outside month")
            gap = set(series(begin, end))
            check(gap and gap <= period and not gap & gaps, "invalid or overlapping gaps")
            gaps.update(gap)
        check(len(period) - len(gaps) == month["bicing"]["occupied_hours"], "bad hours")
        file = next(f for f in month["files"] if f["kind"] == "private")
        path = verified(store / f"{i:02}-private.csv.gz", file["sha256"], file["bytes"])
        with gzip.open(path, "rt", encoding="utf-8", newline="") as src:
            for row in csv.DictReader(src):
                if row["kind"] != "hour":
                    continue
                when, key = utc(row["utc"]), row["opaque_id"]
                check(when in period and key and key not in ids, "invalid hour key")
                period.remove(when)
                ids.add(key)
                if when in gaps:
                    missing[when] = (key, label)
        check(not period, "incomplete hour map")
        periods.append((lo, hi, plan[i]["bicing_status"], month["bicing"], gaps))
    return missing, periods


def secondary(source, pin, missing):
    manifest = json.loads(verified(source / "manifest.json", pin).read_bytes())
    check(manifest["schema"] == "bicing-secondary-inputs/v1" and
          manifest["attribution"] == ATTRIBUTION, "invalid secondary manifest")
    files, sizes = {}, {}
    for entry in manifest["inputs"]:
        name = entry["file"]
        check(re.fullmatch(r"202[45](?:\.json|[01][0-9]-bicing-stats\.parquet)", name)
              and name not in files, "invalid or duplicate input")
        url = f"https://data.citybik.es/dumps/by-network/{name[:4]}/"
        if name.endswith(".parquet"):
            url += name
        check(entry["url"] == url, "wrong origin")
        files[name] = verified(source / "raw" / name, entry["sha256"], entry["bytes"])
    for y in (2024, 2025):
        catalogue = json.loads(files.pop(f"{y}.json").read_bytes())
        for entry in catalogue:
            if re.fullmatch(fr"{y}[01][0-9]-bicing-stats\.parquet", entry["name"]):
                check(entry["name"] not in sizes, "duplicate catalogue entry")
                sizes[entry["name"]] = entry["size"]
    targets = {h.strftime("%Y%m-bicing-stats.parquet") for h in missing}
    check(set(files) == targets & set(sizes), "incomplete coverage of listed gap months")
    for name, path in files.items():
        check(sizes[name] == path.stat().st_size, "catalogue size mismatch")
    return files


def controls(db):
    """Match unambiguous station-minutes against shifted times in the same archive."""
    for name, table, time, count, valid in (
        ("samples", "status", "updated", "bikes",
         "service AND updated - reported BETWEEN 0 AND 900 AND bikes >= 0"),
        ("changes", "events", "epoch(ts)::BIGINT", "bikes", "online"),
    ):
        db.execute(f"""
            CREATE OR REPLACE TEMP TABLE {name} AS
            SELECT sid, {time} // 60 AS mi, min({count}) AS stock FROM {table}
            WHERE {valid} GROUP BY sid, mi HAVING min({count}) = max({count})
        """)
    stats = []
    for offset in (0, -60, 60, -120, 120):
        pairs, same, stations = db.execute("""
            SELECT count(*), count(*) FILTER (WHERE a.stock=b.stock), count(DISTINCT a.sid)
            FROM samples a JOIN changes b ON a.sid=b.sid AND a.mi=b.mi+?
        """, [offset]).fetchone()
        stats.append(dict(shift_minutes=offset, stations=stations, pairs=pairs, equal_stock=same))
    check(all(s["pairs"] > 0 for s in stats) and all(
        stats[0]["equal_stock"] * s["pairs"] > s["equal_stock"] * stats[0]["pairs"]
        for s in stats[1:]), "UTC overlap check failed")
    return stats


def select_events(db, file):
    """Member timestamps are timezone-naive. Treat as UTC and test overlapping months."""
    db.execute("""
        CREATE OR REPLACE TEMP TABLE events AS
        SELECT tag, nuid, nuid::INTEGER AS sid, latitude AS lat, longitude AS lon,
               bikes, timestamp AS ts, (extra->>'online')::BOOLEAN AS online,
               (extra->>'normal_bikes')::INTEGER+(extra->>'ebikes')::INTEGER AS total,
               json_type(extra,'$.online') AS online_type, (extra->>'uid') AS uid
        FROM read_parquet(?)
    """, [str(file)])
    rows, bad = db.execute("""
        SELECT count(*), count(*) FILTER (WHERE
            (tag='bicing' AND sid>0 AND sid::VARCHAR=nuid AND nuid=uid AND
             typeof(ts)='TIMESTAMP' AND online_type='BOOLEAN' AND lat BETWEEN 41 AND 42 AND
             lon BETWEEN 2 AND 3 AND online IS NOT NULL AND bikes >= 0 AND
             (NOT online OR bikes=total) AND strftime(ts,'%Y%m')=? AND
             ts=date_trunc('second', ts)) IS NOT TRUE)
        FROM events
    """, [file.name[:6]]).fetchone()
    check(rows and not bad, "invalid Bicing events")
    return rows


def status_input(raw, source):
    name = source["file"]
    check(re.fullmatch(r"202[45]_[01][0-9]_[A-Za-z]+_BicingNou_ESTACIONS\.7z", name),
          "invalid status archive")
    return verified(raw / name, source["sha256"], source["bytes"])


def primary_archive(db, raw, work, source, lo, hi, stats, gaps):
    """Read each pinned municipal status file, including its out-of-month events."""
    path = status_input(raw, source)
    name = path.name
    flat = work / "status.csv"
    with flat.open("wb") as target:
        subprocess.run(["bsdtar", "-xOf", str(path), Path(name).stem + ".csv"],
                       stdout=target, check=True)
    db.execute("""
        CREATE OR REPLACE TEMP TABLE status AS
        SELECT station_id::INTEGER AS sid, last_updated::BIGINT AS updated,
               last_reported::BIGINT AS reported, status='IN_SERVICE' AS service,
               num_bikes_available::INTEGER AS bikes
        FROM read_csv(?, header=true, nullstr=['NA',''], all_varchar=true)
        WHERE station_id IS NOT NULL AND last_updated IS NOT NULL
    """, [str(flat)])
    rows = db.execute("""
        SELECT make_timestamp((updated // 3600) * 3600000000) AS h, count(*)
        FROM status GROUP BY h
    """).fetchall()
    inside = {h: n for h, n in rows if lo <= h < hi}
    spills = {h: n for h, n in rows if h < lo or h >= hi}
    check(set(inside) == set(series(lo, hi)) - gaps and sum(inside.values()) == stats["rows"]
          and sum(spills.values()) == stats["excluded"].get("status_outside_month", 0),
          f"primary ledger disagrees with {name}")
    return spills


def extract(db, missing, writer, hourly):
    """Retain endpoints only for conflict-free online station-hours at one location."""
    db.execute("""
        CREATE OR REPLACE TEMP TABLE cuts AS
        SELECT h, sid, min(lat) AS lat, min(lon) AS lon, count(*) AS events,
            min(ts) AS start_ts, max(ts) AS end_ts, arg_min(bikes, ts) AS first_bikes,
            arg_max(bikes, ts) AS last_bikes, bool_and(online)
            AND min(lat)=max(lat) AND min(lon)=max(lon)
            AND count(*)=count(DISTINCT ts) AS accepted
        FROM events JOIN gaps ON date_trunc('hour', ts)=h GROUP BY h, sid
    """)
    rejected = db.execute("SELECT count(*) FROM cuts WHERE NOT accepted").fetchone()[0]
    db.execute("""
        SELECT h, sid, lat, lon, events, start_ts, end_ts, first_bikes, last_bikes
        FROM cuts WHERE accepted ORDER BY h, sid
    """)
    while batch := db.fetchmany(8192):
        for h, sid, lat, lon, count, first, last, a, b in batch:
            span = int((last-first).total_seconds())
            writer.writerow((missing[h][0], sid, lat, lon, count, stamp(first), stamp(last),
                             a, b, span))
            bucket = hourly.setdefault(h, [0, 0, 0])
            bucket[0] += count
            bucket[1] += 1
            bucket[2] += int(span >= 1800)
    return rejected


def write_hours(path, missing, files, hourly):
    months = {}
    with path.open("x", encoding="utf-8", newline="") as out:
        writer = csv.writer(out)
        writer.writerow(HOURLY)
        for h, (key, label) in sorted(missing.items()):
            name = h.strftime("%Y%m-bicing-stats.parquet")
            counts = hourly.get(h)
            if name not in files:
                check(not counts, "events with missing source")
                reason, name = "no_secondary_archive", ""
            else:
                reason = "secondary_events_only" if counts else "no_secondary_events"
            writer.writerow((key, stamp(h), label, reason, *(counts or ("", "", "")), name))
            group = months.setdefault(label, dict(gap_hours=0, hours_with_events=0,
                                                  hours_with_span30=0, station_hours=0))
            group["gap_hours"] += 1
            if counts:
                group["hours_with_events"] += 1
                group["hours_with_span30"] += int(counts[2] > 0)
                group["station_hours"] += counts[1]
    return months


def build(db, base, work, dest, files, periods, missing):
    db.execute("CREATE TEMP TABLE gaps(h TIMESTAMP PRIMARY KEY)")
    db.executemany("INSERT INTO gaps VALUES (?)", [(h,) for h in missing])
    spills, matches, hourly, sources = {}, {}, {}, {}
    possible_primary = set()
    with (dest / "stations.csv.gz").open("xb") as sink, \
            gzip.GzipFile(filename="", mode="wb", fileobj=sink, mtime=0, compresslevel=6) as z, \
            io.TextIOWrapper(z, encoding="utf-8", newline="") as table:
        writer = csv.writer(table)
        writer.writerow(STATIONS)
        for lo, hi, src, stats, gaps in periods:
            label = lo.replace(tzinfo=timezone.utc).astimezone(ZONE).strftime("%Y-%m")
            if src:
                outside = primary_archive(db, base / "raw", work, src, lo, hi, stats, gaps)
                spills[label] = {stamp(h): n for h, n in sorted(outside.items())}
                possible_primary.update(missing.keys() & outside.keys())
                check(not possible_primary, "review spillovers in a gap")
            else:
                check(not stats["rows"], "undocumented primary rows")
            name = label.replace("-", "") + "-bicing-stats.parquet"
            if name in files:
                rows = select_events(db, files[name])
                if src:
                    matches[label] = controls(db)
                excluded = extract(db, missing, writer, hourly)
                sources[name] = dict(rows=rows, excluded_gap_station_hours=excluded)
    months = write_hours(dest / "hourly.csv", missing, files, hourly)
    return dict(
        primary_archives=len(spills), outside_month_rows=sum(sum(s.values()) for s in spills.values()),
        spillover_rows_by_utc_hour=spills, primary_gap_hours=len(missing),
        primary_hours_restored=len(possible_primary), hours_with_secondary_events=len(hourly),
        hours_without_events=len(missing)-len(hourly),
        events=sum(g[0] for g in hourly.values()), station_hours=sum(g[1] for g in hourly.values()),
        station_hours_span30=sum(g[2] for g in hourly.values()),
        by_local_month=months, utc_month_sources=sources, same_minute_controls=matches,
    )


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("base", type=Path, help="private P0 audit root")
    parser.add_argument("source", type=Path, help="CityBikes directory with manifest.json and raw/")
    parser.add_argument("--dataset-sha256", required=True)
    parser.add_argument("--manifest-sha256", required=True)
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument("--out", type=Path, help="new directory for a full offline rebuild")
    mode.add_argument("--verify", type=Path, help="existing output directory")
    parser.add_argument("--summary-sha256", help="expected summary hash, required for --verify")
    args = parser.parse_args()
    missing, periods = primary(args.base, args.dataset_sha256)
    files = secondary(args.source, args.manifest_sha256, missing)
    expected = dict(schema=SCHEMA, dataset_sha256=args.dataset_sha256,
                    manifest_sha256=args.manifest_sha256, attribution=ATTRIBUTION)
    output_names = ("hourly.csv", "stations.csv.gz")
    if args.verify:
        check(args.summary_sha256, "--verify requires --summary-sha256")
        doc = json.loads(verified(args.verify / "summary.json", args.summary_sha256).read_bytes())
        check(all(doc[key] == value for key, value in expected.items()), "summary mismatch")
        for _, _, source, _, _ in periods:
            if source:
                status_input(args.base / "raw", source)
        for name in output_names:
            verified(args.verify / name, doc["files"][name])
        print(args.summary_sha256)
        return
    check(not args.summary_sha256, "--summary-sha256 applies only to --verify")
    import duckdb
    check(not args.out.exists(), "choose a new output directory")
    with tempfile.TemporaryDirectory(dir=args.out.parent) as tmp:
        work = Path(tmp)
        stage = work / "staging"
        stage.mkdir(mode=0o700)
        with duckdb.connect(config={"threads": 2, "memory_limit": "768MB",
                                   "temp_directory": str(work / "spill"),
                                   "autoinstall_known_extensions": False,
                                   "autoload_known_extensions": False}) as db:
            audit = build(db, args.base, work, stage, files, periods, missing)
        expected.update(audit, files={name: digest(stage / name) for name in output_names})
        (stage / "summary.json").write_text(json.dumps(expected, indent=2, sort_keys=True)+"\n",
                                           encoding="utf-8")
        stage.rename(args.out)
    print(digest(args.out / "summary.json"))


if __name__ == "__main__":
    main()
