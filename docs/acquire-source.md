# Fetch missing samples and repeat source selection

Use `acquire_source` when [`find_source`](find-source.md) understands the question but lacks the observations to compare publishers. The full CLI and MCP stdio server expose it with `-online` and the built-in catalog. The offline tools, HTTP transport, universal host and custom packs cannot initiate this download.

## Before the first request

Set `store` to a private, writable collection with a [saved portal catalog and original page captures](catalog-expansion.md) plus [publisher directories](sourcedir.md) for the same catalog day. Expanded samples are optional. If needed, pin `catalog_id` and `directory_ids` as in `find_source`. An empty installation cannot establish publisher links.

Preview the exact first missing request for each candidate. This example compares the [Castelldefels municipal copy](https://dadesobertes.seu-e.cat/dataset/castelldefels-dades-d-incidents-operatius-gestionats-pel-cat112) and the [regional CAT112 series](https://analisi.transparenciacatalunya.cat/d/jq8m-d7cw), both accessed on 2026-12-25.

```sh
civic=bin/0.57.0-rc.1/civic
request='{"question":"CAT112 incidents in Castelldefels","max_pages":8}'
echo "$request" | jq -c '.dry_run = true' |
  "$civic" -store "$store" -online acquire_source |
  jq '{status, reasons, reused, requests: [.pages[] | {source_id, url}]}'
```

With `dry_run` the process reads local metadata and saved samples only. A `planned` response means the requests passed preflight. Later offsets depend on the actual replies. The portals receive adapter-generated public page requests, including any applicable municipality filter. The question stays local.

```sh
echo "$request" | "$civic" -store "$store" -online acquire_source >"$store/acquisition.json"
jq '{status, reasons, previous_status, fetched, installed, reused, selected_source_id,
     period: .result.selection.target_period, warnings: .result.warnings,
     pages: [.pages[] | {sample_id, rows, receipt}]}' "$store/acquisition.json"
```

An MCP client can send the same arguments to `acquire_source`. Use the source ID only when the outer status is `selected`. A `review_required` result can still contain verified observations, for example when some values are suppressed. Inspect `reasons`, `failure_code` and `result.selection.rows`. A complete saved comparison is reused, including decisions requiring review. This tool does not refresh completed queries or backfill missing historical periods.

## Check the catalog before downloading

```sh
echo '{"acquisition":"eligible","limit":5}' |
  "$civic" -store "$store" semantic_catalog |
  jq '{total, acquisition_inventory, next_offset,
       candidates: [.rows[] | {portal, title, acquisition}]}'
```

`acquisition_inventory` counts the entire pinned portal catalog before search filters. `eligible` screens saved column profiles. Use `excluded` for the other entries or `all` for both. Counts by measurement can overlap. A passing schema does not establish access, usable values, coverage for a particular place or a second comparable publisher. Run `acquire_source` with `dry_run` to verify the parent capture and inspect the planned URL.

## How candidates qualify

A directional publisher link can establish an original and its municipal copy. The tool also checks other sampled CKAN DataStore, Socrata and OpenDataSoft series. Simple numeric series need an identifiable unit, municipality, year and optionally month. Extra dimensions require an explicit projection. When a publisher returns full records, unreviewed columns block acquisition.

| Scope | Examples and checks |
| --- | --- |
| Municipal comparisons | Electricity and piped gas by sector, CAT112 incidents, contract counts and average monthly rent, waste per resident, vacant housing tax returns, disability statistics and school data. Preserve sector, exemption, school, published reporting label and observation flags where relevant. |
| Regional series by municipality | Housing starts and completions, retail, electricity generation and CAT112 operational calls. Use a published name in the preview or an explicit `place` from the installed Catalan packs. |
| Fixed geography | Barcelona neighbourhood statistics and budgets, Valencia incomes, Reus budgets and WiFi connections, Occitanie spa patients and Spanish electricity installations from CNMC. |
| Network totals | FGC carbon footprint and SNCF security staff. The network name identifies the coverage. A network total cannot answer a municipal question. |

The filter uses the exact observed municipality name, a published code or a registered pack identifier. Never pad a short code. Both publishers must agree on comparable keys. For school years use the starting year in the question. For rental data the original quarterly and cumulative labels remain distinct. The period and `min_usable_percent` pass through to [source selection](source-selection.md).

For example, the [municipal gas series](https://dadesobertes.seu-e.cat/dataset/santvicencdelshorts-consum-gas) and the [regional series](https://analisi.transparenciacatalunya.cat/d/qvqg-zag8) support a comparison. The [Barcelona density table](https://opendata-ajuntament.barcelona.cat/data/dataset/est-densitat) can supply verified observations on its own. All three were accessed on 2026-12-25.

```sh
echo '{"question":"Natural gas consumption by sector in Sant Vicenç dels Horts"}' |
  "$civic" -store "$store" -online acquire_source |
  jq '{status, selected_source_id, reasons, fetched, reused}'

echo '{"question":"Population density by neighborhood in Barcelona"}' |
  "$civic" -store "$store" -online acquire_source |
  jq '{status, reasons, standalone: (.standalone |
       {scope, unit, first_period, last_period, target_usable_keys, issues, sample_ids})}'
```

A single verified candidate returns `standalone` with the sample IDs, unit, exact scope and decoded key coverage. Its status stays `review_required` with `insufficient_saved_candidates`. A missing target period can have zero usable keys. Retain the report for the coverage details. A later call can reuse the saved pages. If the observations cannot be verified, the tool discards staged pages and reports the reason.


## Limits and replay

- One call allows 8 new pages by default, up to 16 with `max_pages`, and 8 pages per source including existing samples. Each page contains at most 500 projected rows. OpenDataSoft requires one complete page of at most 100 records. CKAN requires increasing native IDs and a consistent exact total. The accepted response bodies have a combined 16 MiB limit, checked after each bounded read. The call has a 90-second deadline.
- Only gaps in compatible queries from the current UTC day can be filled. Complete saved comparisons can be read offline. To acquire a fresh pair when an older partial query exists, use a separate store with the original catalog, captures and directories. Retain the old store.
- The combined inventory must fit the [discovery limits](find-source.md). The tool rehearses selection in a temporary directory, installs verified pages by non-overwriting hard links and repeats the offline check. A failed transfer or exhausted budget publishes no partial result. A failed final check rolls back links created by that call where ownership can be verified. Use one writer per store. Readers can observe individual file additions and interrupted processes can leave files behind.
- Same-day pagination cannot guarantee a point-in-time view of a changing portal. Check receipts, publisher dates and the reported key coverage. Linked copies share provenance.

`pages` describes attempted new requests. A receipt can reference a discarded temporary page. Check `installed` before using its ID. To reproduce the saved choice without network access, use the nested pinned request against the same unchanged collection.

```sh
jq -c '.result.request' "$store/acquisition.json" | "$civic" -store "$store" find_source
jq -ce '.result.selection.request // empty' "$store/acquisition.json" |
  "$civic" -store "$store" select_source
```

Run the second command only when `result.selection` is present. The two output digests should match `result.result_sha256` and `result.selection.result_sha256` respectively. The outer report records the work performed and changes on cache reuse.
