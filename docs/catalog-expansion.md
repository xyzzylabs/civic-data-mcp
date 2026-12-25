# Expand and recheck catalog matches

Start with a [saved matrix](scaling.md#verify-a-whole-catalog). The operator can expand the inputs behind earlier `space_time` and `municipality_time` matches. Each input is processed once per original capture. The checker repeats each suggestion at its original calendar grain, with its original geographic predicate. Earlier misses, single-axis suggestions and pairs outside the matrix are outside this run.

## Run offline first

Set `catalog_store` to the verified source store, `matrix_store` to the matrix store and `matrix_id` to the ID returned by `verify_catalog`. Use a separate private destination. To reuse verified pages from [civic-expand](expanded-coverage.md), add `-samples "$samples_dir"` after the command name. This directory contains `journal.ndjson` and `store/`.

```sh
set -eo pipefail
umask 077
civic=bin/0.31.0/civic
work=$(mktemp -d)
jq -n --arg id "$matrix_id" '{matrix_id:$id,page_size:500,max_pages:3,max_requests:0}' |
  "$civic" -store "$catalog_store" expand_catalog -matrix-store "$matrix_store" \
    -out "$work/store" > "$work/summary.json"
jq '{expansion_id,checks,sources,initial_rows,rows,complete_sources,stops,modes}' "$work/summary.json"
```

Complete captures remain intact. Filtered Idescat queries use the full saved cube when available. The operator checks cached CKAN and Socrata samples against the capture, selected fields, initial rows and publisher total when present. An unsupported or unexpanded input can still be checked at its original size. Inspect `stops` and the source receipts.

## Extend eligible inputs online

This optional command permits up to 32 public page requests. The operator supplies both `-online` and a positive request budget. No new endpoint is accepted from a client. The adapters construct requests from verified catalog entries. Access is sequential, with at least 250 ms between request starts.

```sh
jq '{previous_id:.expansion_id,matrix_id:.request.matrix_id,page_size:.request.page_size,
     max_pages:7,max_requests:32}' "$work/summary.json" |
  "$civic" -store "$catalog_store" -online expand_catalog -matrix-store "$matrix_store" \
    -out "$work/store" > "$work/extended.json"
```

- Omit `mode` for both modes or choose one. A run accepts up to 2,000 suggestions and 256 distinct captures. The operator timeout is 15 minutes.
- The defaults are 500 rows per page, three source pages and zero new requests. Allowed ranges are 5–500 rows, 2–16 pages and 0–128 requests. Each native page sequence is capped at 3,500 rows. Count queries, boundary checks and retries use the request budget.
- The reader starts a native-ID traversal at offset zero. It checks row order against the original projected prefix, validates the publisher count and verifies contiguous pages without repeated native IDs. If a response exceeds the byte limit, it retries with a smaller page at the same offset. Failed attempts retain their status.
- To resume, keep the same output store, matrix, mode and page size. Set `previous_id` to the last report ID and keep or increase the page budget. Reuse of a same-day sequence requires an unchanged boundary page and a consistent total. Older partial sequences restart at offset zero. Only the current run's calls appear in its totals. Earlier reports remain intact.
- A changing API can revise rows between responses. Count, boundary and prefix checks cannot guarantee a common publisher revision. Treat `complete_query` as completeness within the requested filters. Check field eligibility, time gaps and exclusions separately.

## Read and replay

Use `summary.json` for the offline pass or `extended.json` for the extension. The example requires at least one match where both queries are complete.

```sh
report="$work/summary.json"
jq '{expansion_id,complete_only:true,limit:1}' "$report" |
  "$civic" -store "$work/store" read_catalog_expansion > "$work/page.json"
jq -e '.checks[0].assessment | select(.!=null)' "$work/page.json" |
  "$civic" -store "$work/store" assess_join_quality > "$work/quality.json"
jq -e --slurpfile ref "$work/page.json" \
  '.result_sha256 == $ref[0].checks[0].quality_sha256' "$work/quality.json"
jq '{expansion_id}' "$report" |
  "$civic" -store "$work/store" replay_catalog_expansion -matrix-store "$matrix_store" |
  cmp - "$report"
```

Both read tools accept the same JSON over MCP stdio in the `geo`, `research` and `all` profiles. Filter by `mode`, original `capture_id`, [decision](join-quality.md) or `complete_only`. Follow `next_offset` with unchanged filters and a limit of 1–20. The page reader verifies the report digest. The quality tool reconstructs one check. Operator replay verifies the source bytes and reruns the full cohort against the matrix offline. The original access log records historical HTTP attempts, which replay cannot independently reobserve.

## Local validation

The 0.31.0 audit expanded 79 of 96 captures from a [prior matrix](scaling.md#offline-validation). Together they went from 1,307 to 53,983 rows. The final set included 51 filtered cubes, 17 original queries, 13 prefixes and 15 native sequences. Of 96 queries, 84 were complete and 12 hit the row limit.

| Previously matched mode | Rechecked | Matches | Complete matches before | Complete matches after |
|---|---:|---:|---:|---:|
| Space and time | 40 | 39 | 0 | 33 |
| Municipality and time | 605 | 605 | 38 | 585 |

Of 645 checks, 633 were many-to-many. No pair had established independence. All 644 matches required review. A daily comparison of [AOC energy certificates](https://dadesobertes.seu-e.cat/dataset/hospitaletdellobregat-certificats-d-eficiencia-energetica) with [Generalitat records](https://analisi.transparenciacatalunya.cat/d/j6ii-t3w2) returned `insufficient_precision` because day and month were ambiguous on the AOC side. The [geometry source](https://analisi.transparenciacatalunya.cat/d/ne55-4fc5) returned 14 rows over ten pages. Twelve contained MultiPolygon geometries and two had no geometry. Source pages accessed 2026-12-25. Earlier captures retain their own access dates.

Run `go test -count=1 -run TestExpansion ./internal/portalcatalog` for synthetic checks. For the private integration fixture set `CIVIC_MATRIX_QA` to the matrix audit directory and `CIVIC_EXPANSION_QA` to the directory containing `final.json` and `store/`. Run `CIVIC_BIN="$PWD/bin/0.31.0" go test -count=1 -run TestExpansionStdio ./integration`.
