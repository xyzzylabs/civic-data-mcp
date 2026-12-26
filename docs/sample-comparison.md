# Verify values from different publishers

Use this check to investigate a specific pair from the [semantic catalog](semantics.md). It works on saved pages. It counts exact numerical agreement without changing the reviewed definitions, publishing rows or assuming the publishers are independent.

Use [`select_source`](source-selection.md) to choose one source for a reporting period after checking the population, definitions and quality flags.

## Select the sources

Set `store` to the operator store. Save the `catalog_id` and optional `directory_ids` as a JSON object in `scope.json`. Inspect the sources and their [method evidence](method-extraction.md) first.

```bash
bin/civic -store "$store" semantic_catalog <scope.json |
  jq '.rows[] | {source_id,capture_id,dataset_id,publisher,measures,documentation}'

jq '. + {linked_only:true}' scope.json |
  bin/civic -store "$store" audit_equivalence |
  jq '.rows[] | {left,right,documentation}'
```

`linked_only` requires directory evidence for a direct reference. It can find datasets even when the titles differ. A shared reference between two other publishers appears as `shared_reference` on otherwise selected candidates. The current link recognizer handles explicit [CKAN references to Generalitat datasets](sourcedir.md). A missing reference tells you little about independence.

## Acquire one page per source

Use the full distribution's operator command. Set `capture` to the original `capture_id` from a sampled catalog entry. Choose the published column names, an exact filter where needed and a limit. The preview is offline. Inspect the request and URL before enabling a public read.

```bash
go build -o bin/civic-expand ./cmd/civic-expand
bin/civic-expand -store "$store" -capture-id "$capture" <page.json
bin/civic-expand -store "$store" -capture-id "$capture" -online <page.json >receipt.json
```

For the [ICAEN electricity series](https://analisi.transparenciacatalunya.cat/d/8idm-becu), the following projection selects Sant Vicenç dels Horts. Its [municipal counterpart](https://dadesobertes.seu-e.cat/dataset/santvicencdelshorts-consum-energia) uses the same fields. The municipal resource already covers this town. Omit `filters` there. These projections were checked on 2026-12-25 against catalog metadata accessed on 2026-12-23.

```json
{
  "columns": ["cdmun", "any", "codi_sector", "consum_kwh", "observacions", "municipi", "descripcio_sector"],
  "filters": {"cdmun": "08263"},
  "limit": 120
}
```

Start from an unfiltered first-page catalog capture on a supported Socrata or CKAN DataStore route. Use 1–12 projected fields, up to 6 exact filters, a limit of 1–500 and an offset of 0–10,000. Include Socrata filter fields in the projection. Requests are limited to 16 KiB. No custom URL or expression is accepted. A provider can return extra fields in the raw response. Keep this store private. An empty page has a receipt and no `sample_id`. When `more` is true, request the next offset by adding the limit. Pages may change between requests.

## Verify counts and reporting periods

Use `values.integer_counts:true` only for `reported_incidents` or `dwellings` after confirming the counting unit in both publisher definitions. The field name alone is insufficient. For example, the [Catalan rent series](https://analisi.transparenciacatalunya.cat/d/qww9-bvhh) defines `habitatges` as registered rental contracts. This mode requires nonnegative integers and refuses conflicting units and `decimal`. It leaves the semantic catalog unchanged.

A side may set `integer_grouping` to `dot` or `comma` for text counts with groups of three digits. The [Castelldefels DataStore](https://dadesobertes.seu-e.cat/dataset/castelldefels-dades-d-incidents-operatius-gestionats-pel-cat112) uses `1.023` for an incident count reported as `1023` by [CAT112](https://analisi.transparenciacatalunya.cat/d/jq8m-d7cw). With explicit dot grouping these match. JSON fractional numbers, malformed groups and mixed separators stay invalid in count mode. These publisher definitions and rows were checked on 2026-12-25.

To check later periods even when all shared values agree, mark the [period components of the observation key](source-history.md#verify-the-last-reporting-period).

## Check an earlier upstream edition

For directly linked sources, `freshness` reports publisher clock evidence separately from `values`. Supply `values.prior_upstream_sample_ids` to test which changed upstream values the copy matches. See [eligibility and interpretation](source-history.md#check-for-older-copies).

## Compare saved pages

Choose the full observation key, including every relevant subgroup and period. Review field descriptions, code systems, quality flags and the meaning of absent values first. Set `left` and `right` to the municipal and regional `source_id` respectively. Save the two expansion receipts as `local.json` and `region.json`.

```bash
jq -n --slurpfile scope scope.json --slurpfile a local.json --slurpfile b region.json \
  --arg l "$left" --arg r "$right" '
  $scope[0] + {left_id:$l, right_id:$r, verify:true, measurement:"consumption",
    values:{
      left:{sample_ids:[$a[0].sample_id],decimal:"dot",flags:["observacions"]},
      right:{sample_ids:[$b[0].sample_id],decimal:"dot",flags:["observacions"]},
      keys:[{left:"cdmun",right:"cdmun"},{left:"any",right:"any"},
            {left:"codi_sector",right:"codi_sector"}]
    }}' >audit.json
bin/civic -store "$store" audit_equivalence <audit.json |
  jq '.rows[0] | {documentation, alignment, values}'
```

The same `audit.json` works as MCP arguments. The full server and the [indicators provider](modules.md) read local receipts without network access.

* Provide one to eight consecutive `sample_ids` per side, within 64 MiB combined. Every page must match its original metadata receipt, dataset, resource and mode. Each side needs the same projection, filters, limit and access date throughout. Data dates may differ from the metadata date. Check both page receipts.
* Use one to five exact field pairs. String and JSON number keys compare by text. Leading zeroes matter. Use `municipality:true` on one key pair and supply `territory_table_ids` to [resolve municipal codes](territory-matching.md). Unknown or colliding aliases stop the check. Other keys stay literal.
* A unique field with the requested measurement ID is selected automatically. Use `field` on a side to disambiguate. [Unit conversion](units.md) uses exact rational arithmetic. Text fractions require `decimal:"dot"` or `decimal:"comma"`. Fractional values do not accept grouping. Scientific notation, unsupported units and rounding tolerances are outside this check.
* Name up to four projected `flags` per side. Any nonblank flag, including a zero flag, excludes the row. This is conservative for fields containing explanatory notes. Missing flag cells behave like blank ones. The operator must identify suppression conventions. Numeric sentinels outside a flag field are ordinary numbers.
* Read `values` for the expanded windows. The sibling `sample` and `territory` still describe the original catalog captures. Counts of flagged, missing and invalid numbers are mutually exclusive per side. Key quality is separate. Duplicate keys on either side exclude the entire common key. No averaging or filling is performed.
* `equal_in_samples` requires complete one-to-one agreement across the supplied windows with no pagination signal. `equal_on_subset` means only a subset could be checked or more pages may exist. `differences` takes precedence whenever any checked value differs. `no_common_keys` and `no_usable_values` give no evidence of agreement. A complete filtered query still covers only that selection.
