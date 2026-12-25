# Streaming CSV and Parquet analytics and measured compatibility

See [two-sided disk joins](disk-joins.md) and [quality checks for portal captures](join-quality.md).

The full build exposes these tools offline in the `geo`, `research` and `all` profiles. The [universal host](modules.md) includes `aggregate_table` by default. Enable `portals` for `check_compatibility`. Both transports use the same local registry and input validation. The stdio server accepts identifiers and has no import, output file or SQL parameter. Use the existing [pinned table import](bulk-joins.md#full-tables-partitions-and-equality-joins) from the CLI.

## Count or summarize

Set `store` and `id` to an operator store and a verified CSV or [Parquet](scaling.md) table ID. This example counts Barcelona addresses by district. The input pins and publisher references are in [the bulk example](bulk-joins.md#assign-addresses-to-districts).

```sh
civic=bin/civic
jq -n --arg id "$id" '{table_id:$id,group_by:["districte"],order:"rows",limit:10}' |
  "$civic" -store "$store" aggregate_table
```

- Select one `table_id` or 2–16 ordered `table_ids`. Partition inputs must have distinct bytes and the same format, dataset ID, access date, visible schema and pin projection. Check upstream that rows are disjoint. A checksum cannot detect overlapping releases with different bytes.
- `filters` compares up to eight visible columns to raw strings before grouping. Up to four `group_by` columns preserve whitespace, leading zeros and empty keys. Omit the list for one overall group. Empty selections have zero groups. `selected_rows`, `filtered_rows` and `null_group_rows` (zero if absent) sum to the full input row count.
- Use `value` only for an additive measurement with known units and missing-value codes. Each group and the whole selection receive counts of valid, missing, invalid and zero values. Zeros are included in valid. Numeric parsing trims whitespace and accepts signed decimal strings with an integer part, up to 38 digits total and 18 fractional digits. Exponents, thousands separators, decimal commas and special values count as invalid. Sum, minimum and maximum are exact decimal strings and are absent when no valid values exist. Numeric publisher sentinels must be handled separately.
- Default ordering is by key. `order:"rows"` sorts by descending row count with ties by key. Follow `next_offset` for additional pages. Each page rescans verified bytes. `groups_sha256` hashes compact Go JSON lines for every group in key order. It is independent of page size, offset and display order. `result_sha256` covers the current response with the digest field omitted. Retain the request, response and pinned source files for replay.

## Check before joining

Pass a `join_portals` request to `check_compatibility`. With two input references alone, the engine looks for shared time and geography. It uses the finest common calendar grain and chooses polygon intersection when possible. Two point inputs require a caller-supplied radius. Use `mode:"space_time"` with `pair_radius_m` to require both axes. A radius alone requests a spatial test.

```sh
# Use the table IDs from the address and street imports.
jq -n --arg a "$id" --arg b "$streets_id" \
  '{left:{table_id:$a,match_fields:["codi_carrer"]},
    right:{table_id:$b,match_fields:["codi_via"]}}' |
  "$civic" -store "$store" check_compatibility > "$work/check.json"
jq '{status,cardinality,total_pairs,left,right,shared_source}' "$work/check.json"
jq -e '.status == "matched" and .partial == false' "$work/check.json" &&
  jq '.join' "$work/check.json" | "$civic" -store "$store" join_portals |
  jq -e --slurpfile ref "$work/check.json" '.result_sha256 == $ref[0].join_result_sha256'
```

- `auto` is the default. Explicit predicates constrain the check. Modes `space`, `time`, `municipality`, `space_time`, `municipality_time` and `equality` require the specified axes. `exact` takes an existing join without inference. All requested conditions apply together. Inference respects ambiguous clocks, publisher-specific [review rules](coverage-review.md), supported precision and explicit CRS requirements.
- For large CSV or Parquet pairs use explicit `match_fields` on both sides or `mode:"shared_key"` alone. This mode scans the visible headers and verifies all bytes. It checks one same-named qualified identifier such as `idTram` or `site_id` within one dataset. An unqualified `id` is insufficient. Multiple candidates and different dataset IDs require review. Equal codes alone establish neither simultaneous events nor shared units.
- `matched`, `no_overlap` and `no_eligible_rows` are measured outcomes. Inspect eligible, excluded, matched and unmatched counts on each side. `partial` refers to incomplete query pages. Complete file input gives no assurance about publisher coverage. `needs_radius`, `needs_review`, `no_common_axis`, `partial_query` and `insufficient_precision` have no measured total. Integrity and capacity errors fail the request.
- Cardinality describes observed multiplicity of matched row offsets. `many_to_many` means both sides repeat somewhere in the result. Counting pairs as observations can double count measurements. Check `same_dataset`, `shared_source` and side cautions. A shared response digest can refer to metadata. Absence of the flag cannot establish independence.
- For several partners, use [catalog search](portal-catalog.md) with `with_capture_id` and `verify_matches:true`. The catalog total remains structural. Each returned hit has a measured check or an explicit reason for withholding a suggestion. The engine never fetches missing captures. Follow the catalog cursor to check another page.

## Limits

| Operation | Bound |
|---|---|
| CSV import | 512 MiB and 5 million rows per file, 256 KiB header, 8 MiB record, 2–512 fields |
| Streaming input per side | 16 partitions, 2 GiB, 10 million rows, 100 million source cells before projection |
| Grouping | 100,000 distinct groups, 1,024 bytes per group field and 32 MiB of distinct keys |
| Pure CSV or Parquet equality | 1 million distinct right keys and 96 MiB of key bytes, up to four fields per side |
| Preview | Up to 20 items, 512 KiB response, pair offsets up to 100 trillion on 64-bit builds |
| CLI export | 256 MiB estimated right projection index, 5 million output pairs, 2 GiB total, 8 MiB per line |

Scans check the SHA-256 before decoding and again over the bytes decoded. Large equality joins count key runs and re-read the right side for requested ordinals when the optional 8 MiB lookup index fills. Export retains a bounded right projection and streams the left to a private pending file. The index budgets are estimates and exclude runtime overhead. Budget errors never certify a partial aggregate. [Materialized readers](bulk-joins.md#capacity-and-output), including automatic geographic and calendar inference, keep their existing limits. For explicit spatial and time keys, use [stream_left](scaling.md#stream-the-left-table). See the [Parquet limits](scaling.md#read-and-write-parquet) before import.

## Replay the capacity check

With a trusted local manifest and the eight [archived TRAMS inputs](barcelona-traffic.md#may-through-december-2024), choose a fresh private destination. The script uses Bash, jq, cached Go dependencies and the local binaries. It checks source hashes, byte and row counts, groups current-state codes and compares the deepest page against an independent frequency count through CLI and MCP stdio.

```sh
bash scripts/check_scale.sh "$archive" "$new_private_directory"
```

The two inputs group May–August and September–December 2024 by segment ID alone. The raw counts include no-data codes and unresolved clock rows. No forecasts enter the projection. Use `read_traffic` for current-state and clock-aware analysis. This capacity test does not measure changes in traffic.
