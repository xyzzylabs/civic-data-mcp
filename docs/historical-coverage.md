# Historical coverage across portal pages

Use `get_portal_history` to inspect one local history. The CLI and MCP stdio server share the same offline engine. Use the operator commands `civic-history` for capture and analysis and `civic-inventory` for counting sources. They do not add remote acquisition rights to MCP.

## Read and verify

Run from the repository root with Go and jq. Use a private history directory created by the workflow below. The example uses two municipal housing series in the Catalan cohort. Replace the dataset IDs for other pairs.

```sh
set -eo pipefail
go build -o bin/ ./cmd/...
h=.local/historical-coverage
store="$h/store"
jq -ec '{territory_table_ids,district_table_id,timezone,history_id:.datasets[0].history_id}' "$h/report.json" |
  bin/civic -store "$store" get_portal_history |
  jq '{baseline,primary_complete,years,cautions,pages:(.pages|length)}'

jq -ec '{territory_table_ids,
    left_sample_id:(.datasets[]|select(.coverage.scope.dataset_id=="txkt-yjtq")|.history_id),
    right_sample_id:(.datasets[]|select(.coverage.scope.dataset_id=="v8i4-fa4q")|.history_id)}' "$h/report.json" |
  bin/civic -store "$store" plan_portal_join |
  jq -ec '.plan|select(.verified)|.best.join' |
  bin/civic -store "$store" join_portals | jq '{request,total_pairs,matched_buckets}'

bin/civic-history -store "$store" -cohort "$h/cohort.txt" -analyze "$h/journal.ndjson" \
  -boundaries "$h/boundaries.json" -district "$(cat "$h/district.txt")" | cmp - "$h/report.json"
bin/civic-history -viewer "$h/report.json" > "$h/index.html"
```

Launch `bin/civic-data-mcp -store "$store"` for MCP. Pass a `history_id` as the `sample_id` to `profile_portal` or `join_portals`, or as either sample ID to `plan_portal_join`. Keep the two sides independent. A history and its own prefix can share rows and cannot be treated as independent samples. Use `get_portal_history` with the ordered boundary IDs from the report to reproduce the receipt. The optional district table accepts the complete Open Data BCN ten-district JSON layer.

## Interpret the counts

- `baseline` remeasures the saved first page under the historical field rules, including annual precision when necessary. The original snapshots stay unchanged. History starts from fresh page reads with native IDs. It does not append the prefix a second time.
- `sampled_rows` includes repeated reads. `coverage.scope.rows` counts distinct publisher IDs within each resource. Overlapping pages can contain the same row. `pages[].added` counts the first occurrence in journal order. Per-page periods, places and eligible counts describe that page including repeats. Separate editions can describe the same entity.
- `primary_complete` compares distinct primary IDs with the published row count at capture. This does not establish a complete historical series, all editions or an atomic snapshot. `coverage.scope.complete_query` also requires a single resource.
- `coverage.buckets` and `years` count eligible observations. The start is inclusive and the end exclusive. Empty intervals remain unknown. A date may identify a publication, fiscal year, plan or registry entry. Read `coverage.review` and `cautions` before interpreting it.
- `coverage.territories` requires a unique containing municipality and an accepted time. `districts` subdivides eligible Barcelona rows. The supplied polygons are fixed across time. `intersection_codes` lists municipalities touched by crossing areas, including boundary contact, without assigning rows to those municipalities.
- This is a targeted sample. Publisher ordering, missing fields, overlapping editions and the choice of release can bias row counts. Use the original pages for verification. Avoid estimating prevalence, population shares or continuous sensor uptime from this report.

## Capture another cohort

Start with [expanded samples](expanded-coverage.md) and their verified municipality tables. Use an empty private work directory and retain raw responses locally. The Barcelona layer is optional. To add it, copy its verified table directory into `store/portal-tables` and supply its digest with `-district` during analysis.

