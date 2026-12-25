# Large joins, Parquet and catalog verification

In 0.31.0, use [two-sided streaming](disk-joins.md) for large right inputs and [catalog expansion](catalog-expansion.md) to recheck the matched two-axis suggestions.

Version 0.30.0 keeps file paths and writes in the operator CLI. The CLI and MCP stdio server share the read tools. Run the examples from the checkout with jq, a trusted local store and a new private work directory.

```sh
set -eo pipefail
umask 077
civic=bin/0.30.0/civic
work=$(mktemp -d)
```

## Read and write Parquet

Use [import_table](bulk-joins.md#full-tables-partitions-and-equality-joins) with `format:"parquet"`, the SHA-256 of the entire file and an optional `columns` projection. Verify the publisher URL and access date in the pin. Reads verify the full file even when decoding selected columns. One side can be CSV and the other Parquet. Within each partitioned input, keep the same format, dataset ID, access date, projection and visible schema, including Parquet types.

For an existing pinned CSV, set `store` and `csv_id` to its store and table ID. Export writes the visible text fields to a new Snappy-compressed Parquet file. It preserves empty fields and leading zeros, reopens the file and verifies the row count and a digest over names and values. The writer may reorder columns by name. Keep the receipt with the derived pin. Its URL and date describe the original CSV.

```sh
jq -n --arg id "$csv_id" '{table_id:$id}' |
  "$civic" -store "$store" export_parquet -out "$work/rows.parquet" > "$work/conversion.json"
jq '.derived_pin' "$work/conversion.json" |
  "$civic" -store "$store" import_table -archive "$work/rows.parquet" > "$work/table.json"
jq '{table_id}' "$work/table.json" | "$civic" -store "$store" aggregate_table
```

- Flat required or optional scalars normalize to text. Supported inputs include UTF-8 strings, booleans, integers, finite floats, supported DECIMAL encodings up to precision 38 and scale 18, DATE and TIMESTAMP. UTC timestamps retain the offset as `Z`. Local timestamps retain their wall clock. Nested, repeated, encrypted and external columns are unsupported.
- Null remains missing. A null grouping key increments `null_group_rows` and contributes to no group. An empty string remains a possible text group. A missing measurement contributes to its missing count. Zero is a value. Review publisher codes before interpreting counts.
- [Streaming limits](table-analytics.md#limits) apply to the unprojected row and field counts. A Parquet file can contain 1–512 fields, up to 5 million rows and 512 MiB of file bytes. Additional limits include 8 MiB of footer, 16 MiB per page, 256 MiB uncompressed per row group and 2 GiB of declared uncompressed data per file. An unsupported layout or a failed digest stops the operation.

## Stream the left table

For large joins, put the large CSV or flat Parquet input on the left. Supply its field names explicitly. The right side fits the [materialized limits](bulk-joins.md#capacity-and-output). The engine groups right keys by time, municipality and equality and builds a spatial index where needed. Every left row is tested against its candidates. All selected conditions must hold. Pagination repeats the scan.

For example, set `left_id` and `right_id` to two pinned tables with the indicated fields. The left has monthly profile keys and the right has an annual point inventory. Check the observed multiplicity before using a preview.

```sh
jq -n --arg a "$left_id" --arg b "$right_id" '{
  stream_left:true, pair_radius_m:25, grain:"year", limit:2,
  left:{table_id:$a,space_fields:["lat","lon"],time_fields:["year","month"]},
  right:{table_id:$b,space_fields:["lat","lon"],time_fields:["year"]}
}' > "$work/request.json"
"$civic" -store "$store" check_compatibility < "$work/request.json" > "$work/check.json"
jq '{status,cardinality,total_pairs,partial,left,right}' "$work/check.json"
jq -e 'select(.status=="matched") | .join' "$work/check.json" |
  "$civic" -store "$store" join_portals
```

- Use `mode:"exact"` or omit mode with `stream_left`. Add `match_fields:["site_id"]` on both inputs to require equal IDs. For pure equality omit `stream_left`. For polygons put points on the left and boundaries on the right. Self joins with `unique_pairs` use the materialized path.
- Specify `grain` and `time_fields` for time. Supported left labels include calendar parts, ISO timestamps and compact YYYYMMDDhhmmss clocks. Supply `source_timezone` for a floating subdaily clock. Repeated and nonexistent local times without offsets are excluded. Finer precision than the input supports can produce `insufficient_precision`. Verify timestamp meaning and timezone with the publisher.
- The streamed side allows 16 partitions, 10 million rows, 100 million source cells and 2 GiB of input bytes. Candidate tests stop at 20 million and distinct point pairs at one million. A capacity error withholds the result. See [export_join](bulk-joins.md#capacity-and-output) for file output limits.

## Verify a whole catalog

Set `catalog_store` and `catalog_id` from a saved [catalog scan](portal-catalog.md) or [combined directory](portal-directory.md). Choose an explicit radius for point pairs. This example uses 1 km. Polygon comparisons use intersection. Calendar comparisons use the finest common supported grain and the default Europe/Madrid bucket zone.

```sh
jq -n --arg id "$catalog_id" '{catalog_id:$id,pair_radius_m:1000}' |
  "$civic" -store "$catalog_store" verify_catalog -out "$work/store" > "$work/matrix.json"
jq '{matrix_id,mode:"space_time",limit:1}' "$work/matrix.json" |
  "$civic" -store "$work/store" read_catalog_matrix > "$work/page.json"
jq '{total,checks}' "$work/page.json"
jq -e '.checks[0].join | select(.!=null) | . + {mode:"exact"}' "$work/page.json" |
  "$civic" -store "$catalog_store" check_compatibility
```

The operator command replays each saved sample or empty page, checks the profile and enumerates every automatically suggested mode for each distinct dataset pair. It compares a deterministic subset with ordinary compatibility calls. It checks totals against the structural catalog before installing the matrix. It uses no network. Missing or changed required captures fail the sweep. Limits are 20,000 catalog entries, 200,000 active rows, four million profiled cells across active pages and five million mode checks.

The matrix ID is the digest of the stored receipt. It binds a source index and compressed checks under `catalog-matrices/<matrix_id>/`. The output store can be separate from the source store. Keep both for replay. Use a fresh destination for repeated verification.

`read_catalog_matrix` is available in every profile. Its default status is `matched`. Use `status:"all"` for all outcomes, `capture_id` for one partner on either side, or `complete_only:true` for measured checks with two complete query pages. The page limit is 20. Follow `next_offset` with the same filters. Filtered totals count mode checks. The summary counts each distinct pair once if any mode qualifies.

- Only `matched`, `no_overlap` and `no_eligible_rows` carry measured counts. A review requirement or inadequate precision leaves counts absent. Inspect `partial`, `shared_source`, exclusions and cardinality before using a result. Identical source bytes can include shared metadata.
- A match is evidence for the selected predicates on the saved rows. Completeness refers to each query. Full publisher coverage, common semantics and independence require separate checks. Metadata-only entries, blocked sources and local editions outside the portal capture system retain their status. No missing row is filled in.

## Offline validation

The following two overlapping inventories were replayed with the 1 km setting. Each row describes a separate run.

| Saved directory | Entries | Verified pages | Candidate pairs | Measured pairs | Pairs with a match |
|---|---:|---:|---:|---:|---:|
| Original | 2,672 | 2,608 | 576,631 | 568,257 | 53,243 |
| Combined | 3,977 | 3,721 | 1,068,296 | 1,055,753 | 92,175 |

The combined run checked 1,084,241 mode suggestions. Of 2,415 spatial and temporal candidates, 1,770 were measurable and 40 had matches. All 40 involved incomplete pages. For municipality and time, 605 of 5,151 measured pairs matched. The remaining unmeasured checks need review. The [directory](portal-directory.md) records source scope and collection details.

The [2024 Barcelona gauge files](../examples/gauges/inputs.json) supplied 50,280 month and day-class keys across 838 site IDs. A year and 25 m test produced 79,440 row pairs. Adding equal IDs produced 50,280. Coordinates came from the inventory. These checks cover keys, including cells without a measurement. The annual inventory cannot establish a monthly match.

A second check used [TRAMS and ITINERARIS](barcelona-traffic.md#may-through-december-2024), accessed 2026-12-24. CSV and Parquet state groups agreed across 4,402,300 TRAMS rows from May and October. Joining to distinct ITINERARIS reporting hours matched 741 hours in May and 738 in October. This is a clock test only. It assumes Europe/Madrid, excludes 2,660 ambiguous TRAMS labels on 27 October and uses no forecast columns. No segment-to-route relationship or independent traffic measurement is inferred.

To reproduce the two catalog and traffic checks, prepare the [eight-file scale directory](table-analytics.md#replay-the-capacity-check) and both catalog directories under `portal-catalog` and `gtfs-rt/catalog` in a common private root. Provide their original receipts, inventory and stores. The script runs the CLI and compares both representations returned by an MCP stdio client.

```sh
bash scripts/check_scaling.sh "$archive" "$scale_directory" "$catalog_root" "$work/replay"
CIVIC_GAUGE_STORE="$gauge_store" go test -count=1 ./integration -run '^TestScaleGaugeGeotimeStdio$'
```
