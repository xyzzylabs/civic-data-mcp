# Historical search

Use `search_history` to find archival descriptions by period, former street name, municipality or organization. The full CLI and MCP server include it in every profile. For the offline universal server, load `civic-archives` and point it at the same store as the data.

Use [`search_timeline`](timeline.md) to rank saved newspaper text, archival descriptions and open data together and trace organization or place names across years.

## Follow a street across two names

The [Barcelona municipal archive](https://ajuntament.barcelona.cat/arxiumunicipal/ca/activitats-i-difusio/exposicions-virtuals/setmana-tragica/la-barcelona-de-principis-del-segle-xx-0) identifies Gran Via A as today's Via Laietana. The reviewed gallery includes a photograph captioned 1912 and a plan whose title uses only the older name. Both are discoverable by either name. Adding the 1912 filter retains the photograph. The plan's title supplies no year.

Save the gallery once with the full distribution if it is missing. This is the only network request in the example.

```sh
civic=bin/0.57.0-rc.1/civic
store="$PWD/.local/archives"
echo '{"archive":"amb","action":"records","set":"setmana-tragica:la-barcelona-de-principis-del-segle-xx-0"}' |
  "$civic" -store "$store" -online capture_archive
```

Search locally, then use the exact pointer to inspect the original metadata and rights.

```sh
echo '{"archive":"amb","street":"Via Laietana"}' |
  "$civic" -store "$store" search_history |
  jq '.rows[] | {title, dates, entities, modern_links}'

echo '{"archive":"amb","street":"Gran Via A","from":"1912","until":"1912","date_role":"mention"}' |
  "$civic" -store "$store" search_history |
  jq -ce '.rows[0].archive_record' |
  "$civic" -store "$store" search_archive
```

Pass `archive_record` from [unified search](explore.md#search-data-and-archives-together) directly to `search_history` to inspect one item. The tool reads saved metadata only. It never follows record links or downloads images, scans, OCR or full text.

## Interpret the results

| Input | Meaning |
| --- | --- |
| `query` | All normalized words in descriptions, extracted dates and resolved names. Use structured filters for a full name. |
| `street`, `municipality`, `organization` | Exact normalized names or reviewed variants. The first two also accept string codes such as `177101` or `08019`. Keep leading zeroes. |
| `kind` | Require a `street`, `municipality` or `organization` mention. Streets include registered parks, squares and other named public spaces. |
| `from`, `until` | Inclusive years or ISO days. A single extracted interval must overlap the requested window. A year can overlap a day without establishing day-level precision. |
| `date_role` | `published_date` reads publisher date fields. `mention` reads titles, subjects and coverage. A date field can describe a work, an edition or another milestone. |
| `archive`, `capture_id`, `identifier` | Restrict the saved descriptions to a view, page or identifier. Pin the capture for a repeatable lookup. |
| `modern_capture_ids` | Up to four distinct saved portal pages. Inspect `modern_pages[].eligible_columns` and the page receipts. |
| `linked_only` | Require at least one matched reference row or portal cell on the record. Any entity can supply the match. |
| `limit`, `offset` | Five records by default, up to 20. Continue with `next_offset` in the same store. |

Dates include original text, field, role, precision and inclusive bounds. The parser recognizes common Catalan, Spanish, English and French forms, day-first numeric dates, ranges, decades and selected century expressions. Standalone years cover 1000–2099. Ambiguous parenthesized years can be missed. Timestamps, metadata updates, access dates and identifiers are excluded. When a timestamp and its standalone ISO day coexist in the date fields, the matching day is suppressed to avoid counting a deposit twice. This conservative rule can also hide a genuine same-day release.

`entities` preserves the matched wording and its role. `name_variants` provides search expansions with sources. A publisher credit does not place the subject in that city. Treat repeated names and ambiguous places as candidates for review. The dictionary is selective and the extraction rules can miss abbreviations, translations and unfamiliar phrasing.

## Street name dates

Use `lookup_street_names` for the reviewed Barcelona crosswalk, even without saved archive pages. Enter a full former name, current name or six-digit code. The result groups the historical spellings associated with the same code. Leave out `street` for a paginated inventory.

```sh
echo '{"street":"Via Laietana","as_of":"1937-01-01","status":"inside"}' |
  "$civic" -store "$store" lookup_street_names
```

The [city name card](https://www.barcelona.cat/nomenclator/ca/laietana) and [municipal history, page 99](https://bcnroc.ajuntament.barcelona.cat/jspui/bitstream/11703/140512/1/BCN%20CIUTAT%20ROJA%20digital.pdf#page=99) support the form Via Durruti. The [Doctor Trueta card](https://www.barcelona.cat/nomenclator/ca/doctor-trueta-carrer-del) records the opening and closing dates for Wad-Ras. Sources checked 2026-12-25 UTC.

Of 82 former spellings, 35 have both bounds and 31 have only the closing bound. The remaining 16 have no verified single interval. A period belongs to the former spelling. Its end need not be the beginning of the current name. `valid_from` is inclusive and `valid_until` is exclusive. With `as_of` the tool reports one of three states.

- `inside` requires both bounds and a day definitely within the interval.
- `outside` means the day falls beyond at least one established bound.
- `unknown` covers missing evidence and unresolved transition dates. A year-only bound preserves uncertainty within that year.

Check `period_basis`, `period_url` and `period_note`. Official approval, signage and everyday usage can differ. Some names describe only a section. A [newspaper](newspapers.md) can mention a street retrospectively. Its issue date never establishes a municipal naming period.

## Check a link

The built-in vocabulary includes 15 Catalan municipalities, selected institutional names and [82 former names for 54 Barcelona register entries](../internal/history/streets.json). Optional reference imports add row-level evidence. They use the full CLI, accept regular files up to 1 MiB and check the exact SHA-256 on import and every search. No file path is accepted over MCP. Use the same store for the registers, [archive pages](archives.md) and [portal captures](portals.md).

| Reviewed export, accessed 2026-12-23 UTC | SHA-256 |
| --- | --- |
| [Barcelona street register](https://opendata-ajuntament.barcelona.cat/data/dataset/d7802fd1-cdfb-4562-9148-d18722d7e2d8/resource/2b010e59-6952-4b27-9c4e-47fcaf64c916/download), 4,770 rows | `f99f43f2f50fae0719f57481269ffeca36a0ef99dbb45d699fc1328d8c59f0d2` |
| [ICGC municipal seats](https://analisi.transparenciacatalunya.cat/resource/wpyq-we8x.json?$order=codi_municipi&$limit=2000), 947 rows | `c816fce892c943ae7e13902818a5c9921e28225e811f3748637e345bf703ac7c` |

```sh
"$civic" -store "$store" import_history_reference -archive "$street_csv"
"$civic" -store "$store" import_history_reference -archive "$municipalities_json"
echo '{"street":"Gran Via A","linked_only":true}' |
  "$civic" -store "$store" search_history |
  jq '{references, links: [.rows[].modern_links[]]}'
```

A live export may change. A different digest requires a new review. Check `references[].installed` before interpreting an empty link list. For the gallery, match code `177101` and the name Via Laietana against row 657 of the pinned CSV. Rows are one-based data rows, excluding a CSV header. Municipalities use the five-digit INE code and the registered name. No coordinates or historical boundary equivalence are inferred.

To check a specific portal sample, supply its verified `capture_id`. Rows are relative to that capture. The response exposes only the matching cell, its column, the one-based row and the source receipt. The tool replays the page locally. It checks an allowlist of public name and INE fields, ignores unrelated columns and never uses fuzzy joins. At most 40 links are displayed per record. `additional_links` counts omitted matches.

```sh
jq -n --arg id "$portal_capture_id" \
  '{organization:"Ajuntament de Barcelona",modern_capture_ids:[$id]}' |
  "$civic" -store "$store" search_history |
  jq '{modern_pages, links: [.rows[].modern_links[]? | select(.kind=="organization")]}'
```

In the reviewed [AOC sample](https://dadesobertes.seu-e.cat/dataset/iio-ii-organismes-que-el-formen), the organization appears in `NOM_ENS_QUE_EL_FORMA`. In the [Generalitat publications catalog](https://analisi.transparenciacatalunya.cat/d/t3s8-kna9), `exemplar_f_sic` names a holding institution. Both were accessed on 2026-12-23 UTC. A holding institution can differ from the publisher. A cell containing several names is skipped. A name match or reviewed variant cannot prove that two works or legal entities are identical.

## Scope and evidence

- The [municipal rename index](https://www.barcelona.cat/nomenclator/ca/acreditacions-de-canvi-de-nom-de-carrer), gallery and linked street sources were checked on 2026-12-25 UTC. The crosswalk omits uncertain partial spellings, ambiguous splits and effective-date assumptions.
- The [BOE preamble](https://www.boe.es/eli/es/l/1992/02/28/2) documents the municipal spellings Gerona and Lérida. [INE](https://www.ine.es/intercensal/intercensal.do?L=0&btnBuscarDenom=Submit+selection&cmbTipoBusq=0&search=1&textoMunicipio=tarrasa) records Tarrasa. The [institutional crosswalk](../internal/history/organization_aliases.go) includes the [Biblioteca de Catalunya chronology](https://www.bnc.cat/Coneix-nos/Cronologia) and [UPC archive](https://www.upc.edu/oda/ca/gestio-documental/Fitxa_01_FONSUPC.pdf#page=2). Checked on 2026-12-25 UTC. Direct variants only. Shared abbreviations and mergers do not establish equivalence.
- Search verifies up to 128 archive pages and 48 MiB per scan. It ignores collection lists, header-only rows and tombstones. Descriptions are limited to 128 KiB and 256 distinct extracted dates and entities. Output is capped at 512 KiB.
- Counts refer to unique endpoint and identifier pairs after filtering. The first matching description in capture ID order supplies the evidence. `matching_observations` and `archive_views` show repetition without merging fields from different captures. Descriptions are untrusted publisher text. Check the original item and rights before reuse.
