# Availability and join compatibility

`civic-scan` is a local operator command for a saved Catalonia census. `search_portal_catalog` reads its digest-addressed index through the regular CLI or MCP stdio server. Searches and joins run offline. The scanner is never callable over MCP.

Use [expanded coverage](expanded-coverage.md) to revisit every `space_time` candidate on a larger projected page, check the field choices and find matching windows within municipal boundaries. A catalogue suggestion alone only identifies compatible fields. Add `verify_matches:true` with `with_capture_id` to [check real matches on the current page](table-analytics.md#check-before-joining). The total still counts structural candidates. A hit without a measured match withholds the suggested join and retains the verification status.

The [combined directory](portal-directory.md) adds publisher catalogues, audited pages, Idescat tables and separately verified local sources. It uses the same search tool and has its own catalogue ID.

For all pairs at once, use [verify_catalog and read_catalog_matrix](scaling.md#verify-a-whole-catalog). The matrix keeps unmeasured checks separate from measured zero counts.

## Search an installed scan

Set `audit` to a private scan directory with a store and the receipt from `-index`. Run from the repository root with jq.

```sh
set -eo pipefail
audit=.local/portal-catalog
store="$audit/store"
id=$(jq -er .catalog_id "$audit/receipt.json")
jq -n --arg id "$id" '{catalog_id:$id,mode:"space_time",limit:3}' |
  bin/civic -store "$store" search_portal_catalog |
  jq '{total,catalog_stats,datasets:[.datasets[]|{title,portal,dataset_id,space,time}]}'
```

Filter by `portal`, `dataset_id`, `query` (title, identifier or field name), `status` or `mode`. Use `include_profile:true` to inspect declared and observed types, missing counts, rejected candidates and jointly usable rows. Use `include_attempts:true` for requests, access dates, source links, digests and failures. Follow `next_offset` with `offset`. Pages have 1–20 results and a 512 KiB response budget.

## Find and test a partner

The example uses a 1,000 m test radius for points. Choose the distance for your own question. To include polygons, omit `pair_radius_m`. If two point layers then require a radius, `needs_radius` is true and the executable request is withheld.

```sh
anchor=$(jq -n --arg id "$id" '{catalog_id:$id,portal:"generalitat",dataset_id:"2bwe-vgpr"}' |
  bin/civic -store "$store" search_portal_catalog | jq -er '.datasets[0].capture_id')
jq -n --arg id "$id" --arg anchor "$anchor"   '{catalog_id:$id,with_capture_id:$anchor,mode:"space_time",pair_radius_m:1000,limit:1}' |
  bin/civic -store "$store" search_portal_catalog |
  jq -ec '.datasets[0].suggestion.join' |
  bin/civic -store "$store" join_portals | jq '{total_pairs,result_sha256}'
```

| Mode | Automatic evidence required on each side |
|---|---|
| `time` | A usable calendar label or resolved instant. Use the finest common grain, without upsampling. |
| `space` | Coordinates for radius queries, or a polygon on at least one side for `intersects`. |
| `municipality` | Recognized INE or Idescat codes with usable values. |
| `space_time` | Both spatial and temporal keys on at least one common row in each sample. |
| `municipality_time` | Both municipality and time keys on at least one common row in each sample. |

Without an explicit mode, the suggested order is space with time, municipality with time, space, municipality, then time. A radius restricts the choice to point pairs. Omitting ambiguous and review-only fields is deliberate. Inspect them with `profile_portal`. The index counts distinct unordered pairs by publisher and dataset ID. Several modes can apply to one pair. This is structural compatibility only. Calendars, station meanings, boundary vintages, time ranges or locations may differ. Even an executable join can return zero rows.

## Rebuild or update

The input directory freezes the earlier census. Keep it private with the journal and store. It contains these inputs.

- `catalog.json` lists portal, dataset ID, title, URL and route. Metadata-only entries and Idescat tables requiring a separate territory selection are excluded. [Search verified Idescat cubes](idescat.md) with `search_idescat`. The original scan stays immutable and `civic-inventory` reconciles subsequent captures.
- `ckan/{aoc,barcelona,girona,reus}.json` are complete sorted `package_search` responses. `ckan/sources.json` maps those keys to URL, access date, bytes and SHA-256. Resource choice prioritizes active DataStore, small files inside budget, unknown size, then oversized files. Dates break size ties.
- `sources.json` records the ordered Generalitat catalogue requests and hashes of `raw/page-N.json`. They replace the older Generalitat slice. The three arrays of field names, types and labels stay aligned.
- `diba/store/portal-pages/` contains a verified DiBa query with its original DCAT response.

Build and inspect the plan first. Use a new private work directory. Only `-online` can send requests. Each run writes NDJSON attempts to stdout. Allow the sweep to finish before starting another against the same host. Use `-resume FILE` to skip completed probes and reissue transient failures after interruption. Preserve every journal in order.

```sh
go build -o bin/civic-scan ./cmd/civic-scan
umask 077
work=$(mktemp -d)
scan() { bin/civic-scan -input "$audit/input" -store "$work/store" "$@"; }
scan > "$work/plan.json"
jq 'group_by(.portal) | map({portal:.[0].portal,datasets:length})' "$work/plan.json"
scan -online > "$work/first.ndjson"
scan -online -resume "$work/first.ndjson" -retry alternate > "$work/next.ndjson"
cat "$work/first.ndjson" "$work/next.ndjson" > "$work/attempts.ndjson"
scan -resume "$work/attempts.ndjson" -index > "$work/receipt.json"
```

For an offline rebuild of an existing run, use `bin/civic-scan -input "$audit/input" -store "$store" -resume "$audit/journal.ndjson" -index | cmp - "$audit/receipt.json"`. An incomplete journal, unrecognized resource, changed receipt, missing capture or modified publisher file fails the build. `-portal` intentionally scopes a plan or index to one publisher. Each retry takes a prior journal and can be previewed without `-online`.

| Retry | Selection |
|---|---|
| `alternate` | Next untried resource of a dataset with no rows yet, including empty responses. |
| `smaller` | One row after a size limit. |
| `project` | Up to twelve scalar columns on oversized Socrata routes, or explicit comma-separated `-columns` for a single selected dataset. |
| `recheck` | Reissue unsuccessful requests, for instance after updating a parser. |

The scanner normally requests five rows. Socrata requests one extra row for pagination. Complete-file adapters may read an entire public file up to 8 MiB. Keep captures private, including unprojected values. Never treat a digest as publisher authentication. For normalized CKAN and Socrata metadata, the source receipt names the bulk response and `extract` identifies the exact adapted record used for replay. A successful capture verifies metadata and data. A failed observation records the checked route and reason. A failure cannot be replayed as evidence of current network availability.

- `sampled` means at least one valid row, including a possible smaller projection. The largest saved sample wins, with the latest winning ties.
- `empty` means at least one valid empty response and no valid nonempty sample.
- `blocked` means no valid result from the tried resources. Possible reasons include download limits, invalid files, authentication requirements and publisher failures.
- `source_checked_at` describes the chosen sample. `last_checked_at` and `last_code` describe the final attempt, which may concern a different resource.

## Publisher-specific behaviour

Observed 2026-12-23. [Barcelona](https://opendata-ajuntament.barcelona.cat/data/api/3/action/package_search?rows=1000&sort=name%20asc) probes start at least 2.15 seconds apart, [Reus](https://opendata.reus.cat/api/3/action/package_search?rows=1000&sort=name%20asc) at least 5.1 seconds apart. Other portals have at most two workers and a 350 ms interval. Rate limits and HTTP 503 responses trigger an additional cooldown. The operator should respect subsequent changes in publisher policies.

- Static file requests may follow one HTTPS redirect only for the identical [AOC](https://dadesobertes.seu-e.cat/api/3/action/package_search?rows=1000&sort=name%20asc) CSV path on `dadesobertes-etl.seu-e.cat` or a Barcelona resource download to the exact advertised filename under `/resources/bcn/`, `/resources/sedac/` or `/resources/auto/trimestral/` on the same host. Token-marked files, URL parameters, user information and second hops are excluded. `resolved_url` preserves the destination. Other redirects stay disabled.
- The [Barcelona charging](https://opendata-ajuntament.barcelona.cat/data/dataset/8cdafa08-d378-4bf1-aad4-fafffe815940), [staff selection](https://opendata-ajuntament.barcelona.cat/data/dataset/61736e58-fa50-48f1-812e-6bab525fc1d2) and [DUM](https://opendata-ajuntament.barcelona.cat/data/dataset/ee7ea708-d341-4f1c-bb2e-14199c197435) adapters recognize exact resource IDs for named arrays. Nested attributes remain nested. Envelope fields are excluded.
- [Girona](https://terra.girona.cat/opendata/api/3/action/package_search?rows=1000&sort=name%20asc) allows a single trailing blank header only if every data row has precisely the named fields. [DiBa](https://dadesobertes.diba.cat/data.json) distinguishes partial ArcGIS prefixes from complete tables and has a narrowly scoped multi-header particulate table reader.
- [Generalitat](https://analisi.transparenciacatalunya.cat/api/catalog/v1?domains=analisi.transparenciacatalunya.cat&only=datasets&limit=500&offset=0&order=dataset_id) calendar display types are normalized for inference. A scalar-only projection cannot supply evidence for excluded geometries.
