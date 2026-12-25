# Large tables and polygon intersections

The offline CLI and MCP tools `profile_portal` and `join_portals` accept files and [saved portal pages](portal-joins.md), including a different input kind on each side. The operator CLI alone imports local files and writes complete exports. Use `join_sources` for the separate reviewed snapshot registry.

## Assign addresses to districts

From the repository root, provide local copies matching the [address](../examples/bulk-join/addresses.json) and [district](../examples/bulk-join/districts.json) pins. The example uses [Open Data BCN addresses](https://datos.gob.es/es/catalogo/l01080193-listado-de-direcciones-de-edificios-de-la-ciudad-de-barcelona) accessed 2026-12-23 and [administrative units](https://opendata-ajuntament.barcelona.cat/data/dataset/20170706-districtes-barris) accessed 2026-12-18. A changed publisher file requires a separately verified pin. Keep the store private. It retains original files, including unselected fields.

```sh
set -eu
work=$(mktemp -d)
store="$work/store"
bin/civic -store "$store" import_table -archive "$addresses" \
  < examples/bulk-join/addresses.json > "$work/addresses.json"
bin/civic -store "$store" import_table -archive "$districts" \
  < examples/bulk-join/districts.json > "$work/districts.json"
jq '{table_id}' "$work/districts.json" |
  bin/civic -store "$store" profile_portal | jq '.space'

jq -s '{
  left:{table_id:.[0].table_id, columns:["districte"]},
  right:{table_id:.[1].table_id, columns:["Codi_Districte"]},
  spatial_predicate:"within", require_complete:true
}' "$work/addresses.json" "$work/districts.json" > "$work/join.json"
bin/civic -store "$store" join_portals < "$work/join.json" |
  jq '{total_pairs,execution,excluded:.left.excluded,first:.matches[0]}'
bin/civic -store "$store" export_join -out "$work/all.ndjson" \
  < "$work/join.json" > "$work/export.json"
jq '{rows,bytes,ndjson_sha256}' "$work/export.json"
jq -n 'reduce inputs as $r (0; . + (if $r.left_values.districte ==
  $r.right_values.Codi_Districte then 0 else 1 end))' "$work/all.ndjson"
```

Of 189,807 address rows, two lacked coordinates and 112 valid points fell outside the supplied districts. The example produced 189,693 matches. Five geometric assignments differed from the address code. Keep the publisher code and computed assignment separate. Neither coordinate precision nor the historical validity of the boundary is guaranteed.

## Spatial predicates

Select `spatial_predicate` instead of `pair_radius_m`. At least one field must be an area. All other enabled keys, including time buckets, must match. Predicates are directed from left to right.

| Predicate | Match |
|---|---|
| `intersects` | At least one common point, including contact on an edge. |
| `contains` / `within` | No part of the contained geometry lies outside and interiors intersect. A point on the edge fails this test. `within` puts the contained geometry on the left. |
| `covers` / `covered_by` | No part of the covered geometry lies outside. An edge point qualifies. |
| `touches` | The two geometries meet, with disjoint interiors. |
| `overlaps` | Two polygons share area, with neither containing the other. |
| `boundary_intersects` | The two polygon boundaries have any point in common, even if the interiors overlap. For point and polygon, the point lies on a ring. |

- `include_intersection:true` adds `intersection` to each match as a GeoJSON geometry. For `boundary_intersects` it returns only the common contour, including isolated contacts. Other predicates return the shared geometry. The output can contain points, lines, areas or a collection.
- `unique_pairs:true` compares the same input with itself, retaining only `left_offset < right_offset`. Field selections and input IDs must be identical apart from output columns. Use symmetric predicates, for example `touches` to list neighbouring districts once. A corner contact also counts as a touch.
- The [geometry engine](https://pkg.go.dev/github.com/peterstace/simplefeatures/geom) evaluates planar XY topology. [GeoJSON](https://www.rfc-editor.org/rfc/rfc7946#section-3.1.6) uses longitude then latitude. Sources accessed 2026-12-23. Supported inputs include Polygon, MultiPolygon, interior rings and WKT. EPSG:25831 WKT is converted before comparison. Use `space_fields` and an explicit `crs` when needed. A bare WKT without a verified reference remains unresolved. Geographic sanity bounds match [point checks](portal-joins.md#read-the-profile).
- Invalid, missing or unresolved shapes are counted. A key with no usable values blocks the join. No snapping, buffering, automatic repair, centroid substitution or area threshold is applied. Small slivers can change topology. The 10 Barcelona districts and 73 neighbourhoods produced 165 intersecting pairs, including 38 touch-only pairs. Only 28 neighbourhoods were geometrically within a district at the supplied precision. Use codes for official membership.

## Full tables, partitions and equality joins

Pass an operator pin on stdin to `import_table -archive FILE`. It includes `dataset_id`, `format` (`csv`, [`parquet`](scaling.md), `json` array of objects or `geojson` FeatureCollection), public HTTPS `url`, `access_date`, lowercase `sha256` of the original bytes and optionally `columns`. URLs are citations only. Import checks the digest and parses the file before atomic installation. Reads verify both pin and file. A digest verifies byte identity. The operator is responsible for trust in the source.

Each side takes exactly one input form.

- `capture_ids` selects 1–16 compatible consecutive pages, up to 320 rows.
- `table_id` selects one complete pinned file. Files retain zero-based source row order.
- `table_ids` selects 2–16 ordered file partitions of the same dataset, format, access date, projection and schema. Identical file contents are rejected. The caller must check disjointness and completeness upstream. Offsets span the concatenated files in the given order. `scope.tables` records each partition and row count.

Use `match_fields` on both sides for an equality-only join or as additional conditions. An [address](../examples/bulk-join/addresses.json) row can match a [street](../examples/bulk-join/streets.json) row using `["codi_carrer"]` on the left and `["codi_via"]` on the right. The comparison preserves leading zeros and distinguishes text from numeric values. Up to four exact scalar keys can be supplied. Counts include duplicates. A key present in 100 rows on the left and 80 rows on the right contributes 8,000 pairs.

## Capacity and output

- [Streaming CSV and Parquet aggregates and pure equality joins](table-analytics.md) accept up to 5 million rows per file and 10 million per side. [Spatial and calendar joins](scaling.md#stream-the-left-table) can stream that volume on the left.
- For materialized operations, including default geographic and time joins, each input including partitions allows up to 500,000 rows, 4 million cells and 192 MiB. Individual JSON/GeoJSON files are capped at 48 MiB. The CSV decoder applies the optional projection before retaining cells. JSON checks both source and projected cell counts. Source field count is limited to 512 and an explicit projection to 64.
- Geometry bounds are 100,000 vertices and 2,048 rings per area, 2 million selected vertices per side. The join uses in-memory hash groups and, when needed, R-trees. `execution.tested_pairs` reports candidate-level tests after indexing. Pure equality groups can be counted directly. The engine stops at 20 million candidate tests or one million distinct radius pairs. An error never certifies a partial count.
- `join_portals` returns up to 20 pairs in stable left/right order with aggregate counts, exclusions, source information and a result digest. Ordinary request and response budgets are 4,096 bytes and 512 KiB. Reduce the page size or omit geometry for large previews.
- `export_join` requires a new output path and zero offset. It streams all pairs to private NDJSON, even if the preview uses a smaller `limit`. The receipt includes file SHA-256, bytes, row count and a summary. An oversized preview is omitted. Each line is capped at 8 MiB, the export at 5 million rows or 2 GiB. Publication uses a no-overwrite hard link in the destination directory. On error no partial destination is published.
