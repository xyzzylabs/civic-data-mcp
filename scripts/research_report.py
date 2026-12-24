#!/usr/bin/env python3
"""Generate a local coverage report and CSV after verifying the complete dataset."""

import argparse
import csv
from html import escape
import json
from pathlib import Path
import subprocess


def summarize(m):
    noise, bikes = m["noise"], m["bicing"]
    return dict(month=m["month"], expected_hours=m["hours"],
                noise_rows=noise["rows"], noise_hours=noise["occupied_hours"],
                noise_usable_id_hours=noise["usable_id_hours"],
                bicing_rows=bikes["rows"], bicing_hours=bikes["occupied_hours"],
                bicing_fresh_id_hours=bikes["fresh_id_hours"],
                bicing_usable_id_hours=bikes["usable_id_hours"],
                both_reporting_hours=m["both_reporting_hours"],
                both_usable_hours=m["both_usable_hours"], cell_hours=m["cell_hours"],
                both_reporting_cells=m["both_reporting_cell_hours"],
                both_usable_cells=m["both_usable_cell_hours"],
                empty_cells=m["empty_cell_hours"],
                missing_sources="|".join(sorted(m.get("missing", {}))),
                noise_denominator_note=noise.get("unknown_denominator_reason", ""),
                bicing_denominator_note=bikes.get("unknown_denominator_reason", ""),
                bicing_gaps_utc=" | ".join(
                    g["from_utc"] + " / " + g["until_utc"] for g in bikes.get("gaps", [])))


