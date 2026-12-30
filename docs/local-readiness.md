# Local discovery and verification

For a provider-free deployment use the [universal build](modules.md). For independent readers, [choose domain executables](modules.md#domain-providers). The [universal planner and diagnostics](modules.md#upgrade-from-0330) use only operations routed to their store. The profiles below apply to the full distribution.

## Start with a small tool list

The default profile is `all`. Use the same `-profile` value for the CLI and the stdio process. The counts below use the built-in catalog. Adding `-online` enables [sample acquisition](acquire-source.md), [archive capture](archives.md), [publisher OCR capture](newspapers.md) and [Catalan press search](catalan-press.md) in every profile. A custom `-pack` limits online tools to `prepare_dataset`.

| Profile | Offline | With `-online` | Scope |
|---|---:|---:|---|
| core | 40 | 58 | [Resource verification and annual joins](resources.md), [Unified search and recommendations](explore.md), [API discovery](sourcedir.md), [public archives](archives.md), [newspapers](newspapers.md), [historical search](historical-search.md), [cross-year links](timeline.md), [archive images](archive-images.md), [visual source packages](source-packages.md), [direct archive permissions](archive-permissions.md), [event sources](events.md), [sample inspection](inspect-sample.md), [semantic catalog and equivalence](semantics.md), [source history](source-history.md), [source discovery from a question](find-source.md), [source selection](source-selection.md), [indicator definitions and matching](indicators.md), [planning and answers](workflows.md), table access, [catalog matrices](scaling.md#verify-a-whole-catalog), coverage, evidence and diagnostics |
| geo | 75 | 97 | Core plus [orthophotos](orthophotos.md), [cadastre](cadastre.md), [routing](transportnet.md), territory comparisons, factor analysis, previews, related sources, [statistics](analytics.md), places, mapping, time and space joins, weather, [table analytics](table-analytics.md), [catalog expansion](catalog-expansion.md) and [join quality](join-quality.md) |
| transport | 54 | 74 | Core plus mobility, traffic, gauges, railway tools and [transit accessibility](transportnet.md) |
| research | 67 | 88 | Core plus [orthophotos](orthophotos.md), [cadastre](cadastre.md), previews, related sources, [statistics](analytics.md), measurement queries, [territory comparisons](indicators.md), [factor analysis](factors.md), research readers, [table analytics](table-analytics.md), [catalog expansion](catalog-expansion.md) and [join quality](join-quality.md) |
| all | 89 | 113 | Union of the four profiles |

Profiles narrow tool discovery and direct dispatch. An evidence lookup can still reconstruct a receipt from another profile in the same store. Use separate stores and OS permissions for isolation. Operator commands such as import and replay remain separate CLI operations.

With Go modules already cached, run from the project root. Choose a fresh output directory to keep the current binaries intact.

```sh
bash scripts/build_local.sh bin/0.57.0
bin/0.57.0/civic version
bin/0.57.0/civic-data-mcp -version
bin/0.57.0/civic -profile transport schemas | jq 'map(.name)'
```

The build script runs offline. For the full CLI and server it pins a source fingerprint over production Go files, pack JSON, reviewed street names, HTML assets and Go module files. It excludes tests, local data and documentation. Direct builds can omit the fingerprint. Version commands also report the toolchain, executable SHA-256 and available Git metadata. Rebuilt binaries with different toolchains may have different hashes.

## Inspect the store

Set `store` to the parent of the snapshot directories. Keep that path private.

```sh
civic=bin/0.57.0/civic
echo '{}' | "$civic" -store "$store" doctor
echo '{"namespace":"traffic","month":"2024-10","road_clock":"Europe/Madrid","verify":true}' |
  "$civic" -store "$store" -profile transport doctor |
  jq '{status,total,checks:[.checks[]|{status,access,counts,error}]}'
```

- The configuration includes the selected tools, registry and schema hashes, and the build identity shared by both transports. The schema digest covers compact Go JSON before pretty printing. No store path is returned.
- `doctor` inspects root snapshots and the `flows`, `traffic` and `gauges` subdirectories. Portal captures, rail history and research stores retain their specialized readers. At most 4,096 entries are considered per directory. Pages contain 1–20 checks. Follow `next_offset` with `offset` in a stable store.
- The default check verifies descriptors, expected files and sizes. It exposes dependencies and incomplete releases. `verify:true` also verifies the inputs on that page, invoking the available readers when the request is sufficiently specified. References and blocked table snapshots receive digest checks. A blocked status still requires follow-up. File or version errors appear per check.
- `verified` applies only to the returned page and its declared scope. Inspect the counters to assess coverage. A traffic hour with a single current observation counts as present. A month filter excludes standalone traffic reference rows and checks them through the selected reader. A missing month returns an empty page. Invalid descriptors whose month is unknown remain visible.
- `no_rows_hours`, `no_current_hours` and `ambiguous_local_hours` distinguish absent reports, unusable reports and unresolved clock folds. Missing reason keys mean zero hours of that type. Keep code zero, a reported numeric zero, unavailable values, excluded districts and unreported cells separate. Withheld demographic labels do not imply a missing trip weight.

## From a question to a verified page

The following example assumes a prepared [monthly store](barcelona-traffic.md#may-through-december-2024). Accept the clock assumption only when it is appropriate for the question.

```sh
set -eu
civic=bin/0.57.0/civic
plan=$(echo '{"question":"TRAMS Barcelona 2024-10","road_clock":"Europe/Madrid"}' |
  "$civic" -profile transport -store "$store" plan_query)
echo "$plan" | jq -e '.status == "ready" and .tool == "read_traffic"'
answer=$(echo "$plan" | jq -c '.mobility_arguments' |
  "$civic" -profile transport -store "$store" read_traffic)
echo "$answer" | jq '{month,current_hours,missing_hours,gaps}'
echo "$answer" | jq '{evidence_id}' | "$civic" -store "$store" get_evidence |
  jq '{snapshot_id,result_sha256}'
```

The MCP client can send the same arguments to `plan_query`, then pass `mobility_arguments` to the named tool. Run `bin/0.57.0/civic-data-mcp -store "$store" -profile transport` to start the server.

`search_datasets` can also return an edition with an `access` object. Inspect the scope, clock and any `requires` entries before using its arguments. Reference-only editions have an empty tool. Root editions continue to work with `describe_dataset`. For duplicate reference files, a unique matching capture date disambiguates the revision. The reader still validates the file and dictionary. A capture date cannot establish historical geometry validity.

Use [pack profiles](packs.md#add-a-local-table-without-go) for additional local files, [planning](planner.md) for aliases and period selection, and [portable replay](replay.md#mobility-replay) to rebuild a query in a new store. Keep raw archives and replay bundles private.
