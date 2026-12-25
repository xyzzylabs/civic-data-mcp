"""Verify the full 1 April 2024 MITMS matrix and compare the pinned Barcelona prefix.

Python 3.10+ and the local snapshot are sufficient. This script reads no network
resources. It uses gzip, a pipe-delimited byte stream and Decimal independently
of the Go importer. Only aggregate verification metrics are printed.
"""

import argparse
import csv
import gzip
import hashlib
import itertools
import json
import re
import zlib
from collections import Counter, defaultdict
from decimal import Decimal
from pathlib import Path

EXAMPLES = Path(__file__).resolve().parents[1] / "examples" / "flows"
HEADER = (b"fecha|periodo|origen|destino|distancia|actividad_origen|actividad_destino|"
          b"estudio_origen_posible|estudio_destino_posible|residencia|renta|edad|sexo|viajes|viajes_km")
HOURS = tuple(f"{h:02d}".encode() for h in range(24))
WEIGHT = re.compile(rb"[0-9]+(?:\.[0-9]{1,3})?")


def check(valid, message):
    if not valid:
        raise ValueError(message)


def verify_source(folder, prefix, pins):
    for name in ("names", "crosswalk", "discarded"):
        path = folder / (name + ".csv")
        expected = prefix[name]
        check(path.stat().st_size == expected["bytes"] and
              hashlib.sha256(path.read_bytes()).hexdigest() == expected["sha256"],
              f"{name} size or SHA-256 mismatch")
    path = folder / "trips.csv.gz"
    info = prefix["trips"]
    check(path.stat().st_size == info["object_bytes"], "wrong full gzip length")
    with path.open("rb") as source:
        first = source.read(info["bytes"])
        digest = hashlib.sha256(first)
        check(digest.hexdigest() == info["sha256"], "wrong gzip prefix")
        while chunk := source.read(1 << 20):
            digest.update(chunk)
    for key in ("date", "municipality_ine", "crosswalk", "names", "discarded"):
        check(pins[key] == prefix[key], f"{key} revision mismatch")
    expected = dict(info, bytes=info["object_bytes"], sha256=digest.hexdigest())
    check(pins["trips"] == expected, "full gzip revision or SHA-256 mismatch")
    decoder = zlib.decompressobj(31)
    fragment = decoder.decompress(first, 64 << 20)
    check(not decoder.eof and not decoder.unconsumed_tail, "unexpected prefix bounds")
    return digest.hexdigest(), fragment.count(b"\n") - 1, len(fragment) - 1 - fragment.rfind(b"\n")


def geography(folder, pins):
    def records(name):
        with (folder / (name + ".csv")).open(encoding="utf-8", newline="") as src:
            yield from csv.DictReader(src, delimiter="|")

    city = pins["municipality_ine"]
    others = set()
    sections = set()
    counts = Counter()
    for row in records("crosswalk"):
        zone = row["distrito_mitma"]
        if row["municipio_ine"] != city:
            others.add(zone)
            continue
        check(row["seccion_ine"] not in sections and row["distrito_ine"] == zone and
              row["municipio_mitma"] == city and row["gau_mitma"] == "GAU Barcelona",
              "unexpected geography or duplicate census section")
        counts[zone] += 1
        sections.add(row["seccion_ine"])
    check(len(sections) == 1068 and len(counts) == 10 and others.isdisjoint(counts),
          "unexpected Barcelona crosswalk")
    names = {r["ID"]: r["name"] for r in records("names")}
    excluded = set()
    for row in records("discarded"):
        check(row["fecha"] == pins["date"].replace("-", "") and row["zona"] not in excluded,
              "invalid daily exclusion")
        excluded.add(row["zona"])
    check(len(excluded) == 3 and excluded.isdisjoint(counts), "unexpected excluded districts")
    return [dict(id=z, name=names[z], district_ine=z, municipality_mitma=city,
                 gau_mitma="GAU Barcelona", census_sections=counts[z], discarded=False)
            for z in sorted(counts)], len(excluded)


