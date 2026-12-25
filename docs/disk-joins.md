# Two-sided streaming joins

Version 0.31.0 adds `disk_index:true` to `join_portals`, `check_compatibility` and the CLI operator command `export_join`. Use it when both inputs are large [pinned tables](bulk-joins.md#full-tables-partitions-and-equality-joins). Each side can be CSV or [flat Parquet](scaling.md#read-and-write-parquet). Both scans verify the pinned byte digests. Inputs can be read-only. The process needs a writable temporary directory.

## Run a join

Set `store`, `left_id` and `right_id` to a local store and two imported table IDs. The example uses explicit latitude and longitude columns, timestamps and equal site IDs. Omit both `match_fields` lists to allow nearby sites with different IDs. Verify that the identifiers belong to the same system before comparing them. The example assumes both publishers documented Madrid local time for labels without offsets.

```sh
set -eo pipefail
umask 077
work=$(mktemp -d)
civic=bin/0.31.0/civic
jq -n --arg a "$left_id" --arg b "$right_id" '{
  disk_index:true, grain:"hour", pair_radius_m:25, limit:5,
  left:{table_id:$a, space_fields:["lat","lon"], time_fields:["timestamp"],
        source_timezone:"Europe/Madrid", match_fields:["site_id"], columns:["site_id"]},
  right:{table_id:$b, space_fields:["lat","lon"], time_fields:["timestamp"],
         source_timezone:"Europe/Madrid", match_fields:["site_id"], columns:["site_id"]}
}' > "$work/request.json"
"$civic" -store "$store" check_compatibility < "$work/request.json" > "$work/check.json"
jq '{status,cardinality,total_pairs,matched_buckets,left,right,execution}' "$work/check.json"
jq -e 'select(.status=="matched") | .join' "$work/check.json" |
  "$civic" -store "$store" join_portals > "$work/page.json"
jq -e --slurpfile ref "$work/check.json" \
  '.result_sha256 == $ref[0].join_result_sha256' "$work/page.json"
```

Submit the same JSON arguments over MCP. The tool accepts table IDs and fields. Only the operator controls file paths. Use `mode:"exact"` or omit mode for `check_compatibility`. All selected predicates apply together.

- Supply `table_id` or 2–16 ordered `table_ids` for each input. A partitioned side must have one format, dataset ID, access date, projection and visible schema. Check for overlaps between partitions. The two sides need distinct IDs.
- For calendar comparisons supply `grain` and both `time_fields`. Specify `source_timezone` for offset-free subdaily labels. Ambiguous and nonexistent local hours are excluded. Explicit offsets distinguish the two instants behind a repeated hour. Coarser inputs can return `insufficient_precision`.
- For point comparisons supply `pair_radius_m` and both `space_fields`. The point reader supports latitude/longitude and easting/northing in the [supported coordinate systems](portal-joins.md#read-the-profile). For polygon predicates keep [the polygon input on the materialized right](scaling.md#stream-the-left-table).
- Use `same_municipality:true` with explicit `municipality_field` values on both sides, or supply verified `territory_table_ids` for assignment by code or location. Five-digit codes match the first five digits. When both codes have six digits all six must agree. Boundary tables remain materialized.
- Supply up to four `match_fields` per side for scalar equality. Text keys retain leading zeros. Missing or blank keys exclude that row. Pure equality also works without any other axis. Omit `stream_left` and `unique_pairs` in disk mode.

## Execution and limits

The engine sorts bounded batches of right keys and source offsets, then merges them into a temporary index. A sparse directory points to disk pages containing full keys and contiguous ranges of right rows. Projection bytes are read only for preview or export. For each eligible left row the engine either counts a complete group directly or examines candidates for a spatial or municipal condition. The spatial grid covers the query cell and its eight neighbors. Final acceptance uses the same inclusive point distance as an ordinary join. The engine merges cell results by source offset, preserving left-major and then right-major order across pages.

`execution.strategy` is `disk_sorted` or `disk_sorted_grid`. `right_key_groups` includes grid cells when a radius is present. `tested_pairs` counts candidate-level tests, so a group counted directly can contribute many matches with no pair tests. `disk_runs` counts sorted batches and `disk_bytes` counts temporary file contents, including intermediate runs and right projections. Each call rebuilds its own index, including calls with a new offset. Use [export_join](bulk-joins.md#capacity-and-output) for a bounded full export in one pass.

| Resource | Bound |
|---|---|
| Input per side | 10 million rows, 100 million source cells, 2 GiB and [per-file limits](table-analytics.md#limits) |
| Temporary index per call | 4 GiB logical file bytes including up to 2 GiB of right projections, 8 MiB per projected row |
| External sort | 256 runs, approximately 16 MiB per batch, 64 MiB sparse directory estimate |
| Candidate tests | 20 million across all cells and residual code comparisons |
| Distinct matched coordinate pairs and calendar buckets | One million each |
| Preview | Up to 20 pairs and 512 KiB |
| CLI export | 5 million pairs or 2 GiB, up to 8 MiB per line |

The temporary files contain selected source data. The process uses a private directory under the operating system temporary root and removes it on success, error or cancellation. An abrupt process kill can leave files behind. Reserve space separately for concurrent joins and any export. Memory also includes parser buffers, cached pages, visited rows, distinct coordinate pairs, calendar keys and runtime overhead. A failed check or budget violation returns no partial count.

## Verification

The synthetic suite covers two 500,001-row inputs, multiple sorted runs, mixed CSV and Parquet, clock changes, municipality codes, projection, pagination, export ordering, digest mismatches and cleanup.

For optional real checks, set `CIVIC_SCALE_QA` to the [traffic CSV audit](table-analytics.md#replay-the-capacity-check), `CIVIC_MATRIX_QA` to the [derived Parquet audit](scaling.md#offline-validation) and `CIVIC_GAUGE_STORE` to the [2024 Barcelona gauge store](barcelona-gauges.md).

```sh
go test -count=1 -run '^TestDisk' ./internal/portaljoin
CIVIC_BIN="$PWD/bin/0.31.0" go test -count=1 -v -timeout 5m -run '^TestScaleDisk' ./integration
```

The [TRAMS](barcelona-traffic.md#may-through-december-2024) capacity check matches May and October 2024 by year, segment and raw current-state code. It includes no-data codes and excludes ambiguous hours under the Europe/Madrid assumption. A separate count of raw CSV keys reproduced the 4,629,413,647 logical pairs and the final page. The months do not overlap. These counts describe join multiplicity only.

The [gauge key check](../examples/gauges/inputs.json) partitions 50,280 keys by day class and uses the inventory coordinates for both partitions. Matching by month and a 25 m radius yielded 63,552 pairs across 1,263 distinct coordinate pairs. This measures key agreement within a common source. It includes profile keys with no published measurement.
