# Follow a place or organization across years

`search_timeline` ranks saved newspaper pages, archival descriptions and open data in one offline request. Start with a name. Inspect the matching words, the role of each date and the evidence for grouping the records.

The full CLI and MCP server include the tool in every profile. For a [universal installation](modules.md), load `civic-archives`. Point it at one store containing any combination of [newspaper text](newspapers.md), [archive captures](archives.md), [saved catalogs](explore.md), local table and snapshot descriptions, [reference registers and portal samples](historical-search.md#check-a-link). The tool never fetches missing records or runs OCR. A new empty store returns no hits.

## Add event sources

Use [`search_events_online`](events.md) to check a reviewed publisher page. Add `"include_context":true` to a timeline request for a separate list of reviewed references and saved metadata. Use `context_publisher` and `context_offset` to narrow or page through this list. The event index does not inflate ranked record or link counts.

Exact ICGC and MDC IIIF records and saved [Commons descriptions](archive-images.md) participate in the archive search. An ICGC search page alone does not install every manifest. For Commons, captions and titles can contribute date mentions. Upload time and file metadata dates never establish an event year.

## Find Girona across collections

Use the store where you imported the material. The JSON is also the MCP tool argument.

```sh
civic=bin/0.57.0-rc.1/civic
store="$PWD/.local/archives"
echo '{"query":"Gerona","kind":"municipality","limit":10}' |
  "$civic" -store "$store" search_timeline |
  jq '{by_source, also_searched, name_evidence, links, rows: [.rows[] | {title, source, score, match, dates, link_year}]}'
```

In a local sample checked on 2026-12-26, `Girona`, `Gerona` and `17079` found the same seven records with this filter. The [1891 issue of L’Excursionista](https://ddd.uab.cat/pub/excursionista/excursionista_a1891m1d31y14n147@bnc.pdf#page=3) mentions Girona on page 3. One [CALAIX record](https://calaix.gencat.cat/oai/request?metadataPrefix=oai_dc&set=com_10687_4&verb=ListRecords) identifies Girona but supplies both 1991 and 2012. A municipal register row and four catalog titles complete the group. One title mentions 2017. Only 1891 and 2017 qualify as distinct years. The issue was checked on 2026-12-26 and the description captured on 2026-12-25.

Omit `kind` to see text matches too. A title about the province of Girona can contain the word without contributing to the municipality link. Use `coverage` to check what the request actually read.

## Check a link

```sh
echo '{"query":"La Rambla","kind":"street","order":"chronological","cross_year_only":true}' |
  "$civic" -store "$store" search_timeline |
  jq '.rows[] | {title, link_year, mentions, page: .evidence.page, excerpt: .evidence.excerpt, url}'
```

The front pages of [La Campana de Gracia, 1878](https://commons.wikimedia.org/wiki/File:La_Campana_de_Gracia,_01-11-1878.jpg) and [Lo Teatro Regional, 1896](https://ddd.uab.cat/pub/teareg/teareg_a1896m7d11n231.pdf#page=1) contain the spelling *Rambla del mitj*. The [Barcelona street register](https://opendata-ajuntament.barcelona.cat/data/dataset/d7802fd1-cdfb-4562-9148-d18722d7e2d8/resource/2b010e59-6952-4b27-9c4e-47fcaf64c916/download) distinguishes `034308` from `346800` (Rambla del Poblenou) and `086902` (Carrer Nou de la Rambla). The pages were captured on 2026-12-25 and 2026-12-26 respectively. The register was captured on 2026-12-23.

1. Read `also_searched` and `name_evidence` for reviewed spellings and sources. Inspect row `mentions` for the wording and role actually present. Newspaper excerpts locate a matching term or phrase in the original page. Check the scan and its rights before reuse.
2. Follow `link_ids` to `links`. Place links require a street or municipality code. Organization links use the same normalized multiword name or a [directly documented pair](../internal/history/organization_aliases.go). An alias chain cannot establish an additional pair. Two distinct records must match for a group to appear. Equal names can still refer to different bodies.
3. Check `link_year` and `link_date_role`. An issue date, publication year, invitation date, dataset edition and year mentioned in a title mean different things. Primary record dates take precedence over mentions. A range spanning years or conflicting primary years leaves the link year unset. Filtering cannot promote an otherwise conflicting date. Dates of access never establish a year.
4. Follow `evidence` to the page hash, archive identifier, dataset, register row or portal cell. Multiple source responses can back a portal page. Their receipts are in `coverage.modern_pages`. Catalog hits describe datasets. An institution credited with a work or holding a copy may have acquired it much later.

The links describe mentions. They cannot establish legal succession, historical geography, uninterrupted activity or the presence of an institution at an address. Possible UAB repository marks at the edge of a DDD page are flagged and excluded from links. This heuristic cannot detect every stamp.

## Narrow the search

| Field | Behavior |
|---|---|
| `query` | Required, 1–24 words. A full name, a five-digit INE municipality code or a six-digit Barcelona street code can expand the query. Keep leading zeros. |
| `mode` | `all` requires all words. `phrase` requires consecutive words within a field. Recognized full names and reviewed alternatives are searched as phrases on newspaper pages in both modes. |
| `sources` | Any nonempty subset of `newspaper`, `archive` and `open_data`. Defaults to all three. |
| `kind` | Require a recognized `municipality`, `street` or `organization`. Use a full name or code to focus on one entity. A topic query can surface multiple entities in the matching records. |
| `from`, `until` | Inclusive year or ISO day. Any overlapping date can include a record. Undated rows are excluded. |
| `cross_year_only` | Return dated members of groups spanning two or more distinct unambiguous years. A group summary can include undated members for context. |
| `order` | `relevance` by default. `chronological` sorts on the first preferred date with undated rows last. |
| `ocr_tolerant`, `index` | Newspaper search only. Approximate text is opt-in. A match requiring an OCR correction cannot establish a link. Use `auto`, `required` or `scan` as in [newspaper search](newspapers.md#use-a-persistent-index). |
| `catalog_id`, `modern_capture_ids` | Choose a saved catalog and up to four portal pages. When more than four pages are present, `coverage.select_modern_capture_ids` asks for explicit selection. Only reviewed public fields qualify. Table contents are never scanned wholesale. |
| `limit`, `offset` | Five results by default, up to 20. Continue with `next_offset` against an unchanged store. |

## Read the ranking

Each row returns `score` and `reasons`. The points encode a deterministic ordering. They have no probabilistic interpretation.

| Evidence | Points |
|---|---:|
| Exact label or code, phrase, variant, all words, OCR-dependent match | 110, 100, 90, 75 or 50 |
| Recognized name | +6 |
| Record date or secondary date mention | +5 or +2 |
| Page text or verified cell | +4 |
| Group spanning source types or participation in different record years | +7 and +5 when both apply |
| Metadata only, literal-only name hit, possible repository mark | −12, −20, −30 as applicable |

The reader groups repeated captures of the same archive endpoint and identifier, or the same newspaper title, day, edition and page. It keeps one best matching version and reports `matching_versions`. Ties use the capture ID. Different portal captures remain separately attributable. The number of records never measures independent corroboration.

Scores, `total`, `by_source` and link counts are calculated before pagination. Each page returns summaries only for its own links, with up to eight examples per group including the earliest and latest years. Narrow broad requests if they exceed 20,000 matching records or the 512 KiB response budget. Use [historical search](historical-search.md) for a focused archive review and [street chronology](historical-search.md#street-name-dates) to check a name's period of use.
