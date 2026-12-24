# Barcelona district coverage

This operator-only analysis uses the [verified 2024–2025 panel](research.md). It groups observations by where the measurement is supported. Sensor ownership, station counts by administrative address and population coverage are separate questions. Keep the outputs private. The hour and area IDs can be linked to the P0 operator tables. District names and gap dates can reveal place and time.

## Attribution and quality

Each 250 m square belongs to the district with the largest intersection area in EPSG:25831. Exact ties, including a possible boundary touch with zero area, use the lower two-digit district code. A partial square counts once, with the same weight as a full square. This preserves the complete P0 denominator even where a square's centre lies outside the city. The [Barcelona district edition](https://opendata-ajuntament.barcelona.cat/data/api/3/action/package_show?id=808daafa-d9ce-48c0-925a-fa5afdb1ed41), accessed 2026-12-18 and pinned in the [plan](../examples/research/barcelona-2024-2025.json), is fixed for both years. Its historical validity remains unverified.

An observation within 500 m of a centre can support several cells and cross district boundaries. Use the same-cell, same-hour intersection of the P0 quality masks. Keep empty hours, the repeated autumn hour and hours without an archive. All percentages use the full number of district cells multiplied by elapsed hours. Weight totals by the denominator when pooling districts. The complete historical Bicing roster remains unknown.

| File under `districts/` | Interpretation |
|---|---|
| `profiles.csv` | One row per district per local month, calendar year represented in the input, and `all`. Reporting, fresh and usable counts reflect the [P0 measurement rules](research.md#measurement-rules). Each count ending in `_cell_hours` includes each qualifying square once per hour. `empty_cell_hours` requires both channels to lack reports. `both_usable_pct` is the share of all cell-hours with both features. |
| `hourly.csv` | One row per `hour_id,district_code` including hours with no data. `both_usable_cells` requires both channels in the same square. In the profiles, `both_usable_hours` counts hours with any such square. |
| `grid.csv` | Private `area_id` to district assignment, number of intersecting districts, winning overlap in m² and hours of joint usability. No coordinates or station IDs. |
| `gaps.csv` | Contiguous half-open UTC intervals for no local noise reports, no local Bicing reports or no square with both features. Runs can cross months. The profile's longest joint gap is clipped to that profile period. |
| `receipt.json` | Dataset and boundary hashes, attribution policy and CSV hashes. |

The command verifies all P0 files and the boundary hash. It rechecks the private mapping, UTC clock and panel while reading them. The sum of district counts must match each month's original totals for all cell-hours, both reporting, both usable and neither reporting.

## Reference audit

Checked 2026-12-23. Of 1,875 cells, 236 intersect several districts, none touch the city only at a boundary and 1,207 never have both usable features in the same hour. All 32,895,000 cell-hours reconcile, including 9,262,656 with both features. The longest interval without a cell supporting both features spans 972 hours in every district, from 2025-10-29 21:00 UTC until 2025-12-09 09:00 UTC. Missing files and unusable observations both contribute.

| District | Cells | Both usable cell-hours | Share |
|---|---:|---:|---:|
| Ciutat Vella | 92 | 1,023,607 | 63.42% |
| Eixample | 117 | 1,851,289 | 90.19% |
| Sants-Montjuïc | 459 | 1,112,942 | 13.82% |
| Les Corts | 109 | 318,232 | 16.64% |
| Sarrià-Sant Gervasi | 375 | 660,555 | 10.04% |
| Gràcia | 67 | 710,396 | 60.44% |
| Horta-Guinardó | 208 | 693,456 | 19.00% |
| Nou Barris | 145 | 296,753 | 11.67% |
| Sant Andreu | 118 | 716,904 | 34.63% |
| Sant Martí | 185 | 1,878,522 | 57.88% |

Independent polygon clipping agreed on all cell owners. Separate checks reconciled all 175,440 district-hours and the 449 continuous gap intervals against the hourly counts.

## Secondary events during primary gaps

Bike-share data by CityBikes contributors and available from [data.citybik.es](https://data.citybik.es/), accessed 2026-12-23. See the [archive audit and limitations](research-bicing.md) for the station-hour filters. The separate `secondary/hourly.csv` covers the 1,073 citywide hours in which the primary archive has no Bicing reports. It contains exactly ten rows per hour.

- Each accepted station and its change events count once per district with a cell centre within 500 m. The projected coordinates use the P0 formula. A station can support multiple districts, so summing `events` or `stations` across districts can overcount. `cells_with_events` counts each supported cell once.
- `cells_with_usable_noise` retains P0 noise support throughout the gap. `cells_with_events_and_usable_noise` intersects the actual cell sets in the same hour. This does not imply the devices are within 500 m of each other.
- `no_secondary_archive` and `no_secondary_events` leave event counts blank. A district with no local events while other districts have events receives `no_local_secondary_events` and zero supported cells. None of these conditions identifies stock levels or journeys.
- Across the 2,011,875 gap cell-hours, 1,038,356 have nearby change events and 649,110 have usable noise. The intersection contains **592,893 cell-hours (29.47%)** across 1,006 elapsed hours. The remaining 67 hours lack a secondary archive. These change events cannot supply the primary Bicing feature. The original panel remains unchanged.

A brute-force distance calculation checked all 553 distinct secondary locations against every centre. An independent join of P0 sensors and site links recovered the same noise and intersection counts.

## Offline reproduction

Use a private working directory and retain the expected checksums independently. These commands assume the private P0 and P1 packages have already passed their SHA-256 checks. The secondary script uses the Python standard library and the local Bicing audit module. It requires the original P0 folder layout and a verified secondary station export.

```sh
set -eo pipefail
base=.local/research-2024-2025
p=.local/research-p1-2024-2025
id=$(jq -er .dataset_sha256 "$base/query.json")
work=$(mktemp -d)
go build -o "$work/civic-districts" ./cmd/civic-districts
"$work/civic-districts" -store "$base/store" -dataset-sha256 "$id" \
  -boundary "$base/raw/BarcelonaCiutat_Districtes.json" -out "$work/districts" |
  cmp - "$p/districts/receipt.json"
python3 -B scripts/research_secondary_areas.py --store "$base/store" \
  --dataset-sha256 "$id" --districts "$work/districts" \
  --districts-sha256 "$(shasum -a 256 "$p/districts/receipt.json" | cut -d' ' -f1)" \
  --bicing "$p/bicing" --bicing-sha256 "$(shasum -a 256 "$p/bicing/summary.json" | cut -d' ' -f1)" \
  --out "$work/secondary" | cmp - "$p/secondary/summary.json"
diff -qr "$p/districts" "$work/districts"
diff -qr "$p/secondary" "$work/secondary"
CIVIC_RESEARCH_RAW="$PWD/$base/raw" CIVIC_RESEARCH_STORE="$PWD/$base/store" \
  CIVIC_RESEARCH_ID="$id" go test -count=1 ./cmd/civic-districts
python3 -B -m unittest scripts.test_research_secondary_areas
```
