# Barcelona Research Edition

The default research workflow measures hourly noise and bicycle availability across Barcelona. It has no event calendar, labels, score, model, prediction or network dependency. It produces a private, verifiable export for a trusted researcher. A separate experiment must establish its own train/test isolation and assess whether each feature is appropriate.

See [Research Edition P1](research-p1.md) for district quality, separate supplementary sources and an [isolated reader](research-window.md). The panel and the mapping remain private.

## Reproduce the reference export

From a built [checkout](../README.md), use Go 1.25 or newer, jq, and bsdtar with 7z support. For byte-exact replay retain the original binaries or use the pinned toolchain from the run record. Go 1.27.5 on darwin/arm64 was used for the December 2026 audit. The original source files and random key are private inputs. The project does not ship them.

For the local audit, run the following from the project directory. The private root contains the key and the re-identification tables. Limit access to the trusted operator.

```sh
base=.local/research-2024-2025
store=$base/store
plan=examples/research/barcelona-2024-2025.json
id=$(jq -er .dataset_sha256 "$base/query.json")
bin/civic -store "$store" get_research_coverage < "$base/query.json" |
  jq '{dataset_sha256,cells,hours,cell_hours,months:[.months[] |
      {month,hours,both_reporting_hours,both_usable_hours,both_usable_cell_hours,missing}]}'
jq -n --arg id "$id" '{dataset_sha256:$id,month:"2025-04",table:"panel",limit:2}' |
  bin/civic -store "$store" read_research_panel
```

A single command rebuilds everything from the original archives in a **new** store, checks the expected SHA-256, verifies all output files and compares the two JSON responses. Choose a new destination on every run. When moving the dataset, keep the expected digest independently.

```sh
scripts/research_replay.sh bin/civic "$base/raw" "$plan" "$base/opaque.key" \
  "$base/rebuilt" "$id" 3
```

For a fresh dataset use an operator-controlled private directory, the [pinned two-year plan](../examples/research/barcelona-2024-2025.json) or [April example](../examples/research/april-2025.json), and original files with the exact listed names and digests. Every plan entry includes source URL, catalogue, access date, bytes and SHA-256. A changed publication requires a new plan. Supply 32 random bytes from a secure random generator in a private key file. Reuse that key only for deliberate linkage or reproduction. Never publish it. A different key deliberately changes the export ID.

```sh
umask 077
work=$(mktemp -d)
head -c 32 /dev/urandom > "$work/opaque.key"
bin/civic -store "$work/store" prepare_research -inputs "$base/raw" \
  -manifest examples/research/april-2025.json -key "$work/opaque.key" \
  -workers 1 > "$work/receipt.json"
jq '{dataset_sha256}' "$work/receipt.json" > "$work/query.json"
bin/civic -store "$work/store" get_research_coverage < "$work/query.json" |
  cmp - "$work/receipt.json"
```

The CLI accepts 1–24 consecutive months and 1–4 concurrent workers, default one. Memory rises with workers. Each declared input is mandatory. A declared missing publication needs a null entry and a reason under `missing`. Bicing requires both inputs or both reasons. A failed parse or digest check cannot silently become an absent month. Input files are capped at 128 MiB each. The two-year reference uses approximately 1.8 GiB of original sensor archives, 230 MiB of compressed indexes and 1 GiB of tables. Keep enough space for a second copy when testing.

To rerun only the grid calculation, `index_research -inputs DIR -manifest FILE` creates a verified month index. Supply its `index_id` via `prepare_research -inputs DIR -index ID -key KEY`. This path verifies the stored index, monthly streams and original boundary file. Use the complete rebuild above to reverify every source.

## Working with the files

Copy the entire `research/<dataset_sha256>` directory under another private store and run `get_research_coverage` with the externally retained digest. This verifies `coverage.json`, `inputs.json` and all monthly tables. The directory is self-contained for reading. A rebuild also requires the original inputs and key. For portable evidence of other joins, see [verified query archives](replay.md).

The two read-only MCP tools take the same arguments as the CLI. `read_research_panel` accepts a month, `table`, zero-based `offset` and `limit` (1–20). It hashes the selected compressed file before returning the requested rows. Use this for spot checks. For large scans read the verified CSV streams directly. Restarting a gzip decoder for each page is expensive.

Each month has four gzip CSVs prefixed by the zero-based order of its plan entry. The headers are the field contract. Blank numeric fields mean unknown. Flags are pipe-separated. Do not equate missing stock with zero bikes or station changes with journeys.

