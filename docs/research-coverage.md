# Barcelona coverage audit, 2024–2025

Checked 2026-12-23 with Civic Data MCP 0.23.0. [Methods, inputs and commands](research.md) include thresholds, source URLs and access dates. The [monthly plan](../examples/research/barcelona-2024-2025.json) retains all 24 months even when no bicycle publication is listed. The reference export contains 173,536,813 numeric noise rows and 102,235,407 keyed Bicing status rows before feature filtering.

## Two different coverage questions

**Across the network**, at least one device in each channel reported somewhere in the city during 16,471 of 17,544 hours. Both had at least one usable measurement in 16,423 hours. **Near the same point**, 9,262,656 of 32,895,000 cell-hours (28.16%) had a usable feature from both channels within 500 m. In 14,421,936 cell-hours neither channel reported nearby. Boundary cells, overlapping circles and empty periods all count. These fractions describe the chosen grid and time range. They cannot establish event detection, population coverage, station trips or causality.

| Period | Elapsed hours | Noise reports | Bicing reports | Both usable anywhere | Both usable locally / all cell-hours |
|---|---:|---:|---:|---:|---:|
| 2024 | 8,784 | 8,784 | 8,717 | 8,699 | 4,730,211 / 16,470,000 |
| 2025 | 8,760 | 8,760 | 7,754 | 7,724 | 4,532,445 / 16,425,000 |

The published [status](https://opendata-ajuntament.barcelona.cat/data/api/3/action/package_show?id=6aa3416d-ce1a-494d-861b-7bd07f069600) and [station](https://opendata-ajuntament.barcelona.cat/data/api/3/action/package_show?id=bd2462df-6e1e-4e37-8205-a4b8e7313b84) catalogues each listed 23 monthly files on 2026-12-23. Both lacked November 2025. All 24 [noise archives](https://opendata-ajuntament.barcelona.cat/data/api/3/action/package_show?id=919d1ce6-6d42-4feb-b2db-3a68ff065b7c) were present. Every listed sensor archive was parsed. Eleven station metadata layouts and two status layouts were observed. The Bicing hours in the following table use raw report presence.

| Month with a Bicing gap | Reporting / expected hours | Missing hours |
|---|---:|---:|
| 2024-01 | 719 / 744 | 25 |
| 2024-03 | 742 / 743 | 1 |
| 2024-08 | 727 / 744 | 17 |
| 2024-10 | 721 / 745 | 24 |
| 2025-05 | 741 / 744 | 3 |
| 2025-10 | 694 / 745 | 51 |
| 2025-11 | No pair listed / 720 | 720 |
| 2025-12 | 512 / 744 | 232 |

The first Bicing hour available in December 2025 starts on 9 December at 08:00 UTC. A second gap runs from 10 December 10:00 to 11 December 17:00 UTC. The verified export provides all exact UTC gap intervals. A file gap does not demonstrate a service outage. The historical Bicing roster denominator is unknown. A method requiring a verified denominator must treat that condition explicitly.

## Independent weather checks

The [XEMA observations](https://analisi.transparenciacatalunya.cat/d/nzvn-apee) were replayed for all 24 months. April 2025 was accessed on 2026-12-18 and the other 23 months on 2026-12-23. All queries returned fewer than 10,000 rows. The [quality rules](spatial.md) require two numeric V-flagged half-hours per variable and station. For D5, X4 and X8 together:

- Both temperature and precipitation were complete across all three stations in 54 hours in 2024 and 3,950 hours in 2025.
- Precipitation alone was complete in 4,013 hours. At least one station measured positive rain in 296, all three reported zero in 3,717 and 13,531 hours remain unknown. Missing flags dominate the losses.
- Exactly 3,018 hours had complete three-station weather and some reporting from both sensor networks citywide. This condition makes no assertion about local support or historical baselines. Do not select the primary panel by weather availability.

Reproduce the hourly weather side table using Python 3.9+ with Europe/Madrid zone information, the CLI and the local [research workflow](research.md) variables. The script re-imports each archived response into a new temporary store, checks the CLI counts against an independent reconstruction and joins by elapsed instant. `hour_id` links to the panel. The wet flag is empty for unknown precipitation.

```sh
python3 scripts/research_xema.py "$base/xema" --civic bin/civic \
  --store "$store" --dataset-sha256 "$id" --hourly-out "$base/new-hourly.csv" |
  cmp - "$base/xema/summary.json"
cmp "$base/new-hourly.csv" "$base/xema/hourly.csv"
```

The [Dispensari catalogue](https://opendata.portdebarcelona.cat/es/dataset/estacio-meteorolgica-dispensari-bosch-i-alsina) checked on 2026-12-23 listed no annual 2024 file. The 2025 file, originally accessed on 2026-12-18, starts in February. Its commissioning timestamps break the ten-minute cadence in February. The strict reader rejects that month. March–December had 7,342 of 7,344 complete hours under the [interval-end convention](port-weather.md). The two incomplete hours start at 04:00 CEST on 26 August and 23:00 CET on 31 December. The port source lacks publisher validation flags. Its availability is reported separately.

```sh
bin/civic-weather-audit -store "$base/port-store" -from 2024 -through 2025 \
  1e6bb6599d768189debad83c17430dae13eec3b97f596d7b5556ce800a9331ee |
  jq . | cmp - "$base/weather/coverage.json"
```

## Reproduction checks

- The grid contains 1,875 intersecting squares. Independent segment clipping and point containment found the same sorted coordinates. The two April samples match the independent raw counts. The April 2025 noise calculation retained 7,433,954 uncontested minutes, quarantined 137 conflicting minutes and produced 123,670 usable installation-hours. Fresh Bicing reports occupied 367,430 station-hours. After the additional location, capacity, continuity and two-clock span checks, 362,503 station-hours yielded a change measure.
- A clean build with an empty Go build cache, the existing Go module cache and no module downloads matched both installed application binaries. A clean rebuild from all raw inputs with the original private key and three workers matched the four-worker dataset and index SHA-256 values. The repeat process had no network or access to the prior stores. Independent scans of all monthly panel CSVs reconciled all 32,895,000 rows, the empty rows and the overlap counts.
- CLI and real MCP stdio responses agreed under network denial. The two interfaces expose coverage, sample rows and site links. The operator controls preparation and file paths. The research dataset is a directory with its own verification path. The smaller [query replay bundles](replay.md) cover individual join operations.

Run the optional reference tests from a checkout containing the private files.

```sh
export CIVIC_RESEARCH_RAW="$PWD/$base/raw" CIVIC_RESEARCH_STORE="$PWD/$store"
export CIVIC_RESEARCH_ID="$id" CIVIC_BIN="$PWD/bin"
go test -count=1 ./internal/research ./integration -run 'Research|Grid'
```
