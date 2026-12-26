#!/usr/bin/env python3
"""Check roster denominators against the pinned synthetic temporal audit."""

import argparse
from collections import Counter
import csv
from hashlib import sha256
import json
from pathlib import Path
import subprocess
import tempfile


DATA = Path(__file__).resolve().parents[2] / "cmd/civic-temporal-audit/testdata"
PINS = {
    "roster.txt": "b9abcdfcb8c2838ce6c15693a1c6743c3194a8e19f650b0eb310c8a6ca299bd2",
    "rows.txt": "598f4a718e57fdfcaf94e8eed9264d580bff0ab810e10198b3367fd32cd7ca95",
    "expected.json": "4084163e2c82b007ae3e87f598fa050f3ae4d0e8fd9a5ccb598f092411dd9549",
}
CONFIG = dict(start_unix=10000, end_unix=12700, bin_seconds=900, max_age_seconds=900)
FIELDS = ("listed", "no_row", "stale_only", "uncertain", "recent", "recent_in_service")


def require(ok, message):
    if not ok:
        raise ValueError(message)


def evidence(row):
    """Classify one pinned fixture row, retaining the flag only on a recent row."""
    device = row["device_unix"]
    if device in ("", "0"):
        return "missing"
    if not device.isdecimal():
        return "invalid"
    age = int(row["snapshot_unix"]) - int(device)
    if age < 0:
        return "future"
    if age > CONFIG["max_age_seconds"]:
        return "stale"
    return "flagged" if row["in_service"] in ("1", "true") else "recent"


def reference_bin(ids, rows, start, end):
    counts = Counter()
    reasons = dict.fromkeys(("missing_only", "invalid_only", "future_only", "mixed"), 0)
    for key in ids:
        states = {evidence(r) for r in rows
                  if r["id"] == key and start <= int(r["snapshot_unix"]) < end}
        if not states:
            counts["no_row"] += 1
            continue
        counts["listed"] += 1
        if states & {"recent", "flagged"}:
            counts["recent"] += 1
            counts["recent_in_service"] += "flagged" in states
        elif states == {"stale"}:
            counts["stale_only"] += 1
        else:
            counts["uncertain"] += 1
            reason = next(iter(states)) + "_only" if len(states) == 1 else "mixed"
            reasons[reason] += 1
    return {"start_unix": start, "end_unix": end, "uncertain_by_reason": reasons,
            **{name: counts[name] for name in FIELDS}}


def verify(raw, roster, stream):
    ids = roster.decode().splitlines()[1:]
    rows = list(csv.DictReader(stream.decode().splitlines()))
    start, end, width = CONFIG["start_unix"], CONFIG["end_unix"], CONFIG["bin_seconds"]
    inside = [r for r in rows if start <= int(r["snapshot_unix"]) < end]
    bins = [reference_bin(ids, inside, t, min(t + width, end)) for t in range(start, end, width)]
    expected = {
        "schema": "civic-temporal-audit/v1", "config": CONFIG,
        "roster_sha256": sha256(roster).hexdigest(), "rows_sha256": sha256(stream).hexdigest(),
        "roster_size": len(ids), "rows_read": len(rows), "outside_window": len(rows) - len(inside),
        "outside_roster": sum(r["id"] not in ids for r in inside), "bins": bins,
    }
    # Re-encoding also distinguishes JSON booleans and numeric counts.
    report = json.loads(raw)
    require(json.dumps(report, sort_keys=True) == json.dumps(expected, sort_keys=True),
            "CLI output differs from the independent roster calculation")
    for b in report["bins"]:
        require(b["listed"] + b["no_row"] == len(ids)
                and b["listed"] == b["recent"] + b["stale_only"] + b["uncertain"]
                and b["uncertain"] == sum(b["uncertain_by_reason"].values())
                and 0 <= b["recent_in_service"] <= b["recent"], "invalid partition")
    return report


def invoke(cli, path, rows):
    return subprocess.run([cli, "-roster", path, "-start", "10000", "-end", "12700",
                           "-bin-seconds", "900", "-max-age-seconds", "900"],
                          input=rows, capture_output=True, timeout=10)


def check(cli):
    require(cli.is_absolute(), "supply an absolute path to the trusted civic-temporal-audit")
    files = {name: (DATA / name).read_bytes() for name in PINS}
    for name, digest in PINS.items():
        require(sha256(files[name]).hexdigest() == digest, f"fixture digest mismatch for {name}")
    roster, rows = files["roster.txt"], files["rows.txt"]
    duplicate = next(line for line in rows.splitlines(keepends=True) if line.startswith(b"B,"))
    cases = {"baseline": (roster, rows), "duplicate_row": (roster, rows + duplicate),
             "without_a": (roster.replace(b"\nA\n", b"\n"), rows)}
    result = {"schema": "civic-roster-control/v1"}
    with tempfile.TemporaryDirectory() as tmp:
        path = Path(tmp) / "roster.txt"
        missing = invoke(cli, path, rows)
        require(missing.returncode == 1 and not missing.stdout and missing.stderr,
                "missing roster must fail without a report")
        result["missing_roster_refused"] = True
        for name, (members, stream) in cases.items():
            path.write_bytes(members)
            run = invoke(cli, path, stream)
            run.check_returncode()
            report = verify(run.stdout, members, stream)
            bins = report["bins"]
            if name == "baseline":
                require(run.stdout == files["expected.json"], "baseline bytes changed")
                baseline = bins
            elif name == "duplicate_row":
                require(bins == baseline, "duplicate changed a bin")
            else:
                for old, new in zip(baseline, bins, strict=True):
                    require(new == dict(old, no_row=old["no_row"] - 1),
                            "dropping A should remove one absence per bin")
            result[name] = {
                "report_sha256": sha256(run.stdout).hexdigest(),
                "roster_size": report["roster_size"], "rows_read": report["rows_read"],
                "id_bins": report["roster_size"] * len(bins),
                **{field: sum(b[field] for b in bins) for field in FIELDS},
            }
    return result


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("cli", type=Path, help="absolute path to civic-temporal-audit")
    try:
        summary = check(parser.parse_args().cli)
    except (OSError, ValueError, subprocess.SubprocessError) as error:
        parser.exit(1, f"Roster check failed: {error}\n")
    print(json.dumps(summary, sort_keys=True, indent=2))
