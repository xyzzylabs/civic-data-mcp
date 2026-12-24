#!/usr/bin/env python3
"""Verify the district, gap and weather tables and join by exact elapsed hour."""

import argparse
import csv
from collections import Counter
import datetime as dt
from decimal import Decimal
import gzip
import hashlib
import io
import json
from pathlib import Path
import tempfile
from zoneinfo import ZoneInfo

ZONE = ZoneInfo("Europe/Madrid")
HOUR = dt.timedelta(hours=1)
UTC = dt.timezone.utc
POWER = "power-2024-2025.json"
INPUTS = "quality-2024-2025.json"


def check(ok, message):
    if not ok:
        raise ValueError(message)


def digest(blob):
    return hashlib.sha256(blob).hexdigest()


def read(path, pin):
    check(not path.is_symlink() and path.is_file() and 0 < path.stat().st_size <= 64 << 20,
          f"invalid file {path.name}")
    data = path.read_bytes()
    check(digest(data) == pin, f"digest mismatch for {path.name}")
    return data


def parsed(blob):
    return csv.DictReader(io.StringIO(blob.decode("utf-8")))


def keyed(rows, *columns):
    result = {}
    for row in rows:
        key = tuple(row[k] for k in columns) if len(columns) != 1 else row[columns[0]]
        check(key and key not in result, f"invalid or duplicate key for {columns}")
        result[key] = row
    return result


def utc(t):
    return t.isoformat().replace("+00:00", "Z")


def power_series(path, plan, blob):
    """Independently check the Go adapter output against every raw UTC row."""
    table = keyed(parsed(blob), "utc")
    seen = set()
    for entry in plan:
        month = entry["month"]
        raw = read(path / (month + ".csv"), entry["sha256"])
        data = raw.decode("utf-8").split("-END HEADER-", 1)[1].lstrip()
        for row in csv.DictReader(io.StringIO(data)):
            at = dt.datetime(*(int(row[key]) for key in ("YEAR", "MO", "DY", "HR")), tzinfo=UTC)
            if at.astimezone(ZONE).strftime("%Y-%m") != month:
                continue
            k = utc(at)
            check(k not in seen and table[k]["source_month"] == month, "misfiled POWER hour")
            seen.add(k)
            for raw_field, name in (("T2M", "power_temperature_c"), ("PRECTOTCORR", "power_rain_mm")):
                n = Decimal(row[raw_field]) if row[raw_field] else None
                check((None if n is None or n == -999 else n) ==
                      (Decimal(table[k][name]) if table[k][name] else None), "POWER disagreement")
    check(seen == set(table), "missing or extra POWER timestamps")
    return table


def gaps(channel):
    result = set()
    for g in channel.get("gaps", []):
        t, end = [dt.datetime.fromisoformat(g[k].replace("Z", "+00:00"))
                  for k in ("from_utc", "until_utc")]
        check(t < end and end - t <= 745 * HOUR, "invalid gap length")
        while t < end:
            check(utc(t) not in result, "overlapping primary gaps")
            result.add(utc(t))
            t += HOUR
        check(t == end, "non-hour gap")
    return result


def source_tables(p, plan):
    specs = [("weather", "summary", "sha256"), ("bicing", "summary", "files"),
             ("districts", "receipt", "file_sha256"), ("secondary", "summary", "files")]
    for folder, label, files in specs:
        name = f"{folder}/{label}.json"
        source = json.loads(read(p/name, plan["sha256"][name]))
        check(source["dataset_sha256"] == plan["dataset_sha256"], "cross-edition join")
        if folder == "secondary":
            check(all(source[f"{key}_sha256"] == plan["sha256"][n] for key, n in
                      (("bicing", "bicing/summary.json"), ("districts", "districts/receipt.json"))),
                  "secondary table has different parents")
        for file in ("hourly.csv", "grid.csv", "profiles.csv") if folder == "districts" else ("hourly.csv",):
            yield parsed(read(p/folder/file, source[files][file]))


