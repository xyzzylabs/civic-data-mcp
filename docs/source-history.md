# Source history and publication lag

Use `source_history` to compare saved editions of one source. Use `audit_equivalence` to check whether a republisher might be behind its upstream source. Both are offline in the full CLI, MCP server and [indicators provider](modules.md). No background collector runs. Store a new capture when you need another observation. A saved file never changes in place.

Use [`select_source`](source-selection.md) to choose one source for a reporting period after checking the population, definitions and quality flags.

## Check for older copies

Start with the same `scope.json` as in [sample comparison](sample-comparison.md). Include the saved `catalog_id` and `directory_ids`. Directory evidence joins the catalog by exact host, dataset ID and access day. The `edition` field in `semantic_catalog` separates data, resource, metadata and other timestamps.

```bash
jq '. + {linked_only:true, limit:20}' scope.json |
  bin/civic -store "$store" audit_equivalence |
  jq '{counts:.summary.freshness, pairs:[.rows[]|{left,right,freshness}]}'

jq '. + {freshness_status:"potentially_stale", limit:20}' scope.json |
  bin/civic -store "$store" audit_equivalence
```

`freshness_status` implies `linked_only`. Summary counts precede status filters and pagination. Check `next_offset`. The direction comes from an explicit [publisher reference](sourcedir.md) even when the caller reverses the IDs. The current detector follows CKAN references to Generalitat datasets in saved metadata. A shared upstream, an overlapping title or a matching value alone cannot identify a downstream copy.

| Status | Evidence |
| --- | --- |
| `potentially_stale` | The latest plausible downstream resource update precedes the earliest plausible upstream data update. Hour bounds round outward. |
| `downstream_newer` | The downstream clock is strictly later. The copied values could still be older. |
| `same_timestamp` | Both timestamps have explicit zones and describe the same instant. |
| `unknown` | See `reason` for missing clocks, conflicting evidence, overlapping intervals, a resource mismatch or a circular reference. |

The scanner checks the selected CKAN resource ID and `last_modified` against Socrata `resource.data_updated_at`. It leaves processing and metadata dates separate. The two directory records must share an access day. For dates or times without an offset the comparison allows UTC offsets from −14 to +14 hours and includes the whole day when precision is a date. Impossible future dates receive no ranking. These are publisher clocks with different definitions. A changed upstream resource can contain edits outside the copied subset.

For a linked pair, [verify expanded values](sample-comparison.md) to add `freshness.value_evidence`. This remains separate from the timestamp status. If an earlier upstream edition exists, set `values.prior_upstream_sample_ids` to its ordered page IDs. Use the same upstream request URLs, page count, fields and quality policy. Both current sides must have the same access day, strictly later than the previous upstream data. Earlier metadata can differ. The 64 MiB audit budget includes all three windows.

Inspect `values.prior_upstream`. Only usable keys present in all three windows where the upstream value changed can distinguish editions. Counts separate matches to earlier values, current values and neither. `no_comparable_changes` cannot establish which edition the copy represents. An older match can also result from differences in scope, calculation or rounding.

## Verify the last reporting period

A publisher can link straight to the upstream API while serving older rows through its own search endpoint. For CKAN resources, `freshness.distribution_kind` describes the download URL stored in `resource.url`. The values are `upstream_api` for the explicitly linked dataset endpoint, `publisher_file` for the selected local download path and `unknown` otherwise. The optional `datastore_active` flag comes from the same directory entry. Check the actual download separately. An API route alone cannot establish that its filters match the indexed table.

Start with a [verified value comparison](sample-comparison.md) saved as `audit.json`. Set `period` to `year` on one key and optionally `month` on a second key. These keys apply to both sides. For an annual series already keyed on `any`, such as municipal electricity by sector, run the following command.

```bash
jq '(.values.keys[] | select(.left=="any")).period="year"' audit.json |
  bin/civic -store "$store" audit_equivalence |
  jq '.rows[] | {freshness, periods:.values.periods, comparison:.values.status}'
```

* The period check accepts four-digit years and calendar months 1–12. For a label field, supply a complete `month_ends` dictionary on the month key mapping exact labels to end months. For instance, `"abril-juny"` and `"gener-juny"` both end in June. They retain separate keys and contribute one distinct end month. No overlapping totals are added. Unmapped labels prevent a verdict. Year-only checks cannot detect a missing quarter in a shared year.
* `downstream_coverage_lag` requires complete saved windows from offset zero on the same access day, a direct link, valid unambiguous keys, a usable shared observation and a usable later upstream value. `keys_after_other_end` includes flagged or missing values. `usable_after_other_end` excludes them. The status describes the selected windows. Review geography, filtering and publication cadence before generalizing to the entire resource.
* `same_period_end` and `downstream_extends_further` describe only the end of the series. `unknown` includes a reason. Raw keys and exact comparisons are unchanged. Identifying which edition supplied older values requires the separate three-way check above.

