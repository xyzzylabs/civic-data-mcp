# Public archives

Find collection names, save a metadata page and [search across open data and historical records](explore.md#search-data-and-archives-together). A record can describe a film, a photograph, a map or an institutional document. The reader retrieves catalog descriptions only. It never follows links, downloads media or reads the full text of the works.

Use [Catalan press search](catalan-press.md) to query the Barcelona city archive or list dated UAB issues. Use [newspaper search](newspapers.md) for page text and local OCR. Saving an archive description alone does not populate that separate collection.

Use [`search_timeline`](timeline.md) to rank saved newspaper text, archival descriptions and open data together and trace organization or place names across years.

For keyword discovery at ICGC, MDC and Wikimedia Commons, use [archive image search](archive-images.md). [Event context](events.md) adds reviewed historical references. These tools have separate stores and rights checks. `capture_archive` remains metadata-only.

## Reference-only sources

Use `list_archives` to choose between two routes. An empty object returns both. An optional `query` matches all words locally against publisher names, scope and curated topics. Only `archives` contains IDs and requests for `capture_archive`. The separate `reference_only_sources` array points to public websites for manual review. There is no live search of those collections.

| Category filter | Results |
| --- | --- |
| `metadata` | Supported metadata readers and their actions |
| `reference_only` | Publisher keys, portal and terms URLs, review dates, cautions and matching bibliographic links |

The [ICRC Audiovisual Archives](https://avarchives.icrc.org/) are the first reference-only source. A collection match such as `refugees` may return the portal with no item links. A match for `Barcelona 1938` includes the [public record](https://avarchives.icrc.org/Picture/24921) credited to Marcel Junod, © ICRC, V-P-HIST-E-00190. Only the year is established. The link cannot identify a particular air raid, day or viewpoint.

```sh
civic=bin/0.57.0-rc.1/civic
echo '{"category":"reference_only","query":"Red Cross"}' |
  "$civic" -store "$store" list_archives
echo '{"query":"Barcelona 1938","include_context":true,"context_publisher":"icrc"}' |
  "$civic" -store "$store" search_timeline | jq '.event_context'
```

The ICRC [terms, sections 3.1 and 9](https://avarchives.icrc.org/UsingTerms) and [sharing FAQ](https://avarchives.icrc.org/FAQ) were checked with the portal and item link on 2026-12-26. The archive prohibits incorporating its content into databases and altering it. Check the terms for attribution, the 1200 × 1200 pixel limit for online photos, written authorization for commercial use and any further restrictions. A public entry is not a license to include an asset in a project.

Civic supplies its own navigation hints and citation links. No ICRC webpage, caption, file or search results are retrieved or indexed by these tools. Even `search_events_online` with `publisher:"icrc"` and `refresh:true` resolves matching links locally. The publisher key does not enable any archive or image capture action. This applies to discovery through this integration. It does not inspect independently supplied files for provenance.

For additional reference-only publishers, add a reviewed guide and original topic terms in [references.go](../internal/eventsource/references.go). Keep the publisher outside the capture registry. Test no network calls, no stored metadata, topic precision and unchanged evidence counts.

## Supported repositories

The reader has 12 archive IDs. Some are scoped views of the same upstream service. The publisher endpoints below were checked on 2026-12-25 UTC. Run `list_archives` for the supported `actions`, `scope` and an `example_request` with `dry_run:true` for each ID. The first four entries support collections, paged records and a single record by OAI identifier. The two IIIF entries support individual manifests.

| Archive ID | Publisher and verified request | Example |
| --- | --- | --- |
| `filmoteca` | [Filmoteca de Catalunya](https://repositori.filmoteca.cat/oai/request?metadataPrefix=oai_dc&set=com_11091_11&verb=ListRecords) | Film technical sheets, `com_11091_11` |
| `bcnroc` | [BCNROC, Ajuntament de Barcelona](https://bcnroc.ajuntament.barcelona.cat/oai/request?metadataPrefix=oai_dc&set=com_11703_125867&verb=ListRecords) | Urban ecology, `com_11703_125867` |
| `calaix` | [CALAiX, Generalitat de Catalunya](https://calaix.gencat.cat/oai/request?metadataPrefix=oai_dc&set=com_10687_4&verb=ListRecords) | Architecture, `com_10687_4` |
| `ub` | [Dipòsit Digital de la Universitat de Barcelona](https://diposit.ub.edu/server/oai/request?metadataPrefix=oai_dc&set=com_2445_120187&verb=ListRecords) | Historical archive, `com_2445_120187` |
| `icgc` | [Cartoteca de Catalunya](https://cartotecadigital.icgc.cat/iiif/2/catalunya:1639/manifest.json) | `catalunya:1639` |
| `mdc` | [Memòria Digital de Catalunya](https://mdc.csuc.cat/iiif/2/afceccf:18787/manifest.json) | `afceccf:18787` |
| `europeana` | [Europeana OAI-PMH](https://api.europeana.eu/oai/record/?verb=ListSets) | Collections, identifier pages and individual descriptions. Preserve leading zeros in set codes such as `08625`. |
| `bc` | [Biblioteca de Catalunya via MDC and Europeana](https://www.europeana.eu/en/item/773/https___catalonica_bnc_cat_catalonicahub_lod_oai_mdc_csuc_cat_mapesBC____1_ent0) | Individual MDC records with an explicit Biblioteca de Catalunya publisher credit. |
| `amb` | [Arxiu Municipal de Barcelona](https://ajuntament.barcelona.cat/arxiumunicipal/ca/activitats-i-difusio/exposicions-virtuals) | Public virtual exhibitions and selected gallery captions. |
| `arca` | [Arxiu de Revistes Catalanes Antigues via Europeana](https://api.europeana.eu/oai/record/?metadataPrefix=edm&set=1087&verb=ListIdentifiers) | Periodical identifiers in set `1087` and individual descriptions. |
| `trencadis` | [Trencadís, Diaris i revistes](https://trencadis.diba.cat/dem/catalog/as_fronts/collection?id=15&locale=ca) | Municipal press collections, title lists and individual titles. Barcelona is `15245`. |
| `ia_press` | [Internet Archive newspapers](https://archive.org/details/newspapers) | Search a public phrase in the newspapers collection or request one ID. |

## Save a page

Use the full CLI or stdio server with its built-in catalog and `-online` for acquisition. Send only public IDs and filters. Each call to `capture_archive` sends at most one HTTPS request to a configured endpoint. Use `dry_run` to preview the URL without contact or writes.

```sh
civic=bin/0.57.0-rc.1/civic
store="$PWD/.local/archives"
mkdir -p -m 700 "$store"
echo '{}' | "$civic" -store "$store" list_archives
echo '{"archive":"filmoteca","action":"sets"}' |
  "$civic" -store "$store" -online capture_archive
echo '{"archive":"filmoteca","kind":"sets"}' |
  "$civic" -store "$store" search_archive | jq '.rows[] | {identifier,titles}'
```

For an OAI collection, use its exact `setSpec` as `set`. The publisher chooses page size. Pass `.next` unchanged to a subsequent `capture_archive` call for one more page. The reader verifies the previous page before using its continuation. Tokens may expire. A publisher cursor may count pages or rows.

```sh
echo '{"archive":"filmoteca","action":"records","set":"com_11091_11"}' |
  "$civic" -store "$store" -online capture_archive >"$store/films.json"
jq '{capture_id,items,publisher_total,more,next,sha256}' "$store/films.json"
```

For a known record use `action:"record"` and its full identifier. For example, send `{"archive":"filmoteca","action":"record","identifier":"oai:repositori.filmoteca.cat:11091/78280"}` or `{"archive":"icgc","action":"record","identifier":"catalunya:1639"}`.

For date-enabled [OAI-PMH](https://www.openarchives.org/OAI/openarchivesprotocol.html) `records`, `from` and `until` are inclusive UTC **metadata update days**. They expand to 00:00:00Z and 23:59:59Z. Use `YYYY-MM-DD`. A date on a work and the time its catalog entry changed have different meanings.

## Europeana and Catalan libraries

The [Europeana OAI service](https://europeana.atlassian.net/wiki/spaces/EF/pages/2324463617) is [available without a key](https://europeana.atlassian.net/wiki/spaces/EF/pages/2462351393) (checked 2026-12-25). Use `sets` for collection codes. `records` returns **identifier headers** from one set, marked `header_only:true`. A bulk page of full descriptions may exceed the size budget. Use `record` for one complete Europeana Data Model (EDM) response. The reader selects metadata from the provider proxy bound to the requested object and checks the aggregation before projecting fields. It ignores enrichment proxies.

The following commands save the [1862 issue of La Abeja](https://www.europeana.eu/en/item/1087/https___catalonica_bnc_cat_catalonicahub_lod_oai_arca_bnc_cat_10000000761_ent0) and look it up alongside open data. Use the same `civic` and `store` values as above.

```sh
echo '{}' | "$civic" -store "$store" list_archives |
  jq -ce '.archives[] | select(.archive=="arca") |
           {archive,action:"record",identifier:.example_identifier}' |
  "$civic" -store "$store" -online capture_archive
echo '{"query":"La Abeja"}' | "$civic" -store "$store" search
```

For another issue, capture `{"archive":"arca","action":"records"}`. Inspect its `preview` or pass its `capture_id` to `search_archive`. Select a published identifier for a separate `record` call. The ARCA view uses Europeana set 1087. For Biblioteca de Catalunya, start with the `bc` example request. Europeana set 773 covers many institutions. A `bc` lookup requires the MDC data provider and a library credit in the returned metadata. It cannot enumerate the entire library. These views cannot establish how current the republication is.

## City exhibitions and historical press

- `amb` reads the [municipal exhibitions index](https://ajuntament.barcelona.cat/arxiumunicipal/ca/activitats-i-difusio/exposicions-virtuals). Use `records` with `set:"setmana-tragica"` to list sections. Pass one section identifier as `set` for its captions. The caption identifier contains a digest of a referenced path and can change when files move. The general municipal holdings catalog is outside this reader.
- `trencadis` supports `sets` to discover municipalities and `records` with `set:"15245"` for [Barcelona titles](https://trencadis.diba.cat/dem/catalog/searches?dem_discovery_search%5Bcollection_id%5D=15245). Use `record` with `identifier:"3157"` for a title description. The catalog can describe a periodical across many years. Counts refer to titles rather than issues. The reader checks the document type on each page.
- `ia_press` accepts `{"archive":"ia_press","action":"records","query":"Barcelona"}`. Only this adapter sends a phrase to an archive. Use up to 160 letters, digits and spaces. A page contains up to 20 results sorted by identifier. The publisher can match indexed material outside the saved metadata. A local search can return fewer matches. Use `record` with `identifier:"contra-infos_238"` for an exact lookup. Newspaper pagination is bounded to 500 pages per request chain. The publisher's total may exceed the accessible window.

## Search offline

The full distribution and optional [universal archives provider](modules.md#add-a-provider) expose `list_archives`, `search_archive` and [`search_history`](historical-search.md). For exact metadata lookups, `search_archive` searches saved pages only. Use `kind:"sets"` for collections. The default is `records`.

```sh
echo '{"archive":"filmoteca","query":"Orange Honey","year":"2012"}' |
  "$civic" -store "$store" search_archive |
  jq '{total,distinct_identifiers,rows:[.rows[]|{titles,dates,record_url,rights}]}'
```

This [Filmoteca record](https://hdl.handle.net/11091/78280) had multiple titles, the year 2012 and a separate timestamp in 2022. The `year` filter matches a literal year or an ISO calendar date (YYYY-MM-DD). Timestamps, ranges and dates written in words are excluded. It cannot determine which historical event the year describes.

- All query words must occur across the identifier, titles, creators, subjects, publishers or coverage. Matching ignores case and common Catalan and Spanish accents. Results can match text beyond the display limits of 12 values per field and 360 characters per value. Check `metadata_truncated`.
- Filter by `archive`, `identifier` or `set`. Pin `capture_id` for one verified page. `total` counts matching observations across saved pages. `distinct_identifiers` counts distinct endpoint and identifier pairs. Europeana and its scoped views share identifiers. One record can appear on a page and again in a separate lookup. Identical repeated collection entries within a page are collapsed. A deletion marker applies to that observation only.
- Follow `next_offset` using `offset`. The default `limit` is 10, maximum 20. A search scans at most 128 directory entries and 48 MiB of stored envelopes. Pin one capture for larger stores. Inspect `receipts` for URLs, access dates and SHA-256 values.
- Each response is limited to 2 MiB and 45 seconds. Space separate CLI requests to the same host by at least one second, three seconds for UB. The stdio server enforces this spacing within a process. Avoid bulk harvesting.

Keep the store private. Raw publisher responses in `archive-pages/` can contain contact details. Treat all text as untrusted. Check the original rights and attribution for each work before reuse, especially when rights are missing or abbreviated. Coverage labels are descriptive. No location, observation date or numerical indicator is inferred for joins or source selection.
