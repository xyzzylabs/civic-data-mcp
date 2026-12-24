# Combined source directory

Use `search_portal_catalog` to search one verified directory by publisher, dataset ID, title or observed field name. Results identify a specific page, an independently verified local edition, or the remaining access gap. The CLI and MCP stdio server read the same catalogue ID. The original [compatibility scan](portal-catalog.md) keeps its own ID and store.

## Search and replay

From the checkout, set `audit` to a private directory built as below. The operator's captures are excluded from Git.

```sh
set -eo pipefail
audit=.local/portal-expansion
id=$(jq -er .combined_catalog.catalog_id "$audit/inventory.json")
jq -n --arg id "$id" '{catalog_id:$id,portal:"fgc",query:"gtfs_stops",status:"sampled",limit:1}' |
  bin/civic -store "$audit/store" search_portal_catalog |
  jq -ec '.datasets[0] | {capture_id}' |
  bin/civic -store "$audit/store" replay_portal |
  jq '{total,more,first:.rows[0],sources}'
```

Filter by `mode` or pass `with_capture_id` to find [join candidates](portal-catalog.md#find-and-test-a-partner). Set `include_profile` or `include_attempts` for details. Compatibility covers the sampled page. Verify the proposed join and inspect its exclusions. A page may be filtered, projected, incomplete or from a different period than another sample. Publisher text is untrusted.

| Status | Evidence |
|---|---|
| `sampled` | A verified nonempty capture in the combined store |
| `local_rows` | A separately verified `snapshot_id` or `table_id` in an input store, with no nonempty portal capture selected |
| `empty` | The selected query succeeded with zero rows |
| `blocked` | The attempted routes did not yield a verified page |
| `metadata_only` | No supported route in the catalogue unless another audit supplies evidence |
| `unscanned`, `requires_territory`, `outside_catalogues` | No row evidence for this identity in the supplied stores |

A publisher and dataset ID form one key. Multiple filters, resources, years, scopes or releases of that key count once. Distinct upstream IDs can cover similar material. The directory preserves the original sweep's attempts. A later successful audit can override an earlier failure for availability. Look for `profile_source: "replay"` and the selected capture's `access_date` in those cases. A metadata listing never establishes row access.

## Railway update

The [GTFS Realtime run](gtfs-rt.md) on 2026-12-23 added rows for five Renfe datasets and replaced three FGC file pointers with decoded samples. The updated index covers 3,694 of 3,977 identities with rows, including 42 of 44 at Renfe and 49 of 50 at FGC. It retains 37 valid empty results, 67 blocked datasets and 179 metadata-only datasets. The table below describes the earlier directory, which still replays separately.

To include the saved feeds in the build below, add `-portal-audit .local/gtfs-rt/store/portal-pages` and choose a fresh output directory. Set `audit=.local/gtfs-rt/catalog` to search the updated index. The index selects one decoded capture per dataset, preferring the latest feed timestamp and then Protobuf for a tie. Inspect `realtime` for whole-feed statistics and `rows` for the number of records in the sampled page.

## Scope of the original local verification

Accessed 2026-12-23. See [publisher links and limits](portals.md) and [national series](national-portals.md). This run includes 17 live portal adapters. The local inventory also includes six identities from four publishers available through other tools.

| Publisher group | Identities | With rows | Valid empty | Blocked | Metadata only |
|---|---:|---:|---:|---:|---:|
| Original seven portals and six other local identities | 3,007 | 2,784 | 31 | 51 | 141 |
| FGC | 50 | 49 | 0 | 0 | 1 |
| Renfe | 44 | 37 | 0 | 0 | 7 |
| CNMC | 208 | 206 | 0 | 0 | 2 |
| INE, REData, SEPE, MITECO | 29 | 29 | 0 | 0 | 0 |
| Valencia | 266 | 234 | 3 | 3 | 26 |
| Occitanie | 207 | 189 | 3 | 13 | 2 |
| SNCF | 166 | 161 | 0 | 0 | 5 |
| Total | 3,977 | 3,689 | 37 | 67 | 184 |

The 3,689 include 3,679 nonempty portal captures and ten table or snapshot identities. The earlier 206 gaps were reviewed against source metadata and previous attempts. Targeted HTTP checks covered 36 of those identities. Eleven AOC datasets and three Diputació de Barcelona datasets gained nonempty pages. The remaining 192 comprise 51 blocked and 141 metadata-only identities. Availability describes the observations at the recorded dates. The expanded directory includes national and French material. Counts do not measure Catalonia-only coverage.

## Check a single publisher

```sh
dir=$(mktemp -d)
bin/civic-discover -dir "$dir" -portal fgc -online -download > "$dir/fgc-seeds.ndjson"
bin/civic-discover -dir "$dir" -portal fgc -online -sample -retry > "$dir/fgc-attempts.ndjson"
bin/civic-discover -dir "$dir" -portal fgc | cmp - "$dir/fgc-seeds.ndjson"
```

For the six bulk catalogues (`renfe cnmc valencia fgc occitanie sncf`), use a fresh directory or a new publisher name for each download. A source receipt records each exact URL, UTC access date, byte length and SHA-256. Reading the directory checks the digests, membership, pagination and counts. Use `-sample` only with explicit `-online`. It writes one JSONL journal to standard output and captures to `DIR/store`, spaces reads by one second per process and stops on a rate limit. `-retry` allows up to two alternative resources or smaller projections. Use one process per publisher. Keep every attempt, including failures, in `<portal>-attempts.ndjson`.

`ine ree sepe miteco` use a curated registry. Omit `-download` for these. Add their capture directories with `-portal-audit`. Unqueried catalogue entries remain visible. Exact historical replay requires the original bytes and journals. A later download can return a different release.

## Build the combined catalogue offline

The example uses a previously saved [scan](portal-catalog.md), [reviewed releases](packs.md), extra local captures and the publisher directories used in this audit. `-from` is required. Omit missing optional stores and adjust the other paths for your own installation. The discovery directory contains the six sets of manifests and journals, with their captures in `discovery/store`. Supply a separate empty output store to keep the original audit immutable.

```sh
set -eo pipefail
audit=.local/portal-expansion
out=$(mktemp -d)
bin/civic-inventory -from .local/portal-catalog \
  -packs-store "$HOME/Library/Caches/civic-data-mcp" \
  -portal-audit .local/portals-audit -portal-audit .local/portal-joins \
  -portal-audit .local/bulk-joins -portal-audit .local/idescat-coverage/store/portal-pages \
  -portal-audit "$audit/recovery/store/portal-pages" \
  -portal-audit "$audit/national/store/portal-pages" \
  -portal-audit "$audit/sepe/store/portal-pages" \
  -discovery "$audit/discovery" -index-store "$out/store" > "$out/inventory.json"
jq '{combined_catalog,totals}' "$out/inventory.json"
```

`catalog_id` remains the historical scan receipt. Use `combined_catalog.catalog_id` for the combined store. Historical `scan_status` and totals by scan status describe the original probe routes. `combined_catalog.stats.status` counts current evidence across all supplied stores. The index includes one selected replay page for each sampled or empty identity. Snapshot and table references point to their separate input stores. Keep these files private. A replay can include full publisher files.

## Municipal labour example

The 2025 SEPE files cover [registered unemployment](https://datos.gob.es/es/catalogo/ea0041513-paro-registrado-por-municipio), [contracts](https://datos.gob.es/es/catalogo/ea0041513-contratos-registrados-por-municipio) and [jobseekers](https://datos.gob.es/es/catalogo/ea0041513-demandantes-de-empleo-por-municipio). Links accessed 2026-12-23. The annual municipal adapter streams at most 100,000 rows with up to 24 fields. It validates each record and retains only a page of matching rows. Keep suppression values such as `<5` as text. Use a five-digit INE code including leading zeroes.

```sh
echo '{"portal":"sepe","dataset_id":"paro","filters":{"month":"2025-04","municipality_code":"08019"}}' |
  bin/civic -store "$audit/store" -online query_portal |
  jq '.rows[0] | {month,municipality_code,municipality,total}'
```

The captured Barcelona row gives 62,757 registered unemployed in April 2025. Contracts (57,916) are events, and jobseekers (90,377) use a different population. These totals have distinct meanings. The municipal join supports Catalan codes. The feed covers Spain.
