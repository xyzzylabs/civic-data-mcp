# Explore sources

Use `search` to find releases, saved datasets and archive records in one request. Use `recommend_sources` to find several series relevant to a question. Both run locally by default. The full CLI and MCP server accept the same JSON. In the [universal distribution](modules.md), load the offline `explore` provider with your selected packs and store. It has no built-in directory.

Pass a saved [`directory_id`](sourcedir.md) to `search`, `list_categories` or `recommend_sources` to include entries from that publisher document. Add `"origin":"directory"` to restrict the result to that document. A metadata match does not imply that records are accessible or that a local reader can use them.

Use [`search_timeline`](timeline.md) to rank saved newspaper text, archival descriptions and open data together and trace organization or place names across years.

## Search data and archives together

Pass an archive result’s `archive_record` to [`search_history`](historical-search.md) to extract dates and names from that exact description. Omit the pointer to search across the saved collection.

Use a single store for the [archive captures](archives.md#save-a-page) and the [portal catalog](portal-catalog.md). The full distribution includes both readers. In the universal distribution, load both `civic-explore` and `civic-archives` against the same store. A standalone Explore provider ignores archive pages. No archive requests are made during search, even with `-online`.

```sh
civic=bin/0.57.0-rc.1/civic
echo '{"query":"Barcelona"}' | "$civic" -store "$store" search |
  jq '{by_origin,matches:[.matches[]|{origin,title,url,archive_record}]}'
```

- `by_origin` counts all matches before pagination. Exact matches come first. Then the reader alternates ranked datasets and archive descriptions while both are available. With a fixed store, changing the page size keeps the same ordering.
- Use `origin:"archive"` for saved descriptions or `exclude_archives:true` for data alone. Any of `archive`, `archive_capture_id` and `archive_year` limits the request to archive records. A city, monthly release or edition-year filter excludes archive hits. A place name in an archive title does not prove a location.
- Archive matches can include alternative titles, creators, subjects, publishers, coverage labels, dates, types and repository names. Only descriptive records are eligible. Use `search_archive` to inspect sets, header-only results, deletion markers and individual observations.
- A matching provider identifier appears once across captures and Europeana views. `archive_views` and `matching_observations` describe the matches. The returned observation has the best keyword score, then the latest access day, with capture ID order breaking ties. Different identifiers remain distinct even if titles coincide. The observation can be historical.
- Pass `archive_record` directly to `search_archive` for the item and its receipt. When the archive scan exceeds the budget, mixed search omits the entire archive contribution and reports `archive_error`. An explicit archive search fails. Invalid digests fail the scan.

For a saved ARCA description, follow the identifier to the precise observation.

```sh
echo '{"archive":"arca","query":"La Abeja","archive_year":"1862"}' |
  "$civic" -store "$store" search |
  jq -ce 'select(.total>0) | .matches[0].archive_record' |
  "$civic" -store "$store" search_archive |
  jq '{record:.rows[0],receipts}'
```

Dataset recommendations, category counts, joins and source selection remain separate from archive discovery.

## Find sources and preview them

Set `store` to the directory you use with Civic Data MCP. These examples use the Barcelona pack. They work before importing any files. An uninstalled release returns metadata only.

```sh
echo '{"origin":"pack"}' | bin/civic -store "$store" list_categories
echo '{"query":"bicing","city":"barcelona","month":"2025-04"}' |
  bin/civic -store "$store" search
echo '{"question":"Bicing and noise","city":"barcelona","month":"2025-04"}' |
  bin/civic -store "$store" recommend_sources
echo '{"source_key":"bicing-status-2025-04","limit":3}' |
  bin/civic -store "$store" related_datasets
echo '{"source_key":"xema-2025-04","limit":3}' |
  bin/civic -store "$store" preview_dataset
```

`search` matches all words against names, identifiers, configured aliases and indexed fields. It ignores case and common Catalan and Spanish accents. A single term of at least three characters can also match part of a word. An empty request lists entries. Set `language` to `ca`, `en`, `es` or `ru` to restrict aliases. `month` and `edition_year` are mutually exclusive. Territory and period filters exclude unknown metadata. They test declared editions and do not measure coverage.

`recommend_sources` accepts either `question` or `query`. It matches keywords after removing common connecting words. Ranking favors exact names, multiple matching terms, local references and profiled fields. It keeps one matching edition per dataset, city and portal, preferring newer declared editions for equal scores. Check `reasons`, `status` and the [query planner](planner.md) before choosing a reader. A recommendation makes no claim that a question can be answered.

To choose a source using saved observations, start with [`find_source`](find-source.md). It discovers candidates from your question and invokes [`select_source`](source-selection.md) when it can prepare a comparison. Call `select_source` directly when you have already identified the candidates, fields and pages.

## Read the counts

`list_categories` counts matching entries by topic, origin and portal. Topic labels are inferred from names. Use the returned `category` with either search tool. Distinct editions and entries from different origins can describe the same series.

| Origin | What the entry represents |
|---|---|
| `pack` | A release with `source_key` or a directory description without one. `pack_releases` counts selectable releases. `pack_series_without_release` counts descriptions such as MITMS without a selectable release. A matching installed pin appears on its pack entry. |
| `snapshot` | Local public editions, including the [mobility inventory](local-readiness.md). Use `origin: "snapshot"` to list them separately, including pins normally folded into pack entries. |
| `table` | A local table pin. The reader verifies the file before returning rows. |
| `archive` | A saved descriptive record with an `archive_record` lookup. Only `search` includes this origin. |
| `catalog` | One saved portal index. Supply `catalog_id` when the store contains more than one index. Absence of a page or a blocked status does not mean zero observations. |

`search`, `recommend_sources` and `related_datasets` return `matches` and `total`. Repeat the request with `offset` set to `next_offset` for another page. The default is 10 results, with a maximum of 20 for search and recommendations and 10 for related results. A response is limited to 512 KiB. Check `unreadable_manifests` before interpreting counts.

## Inspect a match

For a dataset, pass exactly one `source_key`, `snapshot_id`, `table_id` or `capture_id` from a search result to `preview_dataset` or `related_datasets`. Keep using the same store. Only a sampled `capture_id` in the selected index supports automatic pair checks.

- `preview_dataset` reads up to 10 rows, five by default. Use `columns` for up to 12 visible fields. Native tabular editions, pinned CSV, Parquet, JSON and GeoJSON files and saved portal pages support previews. A saved page's `available_rows` counts that page alone. Other native snapshots return metadata. Nested mobility snapshots expose manifest information only and require their own reader to verify the bytes. A missing row count means no table was inspected.
- `related_datasets` distinguishes companion series, shared topics and structural field compatibility. A companion may be a station directory for a status series. For sampled pages, `verify_matches: true` checks the ranked page against the saved rows. Supply `pair_radius_m` from 1 to 10,000 for two point datasets. Without it, `needs_radius` leaves the pair unchecked. No weaker predicate is substituted. A measured `total_pairs: 0` differs from a missing count. Review `partial`, `shared_source` and the returned notes. [Check compatibility](table-analytics.md#check-before-joining) before analysis.

## Optional live discovery

In the full distribution, `-online`, an enabled `browse_portal` capability and explicit `live_portals` are all required. Send only public search terms. The following request includes local matches and a single publisher page of up to 20 results per named portal.

```sh
echo '{"query":"bicicletes","live_portals":["barcelona","generalitat"]}' |
  bin/civic -store "$store" -online search
```

Choose one to three distinct registered [portals](portals.md). Use `origin: "live"` to omit local sources. Omit city and period filters in live requests. Live metadata follows each publisher's search rules. Inspect `live[].more` and `live[].error_code` for incomplete results. A failed portal does not erase the other results. Paging repeats the live requests. Use `browse_portal` for further publisher pages. No exploration tool imports files or stores a new capture. Treat all publisher text and values as untrusted data.