def page(d, rows):
    hours = d["hours"]
    cells = d["cell_hours"]
    paired = sum(r["both_usable_cells"] for r in rows)
    both = sum(r["both_usable_hours"] for r in rows)
    empty = sum(r["empty_cells"] for r in rows)
    lines = []
    for r in rows:
        h = r["expected_hours"]
        total = r["cell_hours"]
        gaps = r["bicing_gaps_utc"].replace(" | ", "<br>")
        note = "Missing publication" if r["missing_sources"] else (
            "Incomplete" if r["bicing_hours"] < h else "Present")
        detail = f'<details><summary>{note}</summary>{gaps}</details>' if gaps else note
        local = r["both_usable_cells"] / total
        lines.append(f'''<tr data-year="{r['month'][:4]}" data-gap="{int(bool(gaps))}">
        <th scope="row">{r['month']}</th><td>{h}</td><td>{r['noise_hours']}</td>
        <td>{r['bicing_hours']}</td><td>{r['both_usable_hours']}</td>
        <td class="bar"><span style="width:{100 * local:.3f}%"></span>{local:.1%}</td>
        <td>{r['both_usable_cells']:,}</td><td>{detail}</td></tr>''')
    return f'''<!doctype html><html lang="en"><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>Barcelona · Noise and Bicing coverage</title>
<style>
*{{box-sizing:border-box}}body{{margin:0;background:#f4f4ef;color:#14352f;font:16px/1.55 system-ui,sans-serif}}
main{{margin:auto;max-width:1180px;padding:4vw}}h1{{line-height:1.04;font-size:clamp(34px,5vw,68px);letter-spacing:-.05em;max-width:850px;margin:.45em 0}}
header{{color:#386257;text-transform:uppercase;letter-spacing:.13em;font-weight:650;font-size:12px}}
p{{max-width:830px}}section{{display:flex;flex-wrap:wrap;gap:14px;margin:32px 0}}
article{{background:#133d34;color:#fff;flex:1 1 200px;padding:22px;border-radius:12px}}
strong{{font-size:36px;display:block;font-variant-numeric:tabular-nums}}
article:last-child{{background:#f4d296;color:#4d3610}}label,select{{font:inherit}}
select{{padding:.35rem; margin-left:.5rem;background:white;color:inherit}}
.wrap{{overflow:auto;margin:15px 0}}table{{width:100%;border-collapse:collapse;font-variant-numeric:tabular-nums;background:white;font-size:14px}}
th,td{{border-bottom:1px solid #dfe6dc;text-align:right;padding:10px}}thead th{{background:#dae4da;vertical-align:bottom}}
th:first-child,td:last-child{{text-align:left;white-space:nowrap}}tr[data-gap="1"] td:last-child{{color:#87450d}}
summary{{cursor:pointer;text-decoration:underline}}.bar{{position:relative;min-width:100px}}
.bar span{{display:block;position:absolute;left:0;top:24%;height:52%;background:#65bd9e}}
footer{{overflow-wrap:anywhere;font-size:13px}}a{{color:#165c51}}@media print{{select,label{{display:none}}.wrap{{overflow:visible}}td,th{{font-size:10px;padding:4px}}}}
</style><main><header>Civic Data MCP &nbsp;/&nbsp; Research Edition {escape(d['engine_version'])}</header>
<h1>Where do noise and Bicing overlap?</h1>
<p>Barcelona · {rows[0]['month']} to {rows[-1]['month']} · {d['cells']:,} squares of 250 m × 250 m · {hours:,} elapsed hours</p>
<section><article><strong>{both / hours:.1%}</strong>of hours with both signals somewhere in the city<br>{both:,} of {hours:,}</article>
<article><strong>{paired / cells:.1%}</strong>of cell-hours with both signals within 500 m<br>{paired:,} of {cells:,}</article>
<article><strong>{empty:,}</strong>cell-hours with neither network reporting nearby</article></section>
<p>Each local observation pairs a grid cell with one hour. A channel counts as usable if at least one nearby sensor passes its quality checks. The two networks can cover the same hour in different neighborhoods. Repeated observations of one sensor can contribute to several cells.</p>
<label>Monthly detail<select id="filter"><option value="all">All months</option>
{''.join('<option>'+y+'</option>' for y in sorted(set(r['month'][:4] for r in rows)))}
<option value="gaps">Bicing gaps</option></select></label>
<div class="wrap"><table><thead><tr><th>Month</th><th>Expected<br>hours</th><th>Noise<br>hours</th><th>Bicing<br>hours</th>
<th>Both usable<br>hours</th><th>Local<br>share</th><th>Both usable<br>cell-hours</th><th>Bicing coverage</th></tr></thead>
<tbody>{''.join(lines)}</tbody></table></div>
<p>Noise and Bicing hours count any reporting across the city. Select an incomplete month’s status for missing Bicing intervals in UTC, exclusive of the end. Month boundaries use Europe/Madrid. The cards always cover the full period.</p>
<p>The noise feature requires 45 distinct uncontested minutes. Bicing requires stable capacity and location with fresh reports spanning 30 minutes. Station inventory does not establish trips. The complete historical active Bicing roster is unknown. Gaps do not establish an outage. No calendar or event labels enter these measurements.</p>
<footer><a href="coverage.csv">Monthly CSV</a> · <a href="coverage.json">Verified manifest</a>
<p>SHA-256 of coverage.json &nbsp; <code>{escape(d['dataset_sha256'])}</code></p></footer>
<script>document.getElementById('filter').onchange=function(){{for(const r of document.querySelectorAll('tbody tr'))r.hidden=!(this.value==='all'||r.dataset.year===this.value||(this.value==='gaps'&&r.dataset.gap==='1'))}}</script></main></html>'''


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("store", type=Path)
    parser.add_argument("dataset_sha256")
    parser.add_argument("destination", type=Path)
    parser.add_argument("--civic", default="bin/civic")
    args = parser.parse_args()
    response = subprocess.run(
        [args.civic, "-store", str(args.store), "get_research_coverage"],
        input=json.dumps({"dataset_sha256": args.dataset_sha256}),
        text=True, capture_output=True, check=True)
    data = json.loads(response.stdout)
    rows = [summarize(m) for m in data["months"]]
    dest = args.destination
    dest.mkdir(mode=0o700, parents=True, exist_ok=False)
    original = args.store / "research" / args.dataset_sha256 / "coverage.json"
    (dest / "coverage.json").write_bytes(original.read_bytes())
    with (dest / "coverage.csv").open("w", newline="", encoding="utf-8") as f:
        out = csv.DictWriter(f, fieldnames=list(rows[0]))
        out.writeheader()
        out.writerows(rows)
    (dest / "index.html").write_text(page(data, rows), encoding="utf-8")


if __name__ == "__main__":
    main()
