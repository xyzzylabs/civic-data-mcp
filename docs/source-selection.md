# Choose a source for a reporting period

Use `select_source` when a portal and a republisher carry the same series. The tool chooses one saved source or returns `review_required` with reasons. It works offline in the full CLI, MCP server and [indicators module](modules.md). It never combines rows or changes the store.

If you are starting from a question, use [`find_source`](find-source.md) to discover candidates and run the same selection checks automatically. Use the direct request below to specify the fields and saved pages yourself.

## Run a comparison

Start with the electricity `audit.json` in [Compare saved pages](sample-comparison.md#compare-saved-pages). Include the publisher directories in `scope.json`. The measurement, sector, municipality, year and quality notes must describe the same population in both inputs. Mark the year and use the exact left municipality field as the scope.

```bash
jq '(.values.keys[] | select(.left == "any")).period = "year"' audit.json |
  jq -c --arg scope cdmun -f scripts/selection_from_audit.jq >choice.json
bin/civic -store "$store" select_source <choice.json |
  jq '{status, selected_source_id, target_period, observed_target_keys, reasons, warnings,
       candidates: [.rows[] | {publisher, provenance, last_period, last_usable_period,
          target_usable_keys, target_absent_keys, target_excluded_keys, target_flagged_keys, issues}]}'
```

Pass the same `choice.json` object as MCP arguments. The helper takes an audit **request** and requires a marked year. Keep earlier editions in [source history](source-history.md). To check whether the choice holds across every supplied year, run the following command.

```bash
jq -c '.period = "all"' choice.json |
  bin/civic -store "$store" select_source |
  jq '{status, selected_source_id, reasons, comparisons}'
```

## What counts as current

* `latest` uses the latest observed period end across all candidates, including rows with an unusable value. An empty or suppressed latest period cannot silently move the target back.
* `YYYY` or `YYYY-MM` selects a specific period at the declared grain. `all` checks the entire supplied window. A difference outside the target produces a warning. A disagreement on a usable target value stops the choice.
* Publisher data clocks, metadata edits, page access dates and observation periods are separate evidence. A republisher's recent refresh does not establish a newer observation. Invalid or future clocks and observations dated after their capture period require review. Overlapping clock ranges produce a warning.
* `comparisons` gives the link field, clock evidence, unit conversion, method status and counts of shared usable observations and differences. Zero shared values in the target can be legitimate when only one source reaches that period. Each pair must agree on at least one usable observation somewhere in the supplied window.

## Coverage, quality and provenance

1. The tool verifies each saved page, its parent catalog capture, resource and columns. Use complete queries from offset zero, captured on the same day. Catalog metadata can be older. Duplicate or missing keys, unknown reporting labels, mismatched populations, conflicting method hints and incompatible units prevent a choice. Unconfirmed methodology remains a warning. Review the [definitions](method-extraction.md) before relying on a choice.
2. Coverage uses the union of **observed** target keys. A missing row differs from an excluded value. Flags, missing numbers and invalid numbers cannot contribute to usable coverage. A reported zero with no flag counts. The tool cannot discover a gap shared by every source. `window.unmatched_keys` counts keys occurring only in this candidate across the entire window.
3. By default a source must have usable values for 100% of observed target keys. `min_usable_percent` accepts whole percentages from 1 to 100. Lowering it allows keys that are unusable everywhere. A choice must still cover every usable target key and every declared scope group. Partial coverage is reported explicitly.
4. Every copy must directly reference a single common upstream candidate in the publisher directories. The current [link recognizer](sourcedir.md) supports CKAN references to Generalitat datasets. An origin wins ties. A single more complete copy can win with a warning, unless it supplies a value flagged by the origin. Indistinguishable copies alone, missing lineage and ambiguous resource links require review. Mirrors do not count as independent observations.

Only consume `selected_source_id` when `status` is `selected`. Per-row `eligible` describes individual checks before the cross-source decision. Keep the report, including `request`, page receipts and `result_sha256`, for verification. A damaged receipt or invalid request is an error.

## Prepare other candidates

Use [semantic_catalog and audit_equivalence](semantics.md) to identify comparable sources. Supply `catalog_id`, `directory_ids`, `measurement`, 2–8 distinct `candidates` and 2–5 `keys`. The decision covers only the supplied pages, filters and measurement.

* Each candidate needs `source_id` and 1–8 consecutive `sample_ids` from `civic-expand`. Use the same `field`, `flags`, `decimal` and `integer_grouping` conventions as [sample comparison](sample-comparison.md). Identify all suppression fields and numeric sentinels yourself. Optional `integer_counts` requires a reviewed count definition. For [supported municipal series](acquire-source.md), retain the measurement and count conventions in the generated selection request.
* Each key lists one exact column name per candidate in `fields`, in request order. Keep all identifying dimensions. Mark stable grouping keys with `scope:true`. A `municipality:true` key also specifies scope and uses pinned `territory_table_ids` for [code resolution](territory-matching.md).
* Mark one `period:"year"` and optionally one `period:"month"`. An explicit `month_ends` dictionary can map quarterly and cumulative labels to the same month. The original key texts remain distinct.
* The combined request must fit 4,096 bytes. Compact JSON helps when passing many IDs. Pages are limited to 500 rows each and a combined 64 MiB input budget. A truncated page sequence cannot establish complete coverage.