```sh
set -eo pipefail
umask 077
x=.local/expanded-coverage
work=$(mktemp -d .local/history.XXXXXXXX)
mkdir -p "$work/store/portal-samples" "$work/store/portal-tables"
jq -r '.coverage[]|select(.scope.more)|.scope.sample_id' "$x/report.json" > "$work/cohort.txt"
jq '.territory_table_ids' "$x/report.json" > "$work/boundaries.json"
while read -r id
do
  cp "$x/store/portal-samples/$id.json" "$work/store/portal-samples/"
done < "$work/cohort.txt"
jq -r '.[]' "$work/boundaries.json" | while read -r id
do
  cp -R "$x/store/portal-tables/$id" "$work/store/portal-tables/"
done
bin/civic-history -store "$work/store" -cohort "$work/cohort.txt" > "$work/plan.ndjson"

# Optional public requests. Check every error before including a batch.
bin/civic-history -store "$work/store" -cohort "$work/cohort.txt" -online > "$work/main.ndjson"
bin/civic-history -store "$work/store" -cohort "$work/cohort.txt" -online -editions > "$work/editions.ndjson"
cat "$work/main.ndjson" "$work/editions.ndjson" > "$work/journal.ndjson"
bin/civic-history -store "$work/store" -cohort "$work/cohort.txt" \
  -analyze "$work/journal.ndjson" -boundaries "$work/boundaries.json" > "$work/report.json"
bin/civic-history -viewer "$work/report.json" > "$work/index.html"
```

Small resources use consecutive pages. Larger resources use source offsets, ascending and descending time, and latitude when available. Socrata uses native row IDs and a separate count. Very deep tails use reverse ID ordering. CIDO uses aligned offsets in publisher order. The optional CKAN pass samples up to three other dated DataStore resources per package. A year in a filename is a sampling hint. Only accepted row dates contribute periods.

Retry a failed primary request using `-online -dataset ID -order ORDER -offset N -limit N` and replace the failed entry after review. Keep diagnostics separate. A missing dataset, duplicate request, changed total, conflicting row, corrupt body or inconsistent receipt fails replay. Budgets per history are 24 requests including counts, 48 MiB, 5,000 sampled rows and 3,500 distinct rows. Acquisition can leave a partial journal on failure. Only analyze a reviewed set of successful requests.

## Field review

Publisher responses captured on **2026-12-23**. Every data page in the local report includes its exact URL, access date, byte length and SHA-256. These decisions supplement the [first-page review](coverage-review.md).

- The [air quality feed](https://analisi.transparenciacatalunya.cat/d/tasf-thgu) can contain unusable scalar coordinates. Use a valid publisher GeoJSON point when available. Never infer a missing decimal separator.
- Two [older cleaning releases](https://dadesobertes.seu-e.cat/dataset/hospitaletdellobregat-incidencies-de-neteja-finalitzades) encode a latitude and longitude pair. The [2014 commercial census](https://opendata-ajuntament.barcelona.cat/data/dataset/cens-locals-planta-baixa-act-economica) has incompatible coordinates and date semantics and is excluded.
- Day and month order is suspect in [energy certificates](https://dadesobertes.seu-e.cat/dataset/hospitaletdellobregat-certificats-d-eficiencia-energetica), [vehicle removals](https://opendata-ajuntament.barcelona.cat/data/dataset/gruamunicipalbcn-retiradavehicles), [ordinary terrace permits](https://opendata-ajuntament.barcelona.cat/data/dataset/terrasses-comercos-vigents) and [exceptional permits](https://opendata-ajuntament.barcelona.cat/data/dataset/aut-terrasses-excep-decret-21-5). Historical samples use years without guessing which dates to swap. Treat daily matches on earlier prefixes as unverified.
- [Census indicators](https://analisi.transparenciacatalunya.cat/d/375x-2wzk) contain both individual years and ranges. `year_ranges` retains range labels separately. [Creation years](https://analisi.transparenciacatalunya.cat/d/8aaj-ypcb) require review. [Educational areas](https://analisi.transparenciacatalunya.cat/d/ne55-4fc5) can cross municipalities.

## Count distinct local sources

```sh
bin/civic-inventory -from .local/portal-catalog \
  -packs-store "$HOME/Library/Caches/civic-data-mcp" \
  -portal-audit .local/portals-audit -portal-audit .local/portal-joins \
  -portal-audit .local/bulk-joins > .local/inventory.json
jq '{totals,by_portal}' .local/inventory.json
```

The inventory reconciles publisher and dataset identities across the saved [catalogue](portal-catalog.md), reviewed packs and specified audits. Additional pages and editions do not create new sources. `without_rows` includes valid empty replies. `without_rows_or_valid_empty` counts the remaining access gaps. These are counts for the supplied stores. They do not measure live availability or every dataset on the public internet.
