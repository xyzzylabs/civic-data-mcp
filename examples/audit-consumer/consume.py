"""Verify two synthetic cases against independent pins, without importing Civic."""

import argparse
import csv
from datetime import datetime
import hashlib
import io
import json
from pathlib import Path
import subprocess
import sys
import tempfile
from zoneinfo import ZoneInfo


ZONE = "Europe/Madrid"
STEP = 3600
LIMIT = 30
START = int(datetime.fromisoformat("2024-10-26T23:00:00+00:00").timestamp())
END = START + 4 * STEP
CLOCK = {"zone": ZONE, "cadence_seconds": STEP, "max_delay_seconds": LIMIT}
COVERAGE = {"start_unix": START, "end_unix": END, "bin_seconds": STEP, "max_age_seconds": LIMIT}
PINS = Path(__file__).with_name("pins.json")

# One synthetic row per observed key. The last field is a flag only in this example.
POSITIVE = """id,snapshot_utc,snapshot_local,device_utc,value
A,2024-10-26T23:00:00Z,2024-10-27T01:00:00,2024-10-26T23:00:00Z,1
B,2024-10-26T23:00:00Z,2024-10-27T01:00:00,2024-10-26T22:59:30Z,1
A,2024-10-27T00:00:00Z,2024-10-27T02:00:00,2024-10-27T00:00:00Z,0
B,2024-10-27T00:00:00Z,2024-10-27T02:00:00,2024-10-26T23:59:30Z,1
A,2024-10-27T01:00:00Z,2024-10-27T02:00:00,2024-10-27T01:00:00Z,1
B,2024-10-27T01:00:00Z,2024-10-27T02:00:00,2024-10-27T01:00:00Z,1
A,2024-10-27T02:00:00Z,2024-10-27T03:00:00,2024-10-27T02:00:00Z,1
B,2024-10-27T02:00:00Z,2024-10-27T03:00:00,2024-10-27T02:00:00Z,1
"""
NEGATIVE = """id,snapshot_utc,snapshot_local,device_utc,value
A,2024-10-26T23:00:00Z,2024-10-27T01:00:00,2024-10-26T23:00:00Z,1
A,2024-10-27T00:00:00Z,2024-10-27T02:00:00,2024-10-27T00:00:00Z,0
B,2024-10-27T00:00:00Z,2024-10-27T02:00:00,2024-10-26T23:59:29Z,1
B,2024-10-27T01:00:00Z,2024-10-27T02:00:00,2024-10-27T01:00:00Z,1
A,2024-10-27T02:00:00Z,2024-10-27T03:00:00,,1
B,2024-10-27T02:00:00Z,2024-10-27T02:00:00,2024-10-27T02:00:00Z,1
"""
CASES = {"positive": POSITIVE, "negative": NEGATIVE}


def epoch(utc):
    return int(datetime.strptime(utc, "%Y-%m-%dT%H:%M:%S%z").timestamp())


def inputs(case):
    source = CASES[case]
    rows = io.StringIO()
    writer = csv.writer(rows, lineterminator="\n")
    writer.writerow(["id", "snapshot_unix", "device_unix", "in_service"])
    for row in csv.DictReader(io.StringIO(source)):
        device = row["device_utc"]
        writer.writerow([row["id"], epoch(row["snapshot_utc"]),
                         epoch(device) if device else "", row["value"]])
    return {"clock.csv": source.encode(), "rows.csv": rows.getvalue().encode(),
            "roster.csv": b"id\nA\nB\n"}


def produce(bindir, data):
    with tempfile.TemporaryDirectory() as tmp:
        roster = Path(tmp) / "roster.csv"
        roster.write_bytes(data["roster.csv"])
        clock = subprocess.check_output([
            bindir / "civic-clock-audit", "-zone", ZONE, "-cadence-seconds", str(STEP),
            "-max-delay-seconds", str(LIMIT)], input=data["clock.csv"])
        coverage = subprocess.check_output([
            bindir / "civic-temporal-audit", "-roster", roster,
            "-start", str(START), "-end", str(END), "-bin-seconds", str(STEP),
            "-max-age-seconds", str(LIMIT)], input=data["rows.csv"])
    return {"clock.json": clock, "coverage.json": coverage}


def hashes(data):
    return {name: hashlib.sha256(raw).hexdigest() for name, raw in data.items()}


def require(ok, message):
    if not ok:
        raise ValueError(message)


