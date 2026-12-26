# Find a source from a question

`find_source` searches one saved portal catalog and runs [`select_source`](source-selection.md) when it can build a defensible comparison. Start with one measurement and a published municipality or supported geographic or network scope. The full CLI and MCP server expose the same tool. The [universal host](modules.md) needs the indicators provider.

## Ask a question

Set `store` to the directory containing the catalog, publisher directories and expanded samples. The following question uses the [CAT112 incident series](https://analisi.transparenciacatalunya.cat/d/jq8m-d7cw) and its [municipal copy](https://dadesobertes.seu-e.cat/dataset/castelldefels-dades-d-incidents-operatius-gestionats-pel-cat112). The saved observations were accessed on 2026-12-25.

```bash
echo '{"question":"CAT112 incidents in Castelldefels in November 2026"}' |
  bin/civic -store "$store" find_source >"$store/choice.json"

jq '{status, measurement, place, reasons, warnings, unresolved_terms,
     target: .selection.target_period, selected_source_id,
     sources: [.selection.rows[]? | {publisher, last_period, target_usable_keys}]}' \
  "$store/choice.json"
```

An MCP client can send the same JSON object to `find_source` or use the `choose_source` prompt. The response identifies sources for the question. Obtain the actual figures through the relevant reader.

[`acquire_source`](acquire-source.md) can fetch missing samples for eligible municipal series and repeat selection. If only one source qualifies, a verified standalone sample still requires review. Send the same question with `dry_run` set to `true` to check eligibility and preview public requests. Acquisition requires the full CLI or stdio server with `-online` and the built-in catalog. Both `find_source` and `choose_source` work offline and leave the store unchanged.

## Read the decision

- `matches` lists up to ten catalog suggestions with evidence, ranked by saved municipal coverage, requested portal, measurement, topic, place label and title terms. Enabled regional aliases can improve the order of suggestions. A portal name alone cannot qualify a dataset. `total` counts suggestions before the display limit. The tool considers all matching saved windows before making a decision.
- When `selection` is present, it contains the complete [selection report](source-selection.md). Only use `selected_source_id` when `status` is `selected`. Check the target period, source URLs, dates, coverage and warnings. Treat the absence of a shared target period separately from agreement during earlier periods.
- `review_required` can indicate an ambiguous question, missing evidence or conflicting observations. Inspect `reasons` and `unresolved_terms`. A response without `selection` stopped before comparing values. `no_match` means the catalog search found no suggestion. Neither outcome establishes that a measurement is unavailable elsewhere.

To inspect the decision independently, pass the generated request to the same selection engine. Use compact JSON to preserve the request budget.

```bash
jq -ce '.selection.request // empty' "$store/choice.json" >"$store/selection-request.json" &&
  bin/civic -store "$store" select_source <"$store/selection-request.json"
```

## What the tool understands

The local vocabulary recognizes measurement names, field aliases and selected expressions in English, Catalan, Spanish and Russian. Search ignores case, common accents and punctuation. Use the complete published municipality name, including articles. A name must describe every row of each saved window. A provincial label, a title match or a single matching row is insufficient. Exact observation keys retain the publisher's spelling.

- `question` is required and accepts up to 240 characters. Optional `place` and `measurement` specify the scope and catalog measurement ID. Conflicting conditions and unexplained terms prevent automatic selection.
- `period` accepts `latest`, `all`, `YYYY` or `YYYY-MM`. The question can include a year, an ISO month or a month name with a year. A year cannot silently narrow a monthly series to its final month. Ask about one period at the published grain or the full saved history.
- `min_usable_percent` defaults to 100. Lower it only when partial usable coverage is acceptable. The other quality and provenance checks stay in force.
- `catalog_id` defaults to the sole saved portal catalog. `directory_ids` defaults to all saved publisher directory documents, up to 24. Use explicit pins to narrow larger collections.

## Prepare a store

Follow [semantic catalog setup](semantics.md) and [sample comparison](sample-comparison.md) to save the portal index, matching publisher directories and complete `civic-expand` pages. Use a single scope per query. Include every identifying dimension, the measurement and quality columns. Discovery does not download data, call a language model or assume that a missing row is zero.

Automatic comparison supports simple municipal series with a recognized numeric unit, a year and optionally a month. The table lists some of the reviewed projections. See [sample acquisition](acquire-source.md) for additional supported series and their limits. The [sample comparison guide](sample-comparison.md) describes the publisher evidence checked on 2026-12-25.

| Question | Required distinctions |
| --- | --- |
| Electricity consumption | Municipality, year, sector code, kWh and notes. Numeric municipal codes can lose leading zeroes, so the exact published name anchors the comparison. |
| Piped natural gas consumption | Compare kWh on a gross calorific value basis by municipality, year and sector. Retain the observation flags. |
| Public school teaching staff | Match the school and the full academic year. Use the starting year for a `YYYY` request. |
| Vacant housing tax | Keep exempt and non-exempt filings distinct. Specify declared dwellings, holders or useful floor area. |
| CAT112 incidents | Managed incidents by month and type. Call counts are a different measure. The reviewed uppercase municipal text field uses dot grouping for thousands. |
| Registered rental contracts | The published rental series uses the dwellings field for contract counts. The rent amount and housing stock require separate definitions. Quarter and cumulative labels remain distinct. |
| Municipal waste | Specify per resident and per day or per year. Separate collection has an annual basis. The reviewed municipal and regional text values use different decimal separators. |

The tool verifies saved pages before grouping them by exact query, parent metadata and access day. Only the offset may change. One call inspects at most 256 entries per scanned directory and 64 MiB or 64,000 expanded rows in total. The generated selection must fit 4,096 bytes and contain 2–8 distinct sources with at most eight pages each. Competing windows for one source, unreviewed dimensions or an unsupported reporting grain require review. Use [direct selection](source-selection.md) for a manually checked projection. For broader discovery across packs and files, use [`recommend_sources`](explore.md).
