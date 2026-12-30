# Join captured portal rows

For saved CKAN DataStore pages, set `include_field_profile` to true for a [summary of nontechnical fields](barcelona-availability.md#check-nontechnical-fields). To join reviewed XY columns to a GeoPackage layer, use [`join_geopackages`](resources.md#read-and-join-geopackage-samples).

Use `profile_portal` to check real fields and values, then `join_portals` to find matching rows in two public queries. The same offline CLI and MCP tools accept pages from any of the [supported portals](portals.md). A new dataset can use the tools as soon as its adapter returns suitable fields. [Large files and polygon boundaries](bulk-joins.md) use the same tools with `table_id` or ordered `table_ids` instead of `capture_ids`. Catalogue entries alone have no rows. Reviewed analytical snapshots use [`join_sources`](joins.md).

[Expanded samples](expanded-coverage.md) use `sample_id`. Call `plan_portal_join` for observed coverage or an executable time window with municipal containment. The optional `territory_table_ids` and `territory_code` filter also works on spatial joins of ordinary pages and whole files.

For [Idescat](idescat.md), pass one capture ID and `full_cube:true` to include the complete filtered cube. `plan_idescat_join` compares two such inputs and returns executable requests. With calendar periods, `semester` uses labels such as `2025-S1` and `quarter` uses `2025-Q1`. Both accept a coarser year comparison.

## Try a complete filtered query

This example uses [Barcelona park trees](https://opendata-ajuntament.barcelona.cat/data/dataset/arbrat-parcs) and [Generalitat air records](https://analisi.transparenciacatalunya.cat/d/tasf-thgu), accessed 2026-12-23. It asks which trees with a planting date of 2026-12-02 were within 2.5 km of stations reporting for that calendar day. Inspect the [tree](../examples/portal-join/trees.json) and [air](../examples/portal-join/air.json) filters before sending them. Only the [capture script](../examples/portal-join/capture.sh) uses the network. Keep the store private because raw responses may contain additional columns.

```sh
set -eu
work=$(mktemp -d)
store="$work/store"
sh examples/portal-join/capture.sh "$store" > "$work/join.json"
for side in left right; do
  jq --arg side "$side" '.[$side] | {capture_ids}' "$work/join.json" |
    bin/civic -store "$store" profile_portal |
    jq '{rows:.scope.rows,complete:.scope.complete_query,space,time,municipality}'
done
bin/civic -store "$store" join_portals < "$work/join.json" > "$work/answer.json"
jq '{total_pairs,distinct_point_pairs,matched_buckets,next_offset,
     first:.matches[0],result_sha256}' "$work/answer.json"
jq -c '.request' "$work/answer.json" |
  bin/civic -store "$store" join_portals | cmp - "$work/answer.json"
```

On the check date, the two complete filtered queries returned 11 tree rows and 52 station–pollutant rows. The join produced 89 row pairs at 12 distinct coordinate pairs. Comparing the identifiers also gave 12 tree–station pairs. The first page of each query alone gave just 28 rows at four pairs of coordinates. These counts can change as publishers revise the records. The projection includes station identity and pollutant name, without concentration values. A shared day and a nearby station cannot establish individual exposure.

## Read the profile

Pass `{"capture_ids":["…"]}` with the actual SHA-256 identifiers in query order. Each axis shows its candidates, exact ordered field names, precision or CRS, counts and selection status. Input validation uses only the captured projection. To add a missing column, capture a new query that selects it.

| Status | Action |
|---|---|
| `automatic` | Check the selected field's meaning. A join can use it without overrides. |
| `ambiguous` | Select one candidate on the affected side. |
| `explicit_required` | Read the note and verify clock or coordinate conventions before selection. |
| `no_usable_values` | The captured values are absent or invalid. Try another projection or filter. |
| `unavailable` | No supported field combination was detected. |

**Points.** The detector recognizes latitude/longitude aliases, decimal commas, GeoJSON Point, Socrata location, WKT POINT, DIBA `centre_municipal` and paired X/Y fields. It pairs axes with matching qualifiers. Equivalent encodings can be selected automatically if they cover the same rows and agree within one metre. For unreferenced X/Y or WKT use `space_fields` and an independently confirmed `crs`. Unresolved rows are counted separately. The supported systems are EPSG:4326 and [ETRS89 / UTM 31N](https://epsg.io/25831). The [inverse projection](https://proj.org/en/stable/operations/projections/tmerc.html) applies no datum shift. Checks use 40–43.5° north and (0, 4]° east as a regional sanity bound. There is no automatic axis reversal, polygon centroid or ED50 conversion. A municipal centre represents a location reference. It cannot establish containment. [GeoJSON coordinates](https://www.rfc-editor.org/rfc/rfc7946#section-4) use longitude first. Unknown legacy CRS declarations block geometry reads. Sources accessed 2026-12-23.

**Time.** Recognized fields include years, calendar periods, ISO timestamps, date plus clock, and year/month/day/hour components. The month parser also understands Catalan, Spanish and English month names. Select `time_fields` explicitly for competing clocks, update fields, day-first slash dates and times without an offset. Midnight-only floating date columns are treated as day labels. Use `source_timezone` for each explicitly selected floating clock if it differs from the analysis `timezone`. Supported zones are `Europe/Madrid` (default) and `UTC`. Instants move into the analysis zone. Calendar labels keep their date. Missing or repeated local hours require an offset to identify an instant. Repeated hours with offsets remain separate. The coarsest valid precision limits the join.

**Municipality.** Use `same_municipality:true` for recognized five-digit INE and six-digit municipal identifiers in Catalonia. The join compares five digits when lengths differ and all six when both have six. The output shows the five-digit code. The engine validates shape and province, without checking the last digit against a registry or resolving historical boundary changes. See the [Idescat specification, page 33](https://www.idescat.cat/serveis/biblioteca/docs/bib/pec/paae2015/b347620140710.pdf#page=33) and [municipality reference](https://analisi.transparenciacatalunya.cat/d/wpyq-we8x), accessed 2026-12-23. Select `municipality_field` explicitly for generic codes after verifying the coding system. Names alone are insufficient.

For code-to-geometry matching, combine `same_municipality:true` and `territory_table_ids` without `territory_code`, radius or polygon predicate. This mode checks codes against the supplied boundary index and reports a six-digit `territory_code`. If a reliable code column is unavailable, the engine uses a point or a whole polygon contained in exactly one municipality. A row with an unusable code in the selected column stays excluded. Use `space_fields` to select geometry explicitly. See [the working example](idescat.md).

## Compose a join

Use `left` and `right` with separate `capture_ids` lists. All enabled predicates must match. Choose at least one spatial, temporal, municipality or equality condition.

| Request field | Meaning |
|---|---|
| `grain` | `hour`, `day`, `month` or `year`. Optional `start` inclusive and `end` exclusive use the same grain. Use RFC3339 with an offset for whole hours, otherwise `YYYY-MM-DD`, `YYYY-MM` or `YYYY`. |
| `spatial_predicate` | [Polygon predicates](bulk-joins.md#spatial-predicates) support inclusion, intersection, shared boundaries and overlap. Mutually exclusive with `pair_radius_m`. |
| `pair_radius_m` | Inclusive 1–10,000 m, measured before rounding. Local equirectangular approximation, mean latitude and 6,371,000 m Earth radius. Reported metres are rounded to three decimal places. |
| `same_municipality` | Require matching municipality codes. Works with annual Idescat tables even when coordinates are absent. |
| `left.match_fields` and `right.match_fields` | Scalar keys compared in list order. Use up to four exact JSON scalar representations per side (up to 512 encoded bytes each). Null, blank and complex values are excluded. |
| `left.columns` and `right.columns` | Include up to eight named fields per side. Omit for offsets and keys only. Treat publisher text as untrusted. |
| `require_complete` | Require both queries to start at offset zero and end with no further pages. This covers the supplied filters and projection. It provides no guarantee about omitted observations or changes during pagination. |
| `limit` and `offset` | Return up to 20 matches per page, default 10. Set `offset` to the returned `next_offset`. Counts cover every supplied row pair before pagination. |

For a time-only join of two [XEMA](https://analisi.transparenciacatalunya.cat/d/nzvn-apee) captures, use the following shape on both sides. The [publisher dictionary](https://analisi.transparenciacatalunya.cat/api/views/nzvn-apee.json) specifies Universal Time for `data_lectura` even though its wire format lacks an offset. Both links accessed 2026-12-23.

```json
{
  "capture_ids": ["<one saved XEMA capture ID>"],
  "time_fields": ["data_lectura"],
  "source_timezone": "UTC",
  "match_fields": ["codi_estacio", "codi_variable"],
  "columns": ["codi_variable", "valor_lectura"]
}
```

With `grain:"hour"` and `timezone:"Europe/Madrid"`, station X4 at 10:00 and 10:30 UTC on 2025-04-28 shares the bucket `2025-04-28T12:00:00+02:00`. The two filtered captures had 16 variables each. Matching station and variable yielded 16 pairs. Matching just the hour yielded 256 combinations. Neither case gives exact timestamp equality.

## Scope, evidence and limits

- Each side accepts 1–16 distinct consecutive pages with the same normalized request except for offset. Keep page size, projection and filters fixed. Known revision changes, gaps, reordered pages and incompatible resources are rejected. Complete-file adapters also compare the source file digest. Separate queries can overlap or include revised records. Use `unique_pairs:true` for a symmetric comparison of an input with itself.
- For captured pages, at most 320 returned rows per side, 64 MiB combined raw inputs, 1,024 fields per input, 4,096 request bytes and 512 KiB per output. A grouped portal result contributes one row per group regardless of `civic_count`. Avoid summing overlapping subtotals.
- The result records both scopes, source URLs and digests, selected fields, eligible and matched rows, and the first exclusion per row. Match offsets are zero-based in the original filtered query, ordered by left then right. `distinct_point_pairs` counts exact ordered pairs of normalized coordinates. Co-located entities can share coordinates. `matched_buckets` counts different matching time labels.
- Re-run `.request` with the same binaries and store to verify the result and its `result_sha256`. Use `replay_portal` with the corresponding page ID to inspect a row. Portal records remain separate from `get_evidence` receipts.
