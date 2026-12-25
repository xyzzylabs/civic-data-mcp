# Assessing a captured join

Use [catalog expansion](catalog-expansion.md) to run these checks for the matched two-axis suggestions in a saved matrix.

`assess_join_quality` screens a proposed join on verified local observations. It runs the exact [compatibility check](table-analytics.md#check-before-joining), then explains query coverage, observed time labels, repeated rows and response lineage. The tool works offline over CLI and MCP stdio. It produces a receipt without returning example row values. Publisher strings and links are untrusted.

## Run a check

Use a `join_portals` request with a calendar `grain` and at least one of `pair_radius_m`, `spatial_predicate` or `same_municipality`. Keep the actual fields, projections, precision and window used in the analysis. Each side can reference a sequence of verified `capture_ids`, one Idescat capture with `full_cube:true`, or a `sample_id` for an expansion or history. Use two distinct inputs. Local file tables and pack snapshots are outside this check.

For a [catalog matrix](scaling.md#verify-a-whole-catalog), set `matrix_store` and `matrix_id` to the stored matrix and `store` to the directory containing the corresponding source captures. Run this example when a matched municipality and time pair exists.

```sh
set -eo pipefail
civic=bin/0.31.0/civic
jq -n --arg id "$matrix_id" '{matrix_id:$id,mode:"municipality_time",limit:1}' |
  "$civic" -store "$matrix_store" read_catalog_matrix |
  jq -e '.checks[0].join | select(.!=null)' |
  "$civic" -store "$store" assess_join_quality |
  jq '{decision,reasons,relationship,left:.left.calendar,right:.right.calendar,
       status:.compatibility.status,pairs:.compatibility.total_pairs,result_sha256}'
```

For expanded inputs, use the actual expanded join request and its store. Replaying a matrix suggestion against its original capture IDs checks only the pages that generated that matrix.

## Interpret the decision

| Decision | Evidence | Next step |
|---|---|---|
| `blocked` | No matched pairs, withheld counts or a known source precision restriction | Review `compatibility.status` and `compatibility.note`. A missing count means the join was unmeasured. |
| `needs_review` | At least one pair matched and one or more nonblocking risk codes apply | Check each reason, the relevant side and the study requirements. |
| `candidate_for_review` | At least one pair matched and the automated checks raised no flags | Verify the construct, units, clock conventions, territorial editions, observation cadence and population. |

The `annual_precision_only` reason blocks subannual uses of Barcelona and AOC captures and expanded prefixes where the API day and month order is ambiguous. The compatibility receipt retains the exact technical match count if measured. For the corresponding history, the underlying calendar selector already enforces annual precision and reports `insufficient_precision` on finer requests. Neither case automatically changes the requested grain.

All three outcomes require judgment. No decision establishes research validity, independence or causal identification. A corrupt or missing source, an invalid request or an exceeded budget fails the call. The top-level SHA-256 binds the receipt with the digest field omitted. Keep the saved input files and the request to reproduce it.

## Coverage and repetition

- `complete_query` refers only to the selected query or filtered cube. A filter may restrict it to a single place or category. `publisher_total` appears when known. A final page can have `more:false` and still omit an earlier prefix. `require_complete:true` withholds measurements for a partial query.
- Each calendar counts distinct eligible labels after the join exclusions, across all locations on that side. The span covers the requested half-open window when supplied. Otherwise it runs from the first observed bucket through the last inclusive. With no window and no eligible rows, span and absent counts remain undefined. Repeated local hours with different offsets are distinct. Days are calendar dates.
- `absent_buckets` counts labels without eligible rows. A survey or annual register can legitimately skip labels. A continuous union of labels can hide gaps at individual sites. Inspect `compatibility.matched_buckets` for the number of labels where all pair predicates held together.
- `duplicate_rows` counts extra occurrences of exactly equal JSON projections. Discarding columns can make distinct observations look identical. In a history, `native_duplicates` separately counts repeated native row IDs collapsed within a resource before this comparison. The check never removes rows based on equal projected values.
- `keys_only` flags a projection restricted to selected geographic and temporal fields or an Idescat projection without the measure. A projected value still needs a unit and missing-value review. Inspect eligibility, unmatched rows, field cautions and exclusions under `compatibility`. With `one_to_many`, `many_to_one` or `many_to_many`, aggregating joined rows can count an observation more than once.
- `live_pagination` warns that successive remote responses may span revisions, even after checking a prefix. `publisher_order` warns about unstable page ordering. `mixed_history` flags multiple resources, targeted pages or a discontinuous traversal. Repeated projected rows alone cannot diagnose page overlap.

## Source relationships

Each side lists response roles, access dates, URLs and SHA-256 values. A catalog extract retains the parent digest and identifies the extract separately. `relationship` distinguishes identical data responses, identical metadata and identical count responses. Several datasets can cite one catalog payload. Two unrelated row counts can serialize to identical bytes.

`shared_evidence` flags the same dataset, the same Idescat parent table, an exact data URL in common or identical data bytes. A repeated URL may serve different revisions. `unknown` means these signals did not establish shared evidence. Different hashes, portal names or publisher labels cannot prove independence. A shared publisher label or metadata digest can trigger review on its own. Check upstream production methods for copied series, derived indicators, shared sampling frames and changes in geography.
