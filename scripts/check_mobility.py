"""Rebuild April 2024 development inputs offline, then check every flow cell.

Run from the checkout with Python 3.10+ and the five Go commands on disk.
The supplied store is read-only. Only the files selected by the examples
are copied. No application index or network connection is needed to rebuild.
"""

import argparse
import csv
import hashlib
import io
import itertools
import json
import shutil
import subprocess
import tempfile
import zlib
from collections import defaultdict
from decimal import Decimal
from pathlib import Path

EXAMPLES = Path(__file__).resolve().parents[1] / "examples"


def check(ok, reason):
    if not ok:
        raise ValueError(reason)


def example(path):
    return json.loads((EXAMPLES / (path + ".json")).read_bytes())


def digest(data):
    return hashlib.sha256(data).hexdigest()


def verify_flows(root):
    """Use a separate decoder and Decimal arithmetic for the pinned prefix."""
    query = example("flows/april-2024")
    pins = example("flows/inputs")
    home = root / "flows" / query["snapshot_id"]
    index = (home / "index.json").read_bytes()
    check(digest(index) == query["snapshot_id"], "flow index digest")
    saved = json.loads(index)
    check(saved["inputs"] == pins, "flow input revisions")
    compressed = (home / "trips.csv.gz.prefix").read_bytes()
    check(digest(compressed) == pins["trips"]["sha256"], "flow prefix digest")
    stream = zlib.decompressobj(wbits=31)
    raw = stream.decompress(compressed, 64 << 20)
    check(not stream.eof and not stream.unconsumed_tail, "unexpected gzip bounds")
    complete, _, tail = raw.rpartition(b"\n")
    with (home / "crosswalk.csv").open(newline="", encoding="utf-8") as handle:
        sections = [r for r in csv.DictReader(handle, delimiter="|")
                    if r["municipio_ine"] == pins["municipality_ine"]]
    zones = sorted({r["distrito_mitma"] for r in sections})
    check(len(sections) == 1068 and len(zones) == 10, "Barcelona crosswalk")
    check(all(r["distrito_ine"] == r["distrito_mitma"] for r in sections), "district split")
    with (home / "discarded.csv").open(newline="", encoding="utf-8") as handle:
        discarded = {r["zona"] for r in csv.DictReader(handle, delimiter="|")}
    check(len(discarded) == 3 and discarded.isdisjoint(zones), "quality flags")
    cells = defaultdict(lambda: [0, Decimal(0), Decimal(0)])
    records = 0
    for row in csv.DictReader(io.StringIO(complete.decode("utf-8")), delimiter="|"):
        records += 1
        if row["origen"] in zones and row["destino"] in zones:
            key = row["periodo"], row["origen"], row["destino"]
            group = cells[key]
            group[0] += 1
            group[1] += Decimal(row["viajes"])
            group[2] += Decimal(row["viajes_km"])
    expected = []
    for h, origin, destination in itertools.product(range(24), zones, zones):
        period = f"{h:02d}"
        key = period, origin, destination
        result = dict(periodo=period, origin=origin, destination=destination,
                      status="absent_in_prefix", source_rows=0)
        if key in cells:
            count, trips, km = cells[key]
            result.update(status="partial", source_rows=count,
                          expanded_trips=f"{trips:.3f}", trip_km=f"{km:.3f}")
        expected.append(result)
    check(saved["cells"] == expected, "district-hour mismatch")
    check(records == saved["audit"]["complete_source_rows"], "source row count")
    check(len(tail) == saved["audit"]["ignored_unterminated_bytes"], "fragment length")
    print(f"Verified {records} complete rows, {len(tail)} tail bytes, "
          f"{sum(x[0] for x in cells.values())} internal rows, "
          f"{len(cells)} present and {len(expected)-len(cells)} absent cells.")


def replay(src, dest, bins, work):
    def run(command, *args, query=None, store=dest):
        cmd = [bins / command, "-store", store, *args]
        return subprocess.check_output(cmd, input=query, timeout=120)

    for layer, cases, manifest in (
        ("traffic", ("trams", "itineraris"), "pins"),
        ("gauges", ("april-2024",), "inputs"),
    ):
        pins = example(f"{layer}/{manifest}")["inputs"]
        for case in cases:
            query = example(f"{layer}/{case}")
            for key, value in query.items():
                if not key.endswith("snapshot_id"):
                    continue
                folder = src / layer / value
                file, = folder.glob("source.*")
                check(file.stat().st_size <= 48 << 20, "oversized city input")
                sha = digest(file.read_bytes())
                name, = [p["file"] for p in pins if p["sha256"] == sha]
                shutil.copyfile(file, work / name)
        meta = EXAMPLES / layer / (manifest + ".json")
        if layer == "traffic":
            for name in ("TRAMS", "ITINERARIS"):
                run("civic-traffic", "-manifest", meta, "-archive",
                    work / f"2024_04_Abril_{name}_{name}.csv")
        else:
            run("civic-gauges", "-manifest", meta, "-dir", work, "-month", "2024-04")
    raw = src / "flows" / example("flows/april-2024")["snapshot_id"]
    run("civic-flows", "-manifest", EXAMPLES / "flows/inputs.json", "-dir", raw)
    verify_flows(dest)
    for tool, directory, cases in (
        ("read_mobility_flows", "flows", ("april-2024", "pair")),
        ("read_traffic", "traffic", ("trams", "segment", "itineraris")),
        ("read_mobility_gauges", "gauges", ("april-2024", "circle")),
    ):
        for name in cases:
            query = (EXAMPLES / directory / (name + ".json")).read_bytes()
            rebuilt = run("civic", tool, query=query)
            check(rebuilt == run("civic", tool, query=query, store=src), f"{tool} replay")
            print(directory, name, digest(rebuilt))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("store", type=Path)
    parser.add_argument("--bin", type=Path, default=Path("bin"))
    params = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="civic-april-") as tmp:
        replay(params.store.resolve(), Path(tmp) / "store", params.bin.resolve(), Path(tmp))
