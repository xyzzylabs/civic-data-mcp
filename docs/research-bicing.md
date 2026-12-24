# Barcelona Bicing gap audit

Bike-share data by CityBikes contributors and available from https://data.citybik.es.

The municipal panel remains unchanged. This optional, private layer retains **change events** during hours with no keyed municipal status rows anywhere in the city. It is suitable for examining observed bike counts at event times and checking coverage. Stations without changes can disappear from this sample. Its cross-sectional average would overweight changing stations.

## Findings

The [status catalogue](https://opendata-ajuntament.barcelona.cat/data/api/3/action/package_show?id=6aa3416d-ce1a-494d-861b-7bd07f069600) and [station catalogue](https://opendata-ajuntament.barcelona.cat/data/api/3/action/package_show?id=bd2462df-6e1e-4e37-8205-a4b8e7313b84) omit November 2025 in the 2026-12-23 snapshot. The Spanish [status listing](https://datos.gob.es/en/catalogo/l01080193-estado-de-las-estaciones-del-nuevo-bicing-de-la-ciudad-de-barcelona1) points back to these municipal resources. Re-reading all 23 status archives reproduced the [P0 gaps](research-coverage.md). None of the 35,382 keyed rows outside their publication month fell into a missing hour.

The [CityBikes 2024 index](https://data.citybik.es/dumps/by-network/2024/) begins with November for Bicing. The [2025 index](https://data.citybik.es/dumps/by-network/2025/) lists every affected month. Four Parquet files cover May and October through December 2025 UTC. The pinned manifest includes original URLs, sizes, access dates and SHA-256 values. These sources and the documentation below were checked on 2026-12-23.

| Europe/Madrid period | Primary gaps, hours | Hours with secondary events | Retained station-hours |
|---|---:|---:|---:|
| January, March, August and October 2024 | 67 | 0 | 0 |
| May 2025 | 3 | 3 | 928 |
| October 2025 | 51 | 51 | 24,491 |
| November 2025 | 720 | 720 | 342,006 |
| December 2025 | 232 | 232 | 107,745 |
| Total | 1,073 | 1,006 | 475,170 |

The additional 3,165,856 events cover 549 station IDs. Per covered hour, between 152 and 540 stations contributed, with a median of 512. The 338,712 station-hours spanning at least 30 minutes describe endpoint separation only. The series lacks a device report clock, historical capacity and regular polls. Even a long event span cannot establish continuity, freshness or the [primary change measure](research.md). No primary feature was restored. The 67 unresolved hours remain unknown.

## Checks and semantics

The [CityBikes archive](https://data.citybik.es/) records changes. Its Parquet timestamps have no timezone annotation. We use UTC following the [publisher's time convention](https://docs.citybik.es/api/gbfs) and check it empirically. Each UTC hour is matched to the private P0 clock table. For example, 2025-11-01 00:00 in Barcelona uses the October file at 23:00 UTC. Both occurrences of the October repeated hour are distinct.

The script compares station ID and whole UTC minute across the overlapping files. It keeps online CityBikes rows, municipal in-service reports aged 0–900 seconds and nonnegative bike counts. Each source must give an unambiguous bike count for that station-minute. The same check is repeated with CityBikes times shifted by ±60 and ±120 minutes. UTC must beat all four offsets. Files also contain observations outside gap hours for this diagnostic. There is no paired November control.

| File month | Equal stock / paired minutes | Agreement | Shifted range |
|---|---:|---:|---:|
| May 2025 | 407,831 / 440,967 | 92.49% | 11.85–16.56% |
| October 2025 | 356,225 / 465,418 | 76.54% | 11.36–15.88% |
| December 2025 | 223,206 / 279,211 | 79.94% | 11.99–17.83% |

The overlap supports clock alignment. Stock can change within a minute and sampling differs. This check cannot prove the accuracy of unmatched hours.

- `hourly.csv` contains one row per primary gap hour, keyed by `hour_id`. The reason distinguishes missing archives, missing qualifying events and observed changes. Counts are blank without observations. Join by `hour_id` only after checking both dataset IDs.
- `stations.csv.gz` contains one row per retained station and gap hour. The script checks network, UID, coordinates, UTC month, whole-second precision, nonnegative bike count and online type totals. It drops a station-hour if the station was offline, changed location or repeated a timestamp. This excluded 995 station-hours. First and last stocks are observed endpoints. One event yields zero span. There is no forward fill, roster inference, capacity reconstruction or trip inference.
- `summary.json` includes the checks above, spillovers by UTC hour and output SHA-256 values. Keep all files with the operator. They include actual dates, locations and station IDs.

## Replay

From the checkout, verify the pinned tables, primary status files, private hour maps, source indices and Parquet files with standard Python 3.9+ and Europe/Madrid zone information.

```sh
base=.local/research-2024-2025
p=.local/research-p1-2024-2025
id=cbd3c7721b8b472e87cbf0d65c075846f047bf36a1e950bfc0198c705a776eb2
pin=e64347308cf748ef1bfa036b56f635a8550cd95150d6f3cde462c370ec16319c
result=7dcb0c855582515cf4d13fc84c1fc44585c79182e563d6daa80f3625db186ce0
python3 -B scripts/research_bicing.py "$base" "$p/bicing" \
  --dataset-sha256 "$id" --manifest-sha256 "$pin" \
  --verify "$p/bicing" --summary-sha256 "$result"
```

A full offline rebuild requires `bsdtar` with 7z support and the Python `duckdb` package. The reference environment used Python 3.14 and DuckDB 2.0.1. Use a fresh destination and allow space for one expanded municipal file at a time. Preserve the reference environment for byte-level comparison of gzip files.

```sh
python3 -B scripts/test_research_bicing.py
work=$(mktemp -d)
python3 -B scripts/research_bicing.py "$base" "$p/bicing" \
  --dataset-sha256 "$id" --manifest-sha256 "$pin" --out "$work/audit"
cmp "$work/audit/summary.json" "$p/bicing/summary.json"
```

See the publisher's [attribution and ODbL notice](https://data.citybik.es/#terms) before reuse. The requested paper citation is “CityBikes contributors. (2026) Bike-share data retrieved from https://data.citybik.es.”