| Table | Grain and keys | Meaning |
|---|---|---|
| `panel` | One `area_id` × `hour_id`, including empty windows | Counts of reporting, fresh and usable IDs, known active IDs, eligible denominator or reason, medians and exclusion flags. |
| `sensors` | `hour_id` × channel × `sensor_id` | Individual feature, unit, capacity, sample span, reporting count, freshness and flags. Used for per-sensor analyses. |
| `links` | `site_id` × `area_id` | Inclusive 500 m membership and distance. Site tokens are month-specific so concatenated months cannot multiply a join. Sensor and area tokens remain stable with the same key. |
| `private` | Token mapping for one month | Coordinates, clock mapping and source IDs. This table is available only in the operator's export. The panel reader refuses this table. |

Join a sensor to its location by `site_id` and to the panel by `area_id, hour_id`. Start from the panel and **left join** to preserve empty cells. Do not pool repeated sensor observations across overlapping areas as independent observations. A missing site has no spatial links. Spatial and channel totals can differ because of missing geometry and coverage outside the grid. A single cell can contain both usable and rejected observations. Its flags describe all contributors.

The `coverage.json` hash is the dataset ID. It binds the engine version, grid policy, monthly statistics and table hashes. The `inputs.json` hash is the index ID and binds the plan and all intermediate stream hashes. The order of files, keys and rows is deterministic. A verified digest establishes byte identity, not publisher authentication or the validity of a research hypothesis.

### Measurement rules

- Grid cells are 250 m squares anchored at projected origin (0,0) in ETRS89 / UTM 31N. Include every square intersecting any of the ten district polygons, including touching boundaries. The published `geometria_etrs89` vertices already use projected metres. Project sensor points with a fourth-order Krüger series on GRS80 without a datum shift. Membership uses an unrounded 500 m radius from each centre. The [district edition](https://opendata-ajuntament.barcelona.cat/data/api/3/action/package_show?id=808daafa-d9ce-48c0-925a-fa5afdb1ed41), obtained 2026-12-18, is a fixed development geography. Historical validity across both years remains unverified.
- Use elapsed UTC instants between successive Europe/Madrid month boundaries. The panel includes a zero-based hour ordinal, ISO weekday, local hour and `fold=1` on the second occurrence of a repeated hour. No synthetic hour is added in March. Gaps are half-open UTC intervals.
- [Noise](https://opendata-ajuntament.barcelona.cat/data/api/3/action/package_show?id=919d1ce6-6d42-4feb-b2db-3a68ff065b7c) uses paired timestamps and finite, numeric one-minute LAeq values. Equal duplicates count once for the median. Conflicting values quarantine the entire minute. Fresh counts mean distinct uncontested minutes. Require 45 or more and a known active location from the [equipment register](https://opendata-ajuntament.barcelona.cat/data/api/3/action/package_show?id=cbecfbef-c925-4838-94ff-0c88e7a7b5f5). Installation and removal dates have uncertain hours. Their exclusion is explicit. The research median differs from the energy-based LAeq in `query_spatial`.
- [Bicing status](https://opendata-ajuntament.barcelona.cat/data/api/3/action/package_show?id=6aa3416d-ce1a-494d-861b-7bd07f069600) uses `last_updated` for hour assignment. Fresh status requires IN_SERVICE and report age 0–900 seconds. Join [station information](https://opendata-ajuntament.barcelona.cat/data/api/3/action/package_show?id=bd2462df-6e1e-4e37-8205-a4b8e7313b84) as of each update, at most 900 seconds old. Require stable location and positive capacity, stock within capacity, and at least 30 minutes between both the update times and the underlying device reports. An intervening outage, conflict or gap over 900 seconds between usable updates invalidates the interval. Use the absolute first-to-last change in available bikes divided by capacity. `span_seconds` describes update time. A valid zero is retained.
- `known_active` counts eligible, located devices under the channel rule. Metadata without status leaves Bicing activity unknown. A service report cannot prove a complete historical roster. `bicing_eligible` remains blank, with `incomplete_bicing_roster` or `missing_bicing_pair`. Avoid computing an active-roster reporting share from these partial counts. A missing publication yields zero available observations and unknown values.
- Panel medians are descriptive spatial summaries. No history score, comparison labels, event identification or causal estimate is computed. Opaque keys alone cannot guarantee blindness. Neither this operator store nor its ordinary MCP service should be exposed to a blinded agent.

Monthly catalogues checked on 2026-12-23. The two April samples, district file and register use earlier pinned editions from 2026-12-18. See the [coverage audit](research-coverage.md) for actual counts, weather limitations and tests.

## Generate a local report

```sh
python3 scripts/research_report.py "$store" "$id" "$base/new-report"
```

The script verifies the store, then writes a standalone HTML table with interactive filters, a monthly CSV and an exact copy of the coverage manifest. It requires a new destination and uses no remote assets.
