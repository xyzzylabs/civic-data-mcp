#!/usr/bin/env python3
"""Project two synthetic flag observations in roster order."""

import argparse
import csv
from hashlib import sha256
import json
from pathlib import Path
from runpy import run_path
import subprocess
import tempfile


# Load the adjacent example without running its CLI or changing the import path.
CONTROL = run_path(str(Path(__file__).resolve().parents[1] / "roster-control/check.py"))
require = CONTROL["require"]


def project(ids, rows, audit_bin):
    values = dict.fromkeys(ids, "?")
    for row in rows:
        key = row["id"]
        at = int(row["snapshot_unix"])
        if key not in values or not audit_bin["start_unix"] <= at < audit_bin["end_unix"]:
            continue
        state = CONTROL["evidence"](row)
        if state == "flagged":
            values[key] = "1"
        elif state == "recent" and values[key] == "?":
            values[key] = "0"
    flags = "".join(values.values())
    require(len(flags) - flags.count("?") == audit_bin["recent"]
            and flags.count("1") == audit_bin["recent_in_service"],
            "projection disagrees with audited counts")
    return flags


def check(cli):
    require(cli.is_absolute(), "supply an absolute path to the trusted civic-temporal-audit")
    files = {}
    for name, digest in CONTROL["PINS"].items():
        raw = (CONTROL["DATA"] / name).read_bytes()
        require(sha256(raw).hexdigest() == digest, f"fixture digest mismatch for {name}")
        files[name] = raw

    roster, rows = files["roster.txt"], files["rows.txt"]
    duplicate = next(line for line in rows.splitlines(keepends=True) if line.startswith(b"B,"))
    cases = []
    with tempfile.TemporaryDirectory() as tmp:
        path = Path(tmp) / "roster.txt"
        for name, members, stream in (
            ("baseline", roster, rows),
            ("duplicate_row", roster, rows + duplicate),
            ("without_a", roster.replace(b"\nA\n", b"\n"), rows),
        ):
            path.write_bytes(members)
            run = CONTROL["invoke"](cli, path, stream)
            run.check_returncode()
            report = CONTROL["verify"](run.stdout, members, stream)
            if name == "baseline":
                require(run.stdout == files["expected.json"], "baseline bytes changed")
            ids = members.decode().splitlines()[1:]
            records = list(csv.DictReader(stream.decode().splitlines()))
            before, after = [project(ids, records, b) for b in report["bins"][:2]]
            cases.append({"id": name, "roster": "".join(ids), "before": before, "after": after,
                          "audit_sha256": sha256(run.stdout).hexdigest()})
    return {"schema": "civic_paired/v1", "cases": cases}


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("cli", type=Path, help="absolute path to civic-temporal-audit")
    try:
        result = check(parser.parse_args().cli)
    except (OSError, ValueError, subprocess.SubprocessError) as error:
        parser.exit(1, f"Paired observation check failed: {error}\n")
    print(json.dumps(result, separators=(",", ":")))
