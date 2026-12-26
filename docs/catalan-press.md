# Search historical Catalan periodicals

Choose a source by the question you need to answer. Both online tools are read-only and available to the full CLI and MCP server with the built-in catalog and `-online`. They accept public filters only. Send `dry_run:true` to inspect URLs without requests. No issue is downloaded during discovery.

| Question | Tool | Evidence |
| --- | --- | --- |
| Which Barcelona issues does the archive associate with a word? | `search_ahcb` | Publisher search results, dates and links to the issues |
| Which digitized issues can I import for particular dates? | `search_uab_press` | UAB issue filenames, links and published SHA-256 digests |
| Where does the phrase appear on a page? | [`search_newspapers`](newspapers.md#use-a-persistent-index) | Local text, exact offsets and separate labels for approximate matches |

## Search the Barcelona city archive

The [Arxiu Històric de la Ciutat de Barcelona](https://ahcbdigital.bcn.cat/ca/hemeroteca) offers a content search across collections. This [July 1896 search for Rambla](https://ahcbdigital.bcn.cat/ca/hemeroteca/cerca-avancada?content=Rambla&order=date-asc&page=1&since=01%2F07%2F1896&until=31%2F07%2F1896) returned 150 different issue records across 13 result pages when checked on 2026-12-26 UTC.

```sh
civic=bin/0.57.0-rc.1/civic
store="$PWD/.local/newspapers"
request='{"query":"Rambla","from":"1896-07-01","until":"1896-07-31","max_pages":2}'
echo "$request" | "$civic" -store "$store" -online search_ahcb |
  jq '{publisher_total, next_page, issues: [.rows[] | {title, issue_date, url}]}'
```

Pass `next_page` as `page` with the same filters. Stop when it is absent. A call reads at most five consecutive 12-item result pages, 2 MiB each, in sequence. The service checks the reflected words, requested dates, pagination and record IDs. The default order is `date-asc`. For `title-asc` or a specific `collection` use the published schema. Results can move between requests. Deduplicate by `id` and compare counts. Keep `source_date` when an exact ISO day is unavailable.

`publisher_reported` means the archive returned that issue. A result page number does not identify a printed page. The archive search does not supply a verified excerpt, support our local OCR tolerance setting or populate the local text index.

## Find dated issues at UAB

These three periodicals at the Universitat Autònoma de Barcelona were checked on 2026-12-26 UTC. The counts come from the corresponding checksum lists, independently compared with the issue links and dates on the title cards.

| Series code | Title | Dated numbered issues | Other entries |
| --- | --- | ---: | ---: |
| `teareg` | [Lo Teatro Regional](https://ddd.uab.cat/record/68116) · [checksums](https://ddd.uab.cat/pub/teareg/teareg.sha256) | 308 | 2 |
| `excursionista` | [L'Excursionista](https://ddd.uab.cat/record/73680) · [checksums](https://ddd.uab.cat/pub/excursionista/excursionista.sha256) | 121 | 5 |
| `borinot` | [El Borinot](https://ddd.uab.cat/record/39765) · [checksums](https://ddd.uab.cat/pub/borinot/borinot.sha256) | 182 | 0 |

The 611 dated records exclude two supplements, three indexes and two impossible dates. `skipped` counts unparsed entries before the requested date filter. File availability and text coverage were tested on five PDFs from the first two series. Never assume every issue has a complete text layer. Check the original record and terms for your intended use.

```sh
work=$(mktemp -d)
echo '{"series":["teareg"],"from":"1896-07-11","until":"1896-07-24"}' |
  "$civic" -store "$store" -online search_uab_press > "$work/issues.json"
jq '{manifests, total, next_offset, rows}' "$work/issues.json"
```

Supply up to three distinct series. Dates are inclusive. Continue with `next_offset` as `offset`. The default `limit` is 5, maximum 20. The tool reads one checksum list per series, up to 128 KiB each. Compare manifest hashes across calls. Observe the [repository delay](https://ddd.uab.cat/robots.txt) of two seconds between requests, including across separate CLI processes.

## Save a selected batch and search it offline

Review the returned rows before fetching. The full CLI accepts 1–12 distinct issue rows, up to 32 MiB combined. Use a new directory under an existing private parent. The downloader validates the URL and metadata against the series and filename. It checks each PDF against your supplied digest before writing files. Preserve the discovery response to document where the pins came from.

```sh
jq '{issues: .rows}' "$work/issues.json" |
  "$civic" -store "$store" -online fetch_uab_press -out "$work/pdfs" > "$work/batch.json"
"$civic" -store "$store" import_uab_press -archive "$work/pdfs" < "$work/batch.json"
"$civic" -store "$store" index_newspapers
echo '{"newspaper":"Lo Teatro Regional","from":"1896-07-24","until":"1896-07-24","query":"Barcelona","ocr_tolerant":true,"index":"required"}' |
  "$civic" -store "$store" search_newspapers |
  jq '.rows[] | {page, text_hits, approximate_hits, excerpts}'
```

Keep the PDFs and batch file for repeat imports. Existing files can be imported with the same `issues` array and an accurate `access_date`. The importer rechecks all pins before invoking local Poppler `pdftotext`, then extracts whole issues up to 100 physical pages and 4 MiB of text each. PDF positions can include covers or binding. Use trusted inputs and an isolated environment for native decoders. Disk errors can leave a partial output directory or previously installed immutable captures. Repeating an unchanged import is safe.

The [24 July issue](https://ddd.uab.cat/pub/teareg/teareg_a1896m7d24n233.pdf#page=1) has a misread city name, `BARCKLONA`. Approximate matching retrieves it. The [18 July issue](https://ddd.uab.cat/pub/teareg/teareg_a1896m7d18n232.pdf#page=3) has a printed third page with an empty text layer. Both were checked on 2026-12-26 UTC. Inspect `empty_pages` and the scan before doing extra OCR. With Tesseract, Poppler and the Catalan and Spanish models available, recover this page separately.

```sh
file=teareg_a1896m7d18n232.pdf
jq --arg file "$file" '.access_date as $d | .issues[] | select(.file == $file) |
    del(.file) + {access_date:$d,engine:"tesseract",language:"cat+spa",first_page:3,last_page:3}' "$work/batch.json" |
  "$civic" -store "$store" import_newspaper -archive "$work/pdfs/$file"
"$civic" -store "$store" index_newspapers
echo '{"query":"Servey de fora","mode":"phrase"}' | "$civic" -store "$store" search_newspapers
```

The second text edition preserves the first. Compare `distinct_issue_pages` with `total` before counting pages.
