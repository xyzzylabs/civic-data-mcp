# Research an event across collections

Start with [`search_timeline`](timeline.md) and set `include_context` to true. The same request works through the full CLI, MCP and the offline `civic-archives` provider. The response keeps two kinds of evidence separate.

- `rows` ranks saved page text, archive descriptions and open data. This includes Filmoteca, AMB, BCNROC, UB, verified IIIF records, saved Commons descriptions and newspapers when present in the store.
- `event_context.rows` lists matching entries from a [reviewed Barcelona bibliography](../internal/eventsource/catalog.json) and any locally verified page metadata. It has separate counts and pagination. A bibliography entry cannot increase a document score or create a cross-year link.

## Check the March 1938 attacks

```sh
civic=bin/0.57.0-rc.1/civic
store="$PWD/.local/history"
echo '{"query":"March 1938","include_context":true}' |
  "$civic" -store "$store" search_timeline |
  jq '{by_source, rows: [.rows[] | {title, dates, url}], event_context}'
```

The [MUHBA guide, page 1](https://www.barcelona.cat/museuhistoria/sites/default/files/guiadefensa.pdf#page=1) is a reference for the 16–18 March air raids. A [retrospective RTVE item](https://www.rtve.es/play/noticias/20230321/85-anys-dels-bombardejos-sobre-civils-a-barcelona-i-catalunya/2432385.shtml) is distinct from the [CIFESA report on a naval attack](https://www.rtve.es/play/videos/arxiu-tve-catalunya/efectes-dun-bombardeig-barcelona-enterrament-multitudinari-les-victimes/6841774/). Check the original [Commons caption](https://commons.wikimedia.org/wiki/File:Barcelona_bombing_(1938).jpg) for a date associated with the still. The caption, later file date and upload time have different meanings. The adapters never authorize the publication of a photo or broadcast.

[Alternative search](source-packages.md#find-alternatives) also surfaces reviewed links for requests that need a person to act. The [Generalitat’s collection guide](https://justicia.gencat.cat/ca/detalls/Article/memoria-democratica-00002) identifies the CHCC as the archive for aerial photographs of the March 1938 raids. Its former inventory listed six views from 17 March (8A, 10A, 10B, 11A, 11B and 11C). Both that inventory and the former request form returned HTTP 404 on 2026-12-26. Confirm the current procedure, terms and credit with the archive before recording any [direct permission](archive-permissions.md).

The [UB catalog](https://www.ub.edu/imatgespavello/cerca-avancada2/67/all?page=71) lists image 006930 under [separate terms](https://www.ub.edu/imatgespavello/content/condicions). These links were checked on 2026-12-26. Neither route delivers files through MCP.

## Reference-only context

Filter by `context_publisher:"icrc"` in `search_timeline` with `include_context:true`, or `publisher:"icrc"` in `search_events_online`. The [ICRC link](archives.md#reference-only-sources) stays offline even with refresh. A year-only link is omitted from a narrower date window. This entry adds no searchable capture, replacement candidate or package permission.

`reference.category` describes a permanent source restriction. The row `status` describes the current result. An ordinary HTML source can start at `reference_only` before metadata verification. Sources in the `reference_only` category can never be promoted to metadata by a saved file.

## Verify the metadata

The full distribution with the built-in catalog and `-online` exposes `search_events_online`. It searches a bounded set of reviewed references by public words, publisher and topic period. It checks matching HTML pages and saves the extracted metadata. The index is curated. It cannot search the entire web, a complete broadcaster catalog or the contents of a linked PDF.

```sh
echo '{"query":"Lesseps 1924","publisher":"tmb","dry_run":true}' |
  "$civic" -store "$store" -online search_events_online
echo '{"query":"Lesseps 1924","publisher":"tmb"}' |
  "$civic" -store "$store" -online search_events_online |
  jq '.rows[] | {status, reference, retrieved_utc, html_sha256, metadata}'
echo '{"query":"padró 2026","publisher":"padro"}' |
  "$civic" -store "$store" -online search_events_online |
  jq '.rows[] | {status, url:.reference.url, report_day:.metadata.register_date, residents:.metadata.registered_residents}'
```

| Publisher | Scope checked on 2026-12-26 UTC |
|---|---|
| `muhba` | [Temple of Augustus](https://www.barcelona.cat/museuhistoria/en/heritages/museum-sites/temple-daugust) and selected historical topics. PDF references remain links only. |
| `tmb` | [Metro chronology](https://historia.tmb.cat/100-anys-metro/en/chronology/). Select this publisher to look up a station or a year. At most 12 matching dated entries per response, with the original anchor. A year filter refers to the entry date. |
| `rtve` | Metadata and links for selected television catalog pages and retrospective news, including the [1929 exhibition](https://www.rtve.es/play/videos/moments/moments-expo1929-2febrer/2343567/) and [1992 opening ceremony](https://www.rtve.es/play/videos/deportes-en-el-archivo-de-rtve/inauguracion-juegos-olimpicos-barcelona92/902307/). No player, video or audio requests. |
| `padro` | [Municipal register report](https://dades.ajuntament.barcelona.cat/informe-padro-poblacio/es/seccio_3.html), [birthplace and nationality summary](https://dades.ajuntament.barcelona.cat/informe-padro-estrangers/ca/seccio_2.html) and city reporting. The register measures residence at the report date. Reports can share an underlying register. The count is omitted when the recognized evidence is missing or conflicting. |
| `city`, `turisme`, `amb`, `bcnroc`, `ub` | Further reviewed city, archive, university and tourism references. Use the record URL to check the original document. |

The [index](../internal/eventsource/catalog.json) records each reference URL, review date and topical terms. Dates in the index point to a subject or edition. Verify them before interpreting individual events. The review date does not date a work. For a refreshed municipal report, the parsed register date takes precedence.

## Interpret results

`query` is required. All words must match the indexed terms, or a dated TMB entry in the selected chronology. Use `publisher` and an optional matching `reference_id` to narrow verification. `limit` is 1–3, default 3. Continue with `offset` and `next_offset`. On `search_timeline` use `context_publisher` and `context_offset`. Timeline date bounds also narrow indexed periods and TMB events. Newspaper OCR flags, entity filters and link rankings apply to the ranked rows only.

| Status | Meaning |
|---|---|
| `reference_only` | Reviewed link with no saved publisher metadata. PDF links are never downloaded. |
| `planned` | A dry run identifies an available HTML route. |
| `online_metadata` | A bounded publisher response passed the adapter checks during this call. |
| `saved_metadata` | A verified local metadata capture was reused. |
| `unavailable` | Verification failed. Inspect `error_code` and the reference. |
| `saved_refresh_failed` | The last verified metadata remains visible after a failed refresh. |

Use `refresh:true` for an explicit new check. The tool only reads HTTPS URLs in the index, rejects redirects and never follows embedded links. It allows up to 2 MiB per HTML page or 8 MiB per municipal report. The private `event-metadata` directory holds extracted metadata and source digests, with a 256-entry scan limit. `capture_id` verifies the saved metadata and `html_sha256` identifies the response at retrieval. Raw HTML is discarded. Follow [archive image guidance](archive-images.md) for a separate, rights-checked still.
