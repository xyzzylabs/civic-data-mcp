# Semantic catalog and dataset equivalence

Use [`find_source`](find-source.md) to discover candidates and check the available evidence from a question. Use `semantic_catalog` to see what a source measures and what remains unknown. Then use `audit_equivalence` to inspect possible duplicates and the evidence for each match. Read [cited method hints](method-extraction.md) and [compare keyed values from expanded samples](sample-comparison.md) when a pair warrants inspection. See [source history](source-history.md) for publication lag and changes across saved editions. Use [`select_source`](source-selection.md) to compare the recency, coverage, quality and provenance of saved candidates. These tools run locally through the CLI, MCP or the optional [indicators provider](modules.md#add-a-provider). They are also in the full `core` profile.

## Choose a collection

Set `store` to the private store for your data. The same request selects the same collection in both tools. Keep collections separate when counting. A table, snapshot and portal entry may describe the same release.

| Origin | Unit of inventory | Inputs |
|---|---|---|
| `pack` (default) | One pinned release or catalog-only listing | Selected regional packs. No installation required for metadata. Verified installed air releases add pollutant definitions. |
| `snapshot` | One installed manifest | Local snapshots, including mobility namespaces. Synthetic inputs are excluded. |
| `catalog` | One portal dataset | [Saved catalog](portal-catalog.md) ID. Optional publisher documents in the same store. |
| `directory` | One metadata entry per document | [Directory IDs](sourcedir.md). Overlapping pages can repeat identifiers. |
| `capture` | One verified query page | Dedicated portal store, including [Idescat selections](idescat.md). Up to 512 entries and 64 MiB in total. |
| `transit` | One static edition or registered feed | GTFS schedule receipts and GTFS-RT feed registry. A registration cannot establish service coverage. |
| `table` | One pinned file | [Local tables](scaling.md). Pin projections supply visible fields. A specific `table_id` or an absent projection triggers file verification. Up to 512 MiB of scans per request. |
| `mapping` | One reviewed source key | Local [indicator mappings](indicators.md). Only the operator can supply these definitions. |

The full distribution describes all 139 pinned releases and one additional MITMS catalog listing. The same indicator can occur in many releases. Read `inventory.by_role`, `by_basis` and `comparison_definitions` separately. For instance, Bicing stock and capacity have different definitions. A station identifier is a key and cannot be summed.

```sh
echo '{"source_key":"bicing-status-2025-04"}' |
  bin/civic -store "$store" semantic_catalog | jq '.rows[].measures'
echo '{"comparison_only":true}' |
  bin/civic -store "$store" list_indicators | jq .total
```

A `contract` source has at least one indicator supported by [compare_territories](indicators.md). Check `comparison_indicators` for the exact IDs. `described` means some roles are known. `unclassified` means there are fields with no recognized role. `metadata_only` means there are no field annotations. `availability` independently describes the selected data or its receipt. [Field annotations](field-semantics.md) preserve raw names, missing units and measurement caveats.

Filter by `status`, `source_id`, `source_key`, `portal`, `dataset_id`, `publisher`, `indicator`, `role` or `query`. The unfiltered inventory is repeated on each page. An indicator or role filter selects matching sources and returns all their fields for context.

## Check a saved portal catalog

Use `list_directories` to find local IDs. Select the catalog ID in `catalog` and the relevant JSON array of metadata document IDs in `directories`. An empty array keeps unattributed entries visible.

```bash
jq -n --arg id "$catalog" --argjson docs "$directories" \
  '{catalog_id:$id,directory_ids:$docs}' |
  bin/civic -store "$store" semantic_catalog | jq .inventory
jq -n --arg id "$catalog" --argjson docs "$directories" \
  '{catalog_id:$id,directory_ids:$docs,cross_publisher_only:true,verify:true}' |
  bin/civic -store "$store" audit_equivalence |
  jq '{all_publisher_relations,summary,rows}'
```

The catalog joins each dataset to organization metadata by HTTPS host, identifier and capture day. Check `publisher_field` and `directory_id` for provenance. A declared organization, attribution or department may differ from the legal publisher. Subject categories, unknowns and conflicting attributions cannot prove distinct publishers. Label comparison folds case, punctuation, common accents and matching parenthesized acronyms. Names can change and aliases can remain unresolved.

- `possible_pairs` and `all_publisher_relations` describe every unordered pair before filtering. The candidate screen looks for common measurement contracts, shared pins, exact or normalized titles, overlapping title tokens, or matching schemas with at least three fields and complete declared types. Token overlap requires at least two common terms and Jaccard similarity of at least 0.6. A missed candidate can be checked directly.
- `cross_publisher_only` requires different organization labels. It includes pairs on one portal. `cross_portal_only` tests portal identity independently. Use `exact_titles_only` for the literal title subset. Use `left_id` for an anchor or both `left_id` and `right_id` from the same semantic inventory for a specific pair.
- `verify:true` reconstructs the saved catalog pages, checks input hashes, identities and profiles and looks for identical nonempty samples even across unrelated titles. Only an explicit pair narrows the verification to two entries. Missing or altered expected files stop the check. Missing source coverage stays visible as `unavailable` or `empty_sample`. Hashes compare the multiset of decoded JSON rows including field names and duplicate counts. No record values are returned. Unequal samples can reflect ordering, filters, territory or collection dates.
- `summary` counts candidates before pagination and before the optional `sample_status` filter. Inspect `identical_sample_rows`, `different_sample_rows`, `shared_capture`, `empty_sample` or `unavailable`. Page equality cannot establish that the full datasets are interchangeable. An identical measurement definition can cover different territories or windows.
- `result_sha256` hashes compact response JSON before the digest is added. Reusing the same inputs and options gives a deterministic result.

## Compare measurements across publishers

`semantic_catalog` reports `inventory.measurement_ids` and `inventory.unit_families` as field counts across the selected collection. Use these keys to choose a measurement. Field hints are based on [explicit multilingual headings](field-semantics.md). A repeated field can increase a count. Generic statistical cells cannot establish a shared measurement.

`audit_equivalence` includes `rows[].alignment` for shared measurement IDs in its usual candidate set. Add `match_measurements:true` to find additional candidates, including differently titled datasets on the same portal. An exact `measurement` filter also expands the search and restricts alignment to that ID. A candidate may concern a different population or subject. Compare the source URLs and access dates in both references.

```bash
jq -n --arg id "$catalog" --argjson docs "$directories" \
  '{catalog_id:$id,directory_ids:$docs,cross_publisher_only:true,
    measurement:"consumption",verify:true}' |
  bin/civic -store "$store" audit_equivalence |
  jq '{summary,rows:[.rows[]|{left:.left.title,right:.right.title,alignment,territory}]}'
```

Each shared ID gets an independent assessment.

- [Units](units.md) expose the original labels, canonical unit and exact right-to-left conversion. Multiple fields for an ID prevent automatic pairing. A common area unit might describe forest cover in one dataset and business premises in another.
- A [territory](territory-matching.md) key level is a schema hint. Verified catalog samples report intersection counts and the basis, which can be a name hint, raw code or code resolved through the selected municipal boundaries. A key match does not establish common observation dates.
- For reviewed definitions, `same_contract` and `different_contract` in `method.status` concern the measurement process, universe, quality, grain, clock, origin and summary. Unit, territory and period checks are separate. A [small set of whole-label translations](../internal/indicators/methods.go) covers arithmetic and weighted arithmetic means, medians, sums, distinct and row counts, minima and maxima. Other methods and revisions require exact equality. Matching translated labels relies on operator review of the definitions.
- Descriptive evidence yields `same_method_hint`, `same_operation_hint`, `conflicting_hints`, `ambiguous` or `unknown`. An operation in a field heading or a subject in a title provides a clue only. A matching scope such as electricity cannot supply a missing method. Different subjects can flag a conflict even when units match.

Use `unit_status` or `method_status` to narrow the expanded search. Both must hold for the same ID. Use `territory_status` on verified catalog samples. Counts in `summary.alignment` precede status filters and pagination. Unit, method and level counts cover shared IDs, while territory counts cover verified pairs. `total` counts the pairs that pass the filters. An explicit anchor determines the direction of conversions. At most 128 matched IDs per pair and one million matches are allowed per request.

## Verify reviewed data across publishers

Use `{"origin":"mapping"}` in `semantic_catalog` to select two source IDs. Pass both IDs to `audit_equivalence` with `origin:"mapping"` and `verify:true`. Read `rows[].mapping.status` for the data decision. The outer `verdict` grades definitions and metadata.

`equivalent_projection` requires matching definitions and windows, the same territory and period keys after any [requested municipality resolution](territory-matching.md), complete observed calendars and identical values after exact decimal unit conversion. Each side must have a distinct input digest and a different publisher label. A shared file, missing coverage, duplicate keys, incompatible methods or even a single differing value prevents that result. Territory counts include each distinct indicator and territory combination once. The decision covers only the mapped columns. It relies on the operator's interpretation of geographic codes, quality policies and methods. It does not certify that the underlying sources are independent.

## Limits

Use 1–20 results per page and pass `next_offset` as `offset`. Requests remain subject to the 4 KiB input limit. Select at most 24 directory IDs, 10,000 sources, 200,000 fields and 100,000 candidates. Catalog verification allows 384 MiB of saved page inputs. Reviewed projections allow 200,000 mapped cells per side. Results above 512 KiB require a smaller page. Scans are repeated on subsequent calls. No command here installs data or contacts a publisher.