def aggregate(base, p, plans):
    plan_bytes = (plans/INPUTS).read_bytes()
    plan = json.loads(plan_bytes)
    check(plan["schema"] == "quality-inputs/v1", "unknown input version")
    dataset = plan["dataset_sha256"]
    store = base/"store"/"research"/dataset
    coverage = json.loads(read(store/"coverage.json", dataset))
    series = power_series(p/"power", json.loads(read(plans/POWER, plan["power_plan_sha256"])),
                          read(p/"power/hourly.csv", plan["sha256"]["power/hourly.csv"]))
    obs, events, by_area, grid, reference, extra = source_tables(p, plan)
    obs, events = keyed(obs, "hour_id"), keyed(events, "hour_id")
    grid, ref = keyed(grid, "area_id"), keyed(reference, "period", "district_code")
    extra = keyed(extra, "hour_id", "district_code")
    codes = sorted(k for label, k in ref if label == "all")
    check(len(codes) == 10 and len(grid) == coverage["cells"], "incomplete grid")
    counts, totals, hourly, points = {}, {}, [], []
    for i, month in enumerate(coverage["months"]):
        label = month["month"]
        data = read(store/f"{i:02}-private.csv.gz", month["files"][3]["sha256"])
        clock = []
        for record in parsed(gzip.decompress(data)):
            if record["kind"] == "hour":
                clock.append((record["opaque_id"], record["utc"]))
            if i == 0 and record["kind"] == "area":
                cell = grid.pop(record["opaque_id"])
                points.append([int(record["east_m"]), int(record["north_m"]),
                               cell["district_code"], int(cell["both_usable_hours"])])
        missing = gaps(month["bicing"])
        no_noise = gaps(month["noise"])
        check(len(clock) == month["hours"], "clock size")
        start = dt.datetime.strptime(label, "%Y-%m").replace(tzinfo=ZONE).astimezone(UTC)
        periods = ("all", label[:4], label)
        for j, (token, ts) in enumerate(clock):
            t = start + j*HOUR
            weather, model = obs.pop(token), series.pop(ts)
            check(ts == utc(t) == weather["utc"], "clock mismatch")
            event = events.pop(token, None)
            check((event is not None) == (ts in missing), "Bicing gap misalignment")
            if event:
                check(event["utc"] == ts and event["month"] == label, "secondary clock mismatch")
            reporting = ts not in missing
            check(int(weather["both_networks_reporting_citywide"]) ==
                  int(reporting and ts not in no_noise), "coverage disagreement")
            has_event = bool(event and int(event["citybikes_events"] or 0) > 0)
            strict, checked, any_obs = (int(weather[key]) for key in
                                        ("xema_complete", "observed_complete", "observed_or_port"))
            power = int(bool(model["power_temperature_c"] and model["power_rain_mm"]))
            check(0 <= strict <= checked <= any_obs <= 1, "bad quality tier")
            conditions = dict(hours=1, bicing_hours=int(reporting), citybikes_hours=int(has_event),
                              unresolved_bike_hours=int(not reporting and not has_event),
                              xema_strict_hours=strict, xema_checked_hours=checked,
                              observed_or_port_hours=any_obs, power_hours=power)
            for key in periods:
                totals.setdefault(key, Counter()).update(conditions)
            support, secondary = 0, 0
            seen = set()
            for _ in codes:
                a = next(by_area)
                code = a["district_code"]
                check(code in codes and code not in seen and a["hour_id"] == token, "district key")
                seen.add(code)
                b = extra.pop((token, code), None)
                check((b is not None) == (not reporting), "secondary district misalignment")
                if b:
                    check(b["from_utc"] == ts and b["cells"] == a["cells"] and
                          b["cells_with_usable_noise"] == a["noise_usable_cells"] and
                          int(a["bicing_reporting_cells"]) == 0, "secondary location or hour mismatch")
                both = int(a["both_usable_cells"])
                values = dict(cell_hours=int(a["cells"]), noise_usable=int(a["noise_usable_cells"]),
                              bicing_usable=int(a["bicing_usable_cells"]), both_usable=both,
                              both_strict_weather=both*strict, both_checked_weather=both*checked,
                              secondary_cells=int(b["cells_with_events"] or 0) if b else 0,
                              secondary_with_noise=int(b["cells_with_events_and_usable_noise"] or 0) if b else 0)
                support += both
                secondary += values["secondary_with_noise"]
                for key in periods:
                    counts.setdefault((key, code), Counter()).update(values)
            hourly.append(dict(hour_id=token, utc=ts, month=label,
                               local_time=t.astimezone(ZONE).isoformat(),
                               municipal_bicing_reporting=int(reporting),
                               secondary_status=event["reason"] if event else "outside_gap",
                               citybikes_events=event["citybikes_events"] if event else "",
                               both_usable_cells=support, secondary_with_noise_cells=secondary if has_event else "",
                               xema_strict=strict, xema_checked=checked, observed_or_port=any_obs,
                               power_temperature_c=model["power_temperature_c"], power_rain_mm=model["power_rain_mm"]))
        check(sum(counts[label, code]["both_usable"] for code in codes) ==
              month["both_usable_cell_hours"], "primary denominator changed")
    check(not any((grid, obs, events, extra, series)) and next(by_area, None) is None,
          "unconsumed source records")
    result = []
    for key in sorted(totals, key=lambda x: (x != "all", len(x), x)):
        rows = []
        for code in codes:
            a = ref.pop((key, code))
            v = counts[key, code]
            check(v["cell_hours"] == int(a["cells"])*totals[key]["hours"] and
                  all(v[k] == int(a[k + "_cell_hours"]) for k in ("noise_usable", "bicing_usable", "both_usable")),
                  "district count disagreement")
            rows.append(dict(code=code, name=a["district_name"], cells=int(a["cells"]), **v))
        result.append(dict(period=key, **totals[key], districts=rows))
    check(not ref, "unexpected profile period")
    doc = dict(schema="research-quality/v1", dataset_sha256=dataset,
               evidence_sha256=digest(plan_bytes), periods=result)
    return doc, hourly, points