When looking for previous editions, distinguish an archived data export from a metadata change, a revision number or a historical observation in today's response. [Socrata's archive guide](https://support.socrata.com/hc/en-us/articles/9486838238743-Introducing-Dataset-Archiving) describes its change log and export steps. [System timestamps](https://dev.socrata.com/docs/system-fields) describe surviving records. A bulk replacement can reset them together. Both references were checked on 2026-12-25.

## Compare publisher records

Use `list_directories` to find saved IDs. Pass one to 24 different `directory_ids` from the same directory URL and family in ascending access order. An optional exact `dataset_id` selects one record. With `changes_only:true`, unchanged timelines are omitted. Use `offset` and `limit` for pages of at most 20 records. Check `summary` for counts across the full selection.

```bash
jq -n --arg a "$first_directory" --arg b "$second_directory" \
  '{directory_ids:[$a,$b],changes_only:true}' |
  bin/civic -store "$store" source_history |
  jq '{summary, next_offset, rows:[.rows[] | {dataset_id,versions}]}'
```

Each position in `versions` corresponds to a directory receipt. `metadata_changed` compares the verified record hashes. `not_observed` and `newly_observed` refer to page membership. OpenDataSoft's `metas.default.records_count` supports a signed `published_count_change` when both observations have a count. These totals do not identify deleted or corrected rows.

## Track values across saved pages

The [FGC weather endpoint](https://dadesobertes.fgc.cat/api/explore/v2.1/catalog/datasets/meteo-tim/records?limit=5&offset=0) was checked on 2026-12-23 and 2026-12-25. For the two saved `capture_portal` receipts, compare current readings using the business unit and location as keys. This tracks changing conditions. To test revisions of a fixed historical observation, include the observation period in the key.

```bash
jq -n --arg first "$first_capture" --arg last "$last_capture" '
  {versions:[{capture_id:$first},{capture_id:$last}],
   values:{keys:["businessunit_id","name_ca"],
           field:"meteo_data_temperaturaactual_value",decimal:"dot"}}' |
  bin/civic -store "$store" source_history |
  jq '.rows[].versions[] | {access_date,status,window,coverage,delta}'
```

* Supply one to 16 versions in access order, with exactly one `capture_id`, `sample_ids` or `table_id` per version. Receipts on the same day follow the supplied order and are marked accordingly. Each transition compares adjacent versions. All data files are verified again. Repeating an ID or reversing access days fails.
* Supported portal queries cover CKAN DataStore, Socrata, OpenDataSoft records and DIBA CIDO. Each `sample_ids` array contains one to eight consecutive [expanded pages](sample-comparison.md) of one query on one day. The portal, dataset, resource, route and filters must match across versions. A changed limit, offset or projection gives `different_windows`. The keyed comparison remains partial. For [CSV and flat Parquet](modules.md#import-and-verify-a-local-table), the pinned dataset ID and full source URL must match. The input budget is 128 MiB with at most 200,000 rows when tracking keys.
* Omit `values` for receipt and row digests. Row digests include order and projection. An order change can alter the digest with zero numeric changes. A different digest does not identify the cause.
* `values` uses the exact same named field and one to five literal keys across versions. Check units, meaning and quality conventions first. No conversions, implicit padding, rounding, key normalization or averaging take place. Select `decimal` for text fractions. JSON numbers always use a decimal point. Up to four `flags` exclude rows with nonblank notes. Numeric sentinels still require operator review.
* `changed` and `unchanged` count usable common keys. `became_usable` and `became_unusable` track availability transitions. Duplicate keys and values unusable on both sides are excluded. `added` and `removed` describe observed window membership. Partial pages, changed windows or unkeyed rows cannot establish full release changes.
* `detail_limit` defaults to zero. For public aggregates, request up to 100 changes across the report. Values and signed deltas use exact rational strings in the published scale. Each key digest is SHA-256 over Go JSON encoding of the ordered array of key strings. Hashes are reproducible and do not provide anonymity. The full change digest covers all changed entries as JSON lines sorted by key digest, even when details are withheld.

For installed native snapshots see [diff_versions](versions.md). No tool infers that a publisher corrected a previous observation solely from a difference between two downloads.