def check_observations(data, zone, pairs, timeline, bins):
    # These small fixtures have valid wall labels and at most one row per ID and slot.
    observed = {key: set() for key in data["roster.csv"].decode().splitlines()[1:]}
    matched = ambiguous = resolved = 0
    for row in csv.DictReader(io.StringIO(data["clock.csv"].decode())):
        instant = epoch(row["snapshot_utc"])
        observed[row["id"]].add(instant)
        label = datetime.fromisoformat(row["snapshot_local"])
        candidates = set()
        for fold in (0, 1):
            stamp = int(label.replace(tzinfo=zone, fold=fold).timestamp())
            if datetime.fromtimestamp(stamp, zone).replace(tzinfo=None) == label:
                candidates.add(stamp)
        matched += instant in candidates
        ambiguous += len(candidates) == 2
        resolved += len(candidates) == 2 and instant in candidates
    require((matched, ambiguous, resolved) ==
            (pairs["matched"], pairs["ambiguous_local"], pairs["ambiguous_matched"]),
            "inconsistent local times")

    interior = 0
    for item in bins:
        start = item["start_unix"]
        missing = [times for times in observed.values() if start not in times]
        require(item["no_row"] == len(missing), "inconsistent roster absence")
        item["interior_missing_slots"] = sum(min(t) < start < max(t) for t in missing if t)
        interior += item["interior_missing_slots"]
    require(timeline["missing_slots"] == interior, "inconsistent gaps")


def consume(case, data, pins):
    digests = hashes(data)
    require(digests == pins[case], "input or report SHA-256 mismatch")
    clock = json.loads(data["clock.json"])
    coverage = json.loads(data["coverage.json"])
    require(clock["schema"] == "civic-clock-audit/v1" and clock["config"] == CLOCK,
            "unexpected clock contract")
    require(coverage["schema"] == "civic-temporal-audit/v1" and coverage["config"] == COVERAGE,
            "unexpected coverage contract")
    require(clock["input_sha256"] == digests["clock.csv"]
            and coverage["rows_sha256"] == digests["rows.csv"]
            and coverage["roster_sha256"] == digests["roster.csv"], "wrong input binding")

    # The following cross-checks rely on the aligned, unique keys in these fixtures.
    size = len(data["roster.csv"].splitlines()) - 1
    count = len(data["clock.csv"].splitlines()) - 1
    pairs, timeline = clock["pairs"], clock["timeline"]
    require(size == coverage["roster_size"]
            and count == clock["rows"] == timeline["distinct_keys"] == coverage["rows_read"]
            and count == pairs["matched"] + pairs["mismatched"] + pairs["uncheckable"]
            and coverage["outside_window"] == coverage["outside_roster"] == 0,
            "inconsistent population")
    bins = coverage["bins"]
    zone = ZoneInfo(ZONE)
    for start, item in zip(range(START, END, STEP), bins, strict=True):
        require((item["start_unix"], item["end_unix"]) == (start, start + STEP)
                and item["no_row"] + item["listed"] == size
                and item["listed"] == item["recent"] + item["stale_only"] + item["uncertain"]
                and item["uncertain"] == sum(item["uncertain_by_reason"].values())
                and 0 <= item["recent_in_service"] <= item["recent"], "inconsistent bin")
        item["start_local"] = datetime.fromtimestamp(start, zone).isoformat()
    require(sum(item["listed"] for item in bins) == count, "inconsistent coverage")
    check_observations(data, zone, pairs, timeline, bins)
    return {
        "schema": "civic-audit-example/v1", "case": case, "sha256": digests,
        "clock_config": CLOCK, "coverage_config": COVERAGE, "roster_size": size,
        "pairs": pairs, "ambiguous_unresolved": pairs["ambiguous_local"] - pairs["ambiguous_matched"],
        "timeline": timeline, "device": clock["device"], "bins": bins,
        "no_row_id_bins": sum(item["no_row"] for item in bins),
        "limits": [
            "Synthetic inputs only. Both reports describe the same rows.",
            "UTC gaps cover interior slots only. Roster absence includes window edges.",
            "Freshness uses UTC even when a local label disagrees.",
            "No inference about service, trips, outages or causes of missing data.",
        ],
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("case", choices=CASES)
    source = parser.add_mutually_exclusive_group(required=True)
    source.add_argument("--bin", type=Path, help="directory with both trusted CLI executables")
    source.add_argument("--reports", type=Path, help="directory with clock.json and coverage.json")
    args = parser.parse_args()
    data = inputs(args.case)
    try:
        if args.bin:
            data.update(produce(args.bin.resolve(), data))
        else:
            for name in ("clock.json", "coverage.json"):
                with (args.reports / name).open("rb") as stream:
                    data[name] = stream.read(65537)
                    require(len(data[name]) <= 65536, "example report exceeds 64 KiB")
        result = consume(args.case, data, json.loads(PINS.read_bytes()))
    except (OSError, KeyError, ValueError, subprocess.CalledProcessError) as error:
        parser.exit(1, f"Could not verify example: {error}\n")
    print(json.dumps(result, sort_keys=True, indent=2))


if __name__ == "__main__":
    main()
