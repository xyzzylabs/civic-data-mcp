# Expanded portal coverage and join planning

`plan_portal_join` is a read-only CLI and MCP tool. It measures the rows of one locally pinned sample. Given a second sample, it suggests a municipality and a contiguous time window with actual matches. `civic-expand` is the operator-only acquisition and batch verification command. The first [catalogue](portal-catalog.md) stays reproducible.

For incomplete first pages, [sample historical coverage](historical-coverage.md) before inferring that a period or municipality is absent. Check the historical field review before using the day precision of older snapshots.

## Use a local expansion

Run these examples from the repository root with jq. Point both the CLI and the MCP server at the expansion store. The sample ID addresses a different artifact from an ordinary page or a whole file. Use exactly one input kind on each side.

```sh
set -eo pipefail
audit=.local/expanded-coverage
store="$audit/store"
jq -c '.coverage[] | [.scope.sample_id,.scope.title,.status,.eligible_rows]' "$audit/report.json"

# One side returns coverage, independent counts and exclusions.
jq -c '{territory_table_ids,left_sample_id:.coverage[0].scope.sample_id}' "$audit/report.json" |
  bin/civic -store "$store" plan_portal_join | jq '.left'

# Select an example from the report. Replace the two IDs to test another pair.
jq -ec '.territory_table_ids as $ids | first(.pairs[] | select(.verified)) |
  {left_sample_id,right_sample_id,territory_table_ids:$ids}' "$audit/report.json" |
  bin/civic -store "$store" plan_portal_join |
  jq -ec '.plan.best.join' |
  bin/civic -store "$store" join_portals | jq '{total_pairs,matched_buckets,request}'
```

For MCP, start `bin/civic-data-mcp -store "$store"`. Pass the same JSON objects as tool arguments. A single sample can also be inspected with `profile_portal` using `{"sample_id":"…"}`. For a manually chosen alternative, use `join_portals` with the same `territory_table_ids` and a six-digit `territory_code`. This requires a radius or a polygon predicate. The filter applies independently to both sides, including ordinary pages and imported files.

## Interpret the results

- `scope.complete_query` means that the portal returned the entire projected query from offset zero. The first page may overrepresent one place, series or release. The portal may have other resources. A missing match says nothing about unseen rows.
- `space_rows` and `time_rows` count parseable values independently, including dates held for review. `spatial_counts` counts unique municipality assignments before checking the time. `time_counts` counts accepted labels before checking space. `joint_rows` requires both reviewed keys. `eligible_rows` also requires a unique containing municipality. `excluded` records a single reason per excluded row. `buckets` and `territories` count eligible rows. `start` is inclusive and `end` is exclusive. Never assume that the full span is populated.
- The planner uses actual point or whole-polygon containment against pinned municipal boundaries. A point on a border, a polygon spanning towns or a feature contained in two towns has no unique assignment. An interior polygon can share an edge with its containing municipality. No centroid substitutions are made.
- The default time precision is the finest shared by both fields. Choose `grain` of `year`, `semester`, `quarter`, `month`, `day` or `hour` explicitly to coarsen. Finer requests return `insufficient_precision`. The timezone defaults to `Europe/Madrid`. `UTC` is also supported. Offset-bearing hours remain distinct through daylight saving changes.
- Within each shared municipality and bucket, point pairs use the existing local distance approximation with an inclusive `pair_radius_m` of 1–10,000 metres, default 1,000. Pairs involving a polygon use `intersects` at source precision. Omit the radius for such a pair. With mixed batch inputs the radius applies only to points.
- `common_buckets` and `common_territories` are independent counts. `common_cells` counts municipality and bucket combinations observed on both sides. A qualifying combination must also pass the spatial predicate. `options` counts continuous runs of qualifying buckets per municipality. The planner ranks by most consecutive buckets, then most row pairs, most recent start, then ascending code. It never fills gaps or silently coarsens to manufacture matches.
- `verified` means the normal indexed join reproduced the direct count of row pairs and matched buckets for `best.join`. Repeated coordinates, duplicate records, administrative dates and municipality-level representative points can produce many pairs. Read both [field reviews](coverage-review.md) and source receipts before interpreting the result. Proximity does not identify a common event.

## Build or replay a cohort

Prepare the [catalogue scan](portal-catalog.md) and the [boundary imports](bulk-joins.md) first. Use a fresh private directory for acquisition. The example uses the ordered Catalan municipal partitions from the existing regional audit. Equivalent imports need `codimuni` as a six-digit string, `nommuni` and a verified polygon `the_geom` in the same schema. The operator is responsible for boundary vintage and geographic scope.

```sh
set -eo pipefail
umask 077
go build -o bin/civic-expand ./cmd/civic-expand
source_audit=.local/portal-catalog
bulk=.local/bulk-joins
work=$(mktemp -d .local/expansion.XXXXXXXX)
mkdir -p "$work/store/portal-tables"
jq '.right.table_ids' "$bulk/requests/catalonia.json" > "$work/boundaries.json"
jq -r '.[]' "$work/boundaries.json" | while read -r id
do
  cp -R "$bulk/store/portal-tables/$id" "$work/store/portal-tables/"
done
bin/civic-expand -from "$source_audit" -store "$work/store" > "$work/plan.ndjson"

# Optional public reads. Everything else in this guide runs offline.
bin/civic-expand -from "$source_audit" -store "$work/store" -online > "$work/journal.ndjson"
```

One request per frozen `space_time` dataset selects only the candidate fields, including reviewed replacements. CKAN and CIDO can return extra fields in the raw response. Keep receipts, raw bytes and reports private. The maximum is 500 rows per source with a smaller bound for large geometries. The response cap is 8 MiB. A failed acquisition returns a nonzero exit code and keeps the successful receipts. For a retry, pass `-dataset ID -limit N -online`, then combine only successful observations, exactly once per original capture. The offline analyzer rejects missing, duplicate, inconsistent or altered inputs.

```sh
work=.local/expanded-coverage
bin/civic-expand -from .local/portal-catalog -store "$work/store" \
  -analyze "$work/journal.ndjson" -boundaries "$work/boundaries.json" |
  cmp - "$work/report.json"
python3 scripts/coverage_viewer.py "$work/report.json" "$work/index.html"
CIVIC_EXPANDED="$PWD/$work" go test -count=1 -run TestExpandedPortalReal ./integration
```

For a fresh run, keep the new `work` path and redirect the analyzer to `"$work/report.json"` instead of comparing. Use `-radius`, `-grain` or `-timezone` for sensitivity checks. The batch command retains prepared samples and checks every unordered pair. Runtime grows quadratically with the cohort. The local explorer reads aggregate counts and suggested requests without contacting a publisher.