def scan(path, day, zones, prefix_rows):
    internal = defaultdict(lambda: [0, Decimal(0), Decimal(0)])
    prefix = {}
    ages = sexes = either = n = zero = 0
    hours = set(HOURS)
    with gzip.open(path, "rb") as stream:
        check(stream.readline(4097).rstrip(b"\r\n") == HEADER, "unexpected trip header")
        while line := stream.readline(4097):
            n += 1
            if n > 40_000_000 or (n % 8192 == 0 and stream.tell() > 4 << 30):
                raise ValueError("trip stream exceeds decode limits")
            if n == prefix_rows + 1:
                prefix = {k: v.copy() for k, v in internal.items()}
            fields = line.rstrip(b"\r\n").split(b"|")
            if len(line) > 4096 or len(fields) != 15 or fields[0] != day or fields[1] not in hours:
                raise ValueError(f"invalid trip row {n}")
            if fields[2] not in zones or fields[3] not in zones:
                continue
            check(WEIGHT.fullmatch(fields[13]) and WEIGHT.fullmatch(fields[14]),
                  f"invalid Barcelona measures at row {n}")
            age, sex = fields[11] == b"NA", fields[12] == b"NA"
            ages += age
            sexes += sex
            either += age or sex
            trips = Decimal(fields[13].decode())
            zero += trips == 0
            values = internal[tuple(fields[1:4])]
            values[0] += 1
            values[1] += trips
            values[2] += Decimal(fields[14].decode())
        decoded = stream.tell()
        check(decoded <= 4 << 30, "trip stream exceeds decode limits")
    check(n > prefix_rows and prefix, "incomplete trip stream")
    return internal, prefix, dict(complete_source_rows=n, decoded_bytes=decoded,
                                  internal_rows_with_na_age=ages, internal_rows_with_na_sex=sexes,
                                  internal_rows_with_na_age_or_sex=either, internal_zero_trip_rows=zero)


def summarize(cells):
    return dict(internal_rows=sum(v[0] for v in cells.values()), cells_with_rows=len(cells),
                zero_trip_cells=sum(v[1] == 0 for v in cells.values()),
                expanded_trips=f"{sum(v[1] for v in cells.values()):.3f}",
                trip_km=f"{sum(v[2] for v in cells.values()):.3f}")


def verify(folder, manifest, raw_only):
    prefix_pins = json.loads((EXAMPLES / "inputs.json").read_bytes())
    pins = json.loads(manifest.read_bytes())
    sha, count, tail = verify_source(folder, prefix_pins, pins)
    zones, exclusions = geography(folder, prefix_pins)
    codes = sorted(z["id"].encode() for z in zones)
    day = prefix_pins["date"].replace("-", "").encode()
    full, part, metrics = scan(folder / "trips.csv.gz", day, set(codes), count)
    expected = []
    for key in itertools.product(HOURS, codes, codes):
        hour, origin, destination = (v.decode() for v in key)
        cell = dict(periodo=hour, origin=origin, destination=destination,
                    status="unreported", source_rows=0)
        if key in full:
            rows, trips, km = full[key]
            cell.update(status="reported", source_rows=rows,
                        expanded_trips=f"{trips:.3f}", trip_km=f"{km:.3f}")
        expected.append(cell)
    full_stats = summarize(full)
    result = dict(date=prefix_pins["date"], municipality_ine=prefix_pins["municipality_ine"],
                  archive_sha256=sha, districts=len(codes), excluded_districts_national=exclusions,
                  full=dict(**metrics, **full_stats, unreported_cells=len(expected)-len(full)),
                  prefix=dict(**summarize(part), complete_source_rows=count, tail_bytes=tail),
                  unreported=[c for c in expected if not c["source_rows"]],
                  previously_absent_now_reported=len(full)-len(part),
                  previously_present_changed=sum(v != full[k] for k, v in part.items()),
                  verified_index_cells=0)
    if not raw_only:
        raw = (folder / "index.json").read_bytes()
        result["snapshot_id"] = hashlib.sha256(raw).hexdigest()
        check(folder.name == result["snapshot_id"], "Go index SHA-256 mismatch")
        index = json.loads(raw)
        audit = dict(complete_source_rows=metrics["complete_source_rows"],
                     internal_rows=full_stats["internal_rows"], ignored_unterminated_bytes=0,
                     internal_rows_with_na_age_or_sex=metrics["internal_rows_with_na_age_or_sex"],
                     discarded_districts_in_quality_file=exclusions)
        check(index["inputs"] == pins, "Go input pins mismatch")
        check(index["zones"] == zones, "Go geography mismatch")
        check(index["audit"] == audit, "Go audit mismatch")
        check(index["cells"] == expected, "Go district-hour cells mismatch")
        result["verified_index_cells"] = len(expected)
    return result


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("folder", type=Path, help="Full flow snapshot directory")
    parser.add_argument("--manifest", type=Path, default=EXAMPLES / "full-inputs.json",
                        help="Reviewed full input pins, defaults to examples/flows/full-inputs.json")
    parser.add_argument("--raw-only", action="store_true", help="Inspect raw files before indexing")
    args = parser.parse_args()
    print(json.dumps(verify(args.folder, args.manifest, args.raw_only), indent=2))