def write_csv(path, rows):
    with path.open("w", newline="", encoding="utf-8") as stream:
        writer = csv.DictWriter(stream, fieldnames=list(rows[0]))
        writer.writeheader()
        writer.writerows(rows)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("baseline", type=Path)
    parser.add_argument("supplements", type=Path)
    parser.add_argument("out", type=Path)
    args = parser.parse_args()
    check(not args.out.exists() and not args.out.is_symlink(), "choose a new destination")
    plans = Path(__file__).resolve().parents[1]/"examples"/"research"
    doc, hourly, points = aggregate(args.baseline, args.supplements, plans)
    payload = json.dumps(doc, sort_keys=True, ensure_ascii=False, separators=(",", ":")).encode()
    pin = digest(payload)
    with tempfile.TemporaryDirectory(dir=args.out.parent) as tmp:
        stage = Path(tmp)/"report"
        (stage/"quality").mkdir(parents=True, mode=0o700)
        (stage/"quality"/(pin+".json")).write_bytes(payload)
        (stage/"query.json").write_text(json.dumps(dict(quality_sha256=pin, period="all"))+"\n")
        write_csv(stage/"hourly.csv", hourly)
        write_csv(stage/"coverage.csv", [dict(period=p["period"], **d) for p in doc["periods"] for d in p["districts"]])
        view = Path(__file__).with_name("research_quality.html").read_text(encoding="utf-8")
        data = json.dumps(dict(periods=doc["periods"], points=points), ensure_ascii=False)
        (stage/"index.html").write_text(view.replace("/*DATA*/", data.replace("<", r"\u003c")), encoding="utf-8")
        stage.rename(args.out)
    print(pin)


if __name__ == "__main__":
    main()
