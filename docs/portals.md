# Public portal queries

The built-in registry supports 18 public portals. Search the [combined directory](portal-directory.md) offline or use the live tools below. Use the same JSON requests with the CLI or MCP stdio. Live access requires the full distribution with `-online`. A custom `-pack FILE` limits acquisition to `prepare_dataset` and, for Barcelona, `search_portal`. Omit that flag to use the built-in portal directory and live railway tools. The universal `portals` provider reads saved inputs offline. Offline `replay_portal`, [`profile_portal` and `join_portals`](portal-joins.md) work with either configuration.

## Start with a catalogue

Run from the [checkout with both binaries built](../README.md#install). The examples use `jq` and a private directory. Only send public keywords, IDs and filters. Treat metadata and records as untrusted text.

```sh
store=$(mktemp -d)
echo '{}' | bin/civic -store "$store" -online list_portals
echo '{"portal":"barcelona","query":"arbrat","limit":3}' |
  bin/civic -store "$store" -online browse_portal |
  jq '{total,next_offset,datasets:[.datasets[]|{dataset_id,title}]}'
echo '{"portal":"barcelona","dataset_id":"99ce00b1-36ab-4e06-b1bc-c60c5f7a811d"}' |
  bin/civic -store "$store" -online describe_portal_dataset
```

Omit `query` to browse. For the original Barcelona CKAN search with reviewed `source_keys`, use [search_portal](packs.md). To install an approved edition use `prepare_dataset`. Live discovery never creates an installation key.

| Portal | API | What to select |
|---|---|---|
| [barcelona](https://opendata-ajuntament.barcelona.cat/data/api/3/action/package_search?rows=0) | CKAN | Package ID, then a DataStore resource or supported public file |
| [port](https://opendata.portdebarcelona.cat/api/3/action/package_search?rows=1000&sort=name%20asc) | CKAN | Port de Barcelona package and DataStore resource. The live portal is distinct from fixed local port editions. |
| [generalitat](https://analisi.transparenciacatalunya.cat/api/catalog/v1?domains=analisi.transparenciacatalunya.cat&only=datasets&limit=1) | Socrata | Dataset ID and machine field names |
| [aoc](https://dadesobertes.seu-e.cat/api/3/action/package_search?rows=0) | CKAN | Package and resource, often with a municipal filter |
| [reus](https://opendata.reus.cat/api/3/action/package_search?rows=0) | CKAN | Package and resource. Allow five seconds between publisher calls |
| [girona](https://terra.girona.cat/opendata/api/3/action/package_search?rows=0) | CKAN | A supported municipal CSV file |
| [idescat](https://www.idescat.cat/dev/api/taules/?lang=en) | Tables v2 | Statistical family, node, table, territory, then dimension codes |
| [diba](https://dadesobertes.diba.cat/data.json) | DCAT | A REST, CIDO, ArcGIS, CSV or JSON resource |
| [fgc](https://dadesobertes.fgc.cat/api/explore/v2.1/catalog/datasets) | Explore v2.1 | GTFS stops and [three GTFS-RT feeds](gtfs-rt.md) |
| [renfe](https://data.renfe.com/api/3/action/package_search?rows=0) | CKAN | Station tables and [five GTFS-RT feeds](gtfs-rt.md) |
| [cnmc](https://catalogodatos.cnmc.es/api/3/action/package_search?rows=0) | CKAN | DataStore resources including provincial fuel prices |
| [ine](https://www.ine.es/dyngs/DAB/index.htm?cid=1102) | Tempus | Selected Catalonia tables, set `filters.nult` from 1 to 12 |
| [ree](https://www.ree.es/es/datos/apidatos) | REData | Monthly series for Catalonia, set `filters.year` |
| [miteco](https://energia.serviciosmin.gob.es/ServiciosRestCarburantes/PreciosCarburantes/help) | Fuel price API | Current station prices in Catalonia, exact municipality name |
| [sepe](https://sede.sepe.gob.es/portalSede/datos-abiertos/catalogo-de-datos-del-SEPE) | CSV | Municipal unemployment, jobseekers and contracts across Spain in 2025 |
| [valencia](https://opendata.vlci.valencia.es/api/3/action/package_search?rows=0) | CKAN | DataStore, selected static files and municipal ArcGIS GeoJSON |
| [occitanie](https://data.laregion.fr/api/explore/v2.1/catalog/datasets) | Explore v2.1 | Regional data for Occitanie in France |
| [sncf](https://ressources.data.sncf.com/api/explore/v2.1/catalog/datasets) | Explore v2.1 | French railway datasets |

Source links accessed on 2026-12-23, except the Port de Barcelona [catalogue and quay example](https://opendata.portdebarcelona.cat/api/3/action/package_show?id=3670d87e-6fa0-442e-bb65-a16365de04a2), accessed on 2026-12-30. Portal IDs are scoped to this registry. Check attribution and terms at the source. CKAN organization names can be subject labels. A missing license field does not confer reuse rights.

For the three registered FGC and Renfe timetable ZIPs use [`prepare_gtfs` and `read_gtfs_schedule`](gtfs-rail.md). Schedule editions have their own digest IDs and calendar-aware queries. A generic CKAN metadata status can still appear in an older catalogue scan.

The national adapters expose [selected tables and widgets](national-portals.md). Their search results come from the built-in registry. SEPE reads the annual file to describe its published fields. Explore v2.1 uses exact field filters and supports pages within the first 10,000 records. FGC and Renfe also support [GTFS Realtime](gtfs-rt.md) through the portal tools. Valencia ArcGIS pages use fixed layer queries, support projection and reject row filters.

## Read and save a page

Use `describe_portal_dataset` with a package ID to list resources and with a resource ID to inspect fields. Choose the edition explicitly when there are alternatives. A resource with `mode:"metadata"` has no supported row route. Other modes describe candidates until a query succeeds. For CKAN, a package with exactly one resource allows omitting `resource_id`.

```sh
echo '{"portal":"aoc","dataset_id":"e1bcf33c-3228-4b65-af1b-f0a0d017ef84",
  "resource_id":"e0c9410e-891f-4f83-950e-efa0d3cfd527",
  "filters":{"Id":"62"},"columns":["Id","Municipi"],"limit":3}' |
  bin/civic -store "$store" -online capture_portal > "$store/page.json"
jq '{mode,rows,sources,capture_id}' "$store/page.json"
jq '{capture_id}' "$store/page.json" |
  bin/civic -store "$store" replay_portal | cmp - "$store/page.json"
```

`query_portal` accepts the same arguments without writing a capture. Each result includes the normalized request and source URLs, dates, sizes and SHA-256 digests. Captures contain raw responses, including fields omitted from the output and sometimes a complete file. Keep the store private. A `capture_id` binds the exact inputs and answer. Use it with `replay_portal`, including after a server restart. Analytical snapshots retain their own `snapshot_id`, coverage rules and `get_evidence` receipts. A page alone cannot establish that a complete time series exists.

Two Open Data BCN administrative JSON downloads redirect to the city's static file service. The Barcelona adapter uses the verified direct endpoints for the [district and neighbourhood resources](https://opendata-ajuntament.barcelona.cat/data/dataset/20170706-districtes-barris) when package ID, resource ID, filename and format match. Other static aliases are restricted to the [catalogue scan rules](portal-catalog.md#publisher-specific-behaviour). Checked 2026-12-23.

## Annual record counts

Socrata supports a single `group_by` field instead of a projection. The adapter generates a grouped count and a separate total. It checks full first-page sums against that total. For multiple pages compare the sum across all groups to the same `matched_records` and check for changed source data. Null categories remain in the result. The publisher can change between requests.

```sh
echo '{"portal":"generalitat","dataset_id":"2gws-ubmt","group_by":"any","limit":20}' |
  bin/civic -store "$store" -online query_portal |
  jq '{rows,matched_records,more,next_offset}'
```

The [water consumption example](https://analisi.transparenciacatalunya.cat/d/2gws-ubmt) uses `any`, the Catalan column for year. `civic_count` counts source rows. It does not sum water use. Source accessed on 2026-12-23. The API accepts published column names, never a free-form expression.

To save the same query for later, run the following in a private store. Only the capture contacts the publisher. Replay returns the saved result and profiling inspects the captured rows.

```sh
echo '{"portal":"generalitat","dataset_id":"2gws-ubmt","group_by":"any","limit":20}' |
  bin/civic -store "$store" -online capture_portal > "$store/years.json"
jq '{capture_id}' "$store/years.json" | bin/civic -store "$store" replay_portal |
  jq '{matched_records,rows,more}'
jq '{capture_ids:[.capture_id]}' "$store/years.json" |
  bin/civic -store "$store" profile_portal | jq '.time'
```

## Other live examples

Pass one JSON object at a time to `bin/civic -store "$store" -online query_portal`. The examples below were tested on 2026-12-23.

```json
{"portal":"barcelona","dataset_id":"99ce00b1-36ab-4e06-b1bc-c60c5f7a811d","resource_id":"23076aaa-4f0e-4045-b4e5-61d5e651b5a6","filters":{"codi":"0000024AR"},"columns":["codi","nom_districte"]}
{"portal":"port","dataset_id":"3670d87e-6fa0-442e-bb65-a16365de04a2","resource_id":"1f24c14c-ef72-4734-9584-639610d54081","columns":["CODALINEACIO","NOMALINEACIO"],"limit":3}
```

```json
{"portal":"generalitat","dataset_id":"tasf-thgu","filters":{"municipi":"Vic"},"columns":["municipi","data","contaminant"],"limit":3}
```

```json
{"portal":"reus","dataset_id":"ee3fc4d9-71b2-474f-a97e-93ba6898b164","resource_id":"f90c72e7-4e93-48ec-bb20-a02993070943","filters":{"_id":"1"},"columns":["ID","NOM"]}
```

```json
{"portal":"girona","dataset_id":"9397f89d-ff15-4318-8d38-a87e0c1329db","resource_id":"649688ba-d581-4d15-8a0b-9391a6ecca21","filters":{"TIPUS":"JI"},"columns":["TIPUS","lon","lat"],"limit":3}
```

```json
{"portal":"diba","dataset_id":"feb935b6-3b06-466d-9b38-aac1dbf9cba9","filters":{"ine":"08019"},"columns":["ine","municipi_nom"]}
```

```json
{"portal":"idescat","dataset_id":"pmh/446/477/mun","filters":{"MUN":"170792","YEAR":"2025"},"limit":3}
```

For [automatic Idescat selection and offline analysis](idescat.md), query a three-part table ID. Use `filters.MUN` to require an exact code. Use `preferred_municipality` only if a broader division is acceptable. Check `idescat_selection` on the result.

For Idescat, `browse_portal` searches the top-level statistical families. Pass each returned `dataset_id` to `describe_portal_dataset`. An example sequence is `pmh` → `pmh/446` → `pmh/446/477` → `pmh/446/477/mun`. To list category codes, describe the last ID with `resource_id:"MUN"`. Municipality codes have six digits here. Apply filters to select at most 20,000 cells. Preserve units, status flags and nulls. The population example is from Idescat based on the INE municipal register.

## Scope and limits

- Up to 20 results per page, default 5. Pass `next_offset` back as `offset` with the same arguments. At the offset ceiling of 10,000 a result can have `more:true` without a next offset. Narrow the request. An absent total means unknown. A page without records can omit `rows`.
- Up to six exact scalar filters, supplied as strings, and twelve projected columns. CKAN and Socrata apply provider types. Complete files use exact local matches before pagination. Socrata may omit null fields. DataStore totals can be estimates. Large files, unsupported formats and unreviewed download routes fail explicitly.
- DIBA REST supports simple field values. CIDO supports the chosen distribution's existing filters with projection and pagination. ArcGIS returns attributes. A truncated collection permits only unfiltered windows wholly inside the returned prefix, always with more rows indicated and an unknown total. Field names for paginated REST responses are inferred from the returned sample.
- The transport accepts approved public HTTPS hosts and refuses redirects except for the [checked static file aliases](portal-catalog.md#publisher-specific-behaviour). Up to eight responses of 8 MiB each (12 MiB for three fixed SEPE files), 24 MiB combined, 512 KiB per output page and a 90-second operation deadline. Generic files support up to 100,000 rows, 512 fields and 500,000 cells. A server may reuse responses in memory for two minutes. GTFS-RT payloads and FGC file pointers bypass this cache. Separate CLI processes have independent caches.
- The 2026-12-23 inventory found 1,713 CKAN packages, 1,005 Generalitat records (1,006 in the subsequent field census), 99 DIBA entries and at least 183 Idescat table IDs in a sample. These are catalogue entries scoped by portal. Some refer to editions of the same survey. Among the CKAN packages, 1,483 advertised DataStore and another 116 had a supported file route. The existence of a route does not guarantee that the publisher will serve it or that a query will fit the limits.

## Check the live integrations

Build both binaries first. This opt-in test sends public example filters to all 18 portals, compares MCP structured and text responses and verifies a fresh offline CLI replay. Regular tests use no network.

```sh
CIVIC_BIN="$PWD/bin" CIVIC_PORTAL_LIVE=1 go test -count=1 -v \
  -run '^TestPortalServiceStdio$' ./integration
```
