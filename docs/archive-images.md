# Find and verify archive images

Use `search_archive_images` to discover records and inspect rights. Use `capture_archive_image` only when you want the file. Both require the full distribution with the built-in catalog and `-online`. [`capture_archive`](archives.md) retains its metadata-only behavior. `read_archive_image` verifies previously saved metadata or a JPEG offline. The CLI and MCP tools accept the same JSON.

For multiple subjects, [compare local files with the brief, search for gaps and prepare credits](source-packages.md).

## Discover a record

```sh
civic=bin/0.57.0-rc.1/civic
store="$PWD/.local/archives"
echo '{"archive":"icgc","query":"Exposicio","place":"Barcelona","collection":"vistes","from":"1888","until":"1888","limit":10}' |
  "$civic" -store "$store" -online search_archive_images |
  jq '.rows[] | {identifier,title,place,work_date,record_url}'

echo '{"archive":"commons","query":"Barcelona bombing 1938"}' |
  "$civic" -store "$store" -online search_archive_images |
  jq '.rows[] | {identifier,description,source_date_statement,file_upload_time,rights,eligible}'
```

- **ICGC** accepts keywords and a spatial coverage term independently. An optional collection narrows the search. Send `from` and `until` together as inclusive four-digit years. The publisher interprets its date field and can return uncertain or compound dates. Inspect each `work_date`. Discovery records have no verified license. Select a `collection:number` to inspect its IIIF manifest.
- **Wikimedia Commons** searches file pages. `place` adds search words. Include years as words for discovery. Results may include items without supported JPEGs. Use an exact `File:...` title to inspect a known record. For a thematic category, send `category` without its namespace and optionally a `category_start` sort prefix on page 1. This route replaces keyword search. Add `rights_detail:true` to an exact file request to check a publisher revision and its categories. Page order and availability can change, and the publisher can temporarily reject a busy query.
- **MDC** accepts keywords and exact IIIF record identifiers. A row with a valid ID and no title increments `untitled_skipped`. A malformed identifier still rejects the response. It searches place names as words across fields. Use `collection` to focus on a photographic collection such as `afceccf`. The all-collections search can return manuscripts and letters. As with ICGC, inspect an exact record before requesting media.

Request 1–20 results (default 5), starting with `page` 1. Use `next_page` for the next request, up to 25 pages with the same limit. Send plain public terms. Supply an exact identifier by itself with `archive`. Add `"dry_run":true` to preview a route without a network request or local writes.

## Acquire one image

```sh
meta=$(echo '{"archive":"icgc","identifier":"vistes:2104"}' |
  "$civic" -store "$store" -online search_archive_images)
printf '%s\n' "$meta" | jq '.rows[] | {title,author,contributors,attribution,rights,review,eligible}'
printf '%s\n' "$meta" |
  jq -ce 'select(.rows[0].eligible) | {archive,identifier:.rows[0].identifier,metadata_capture_id:.capture_id,width:512}' |
  "$civic" -store "$store" -online capture_archive_image |
  jq -c '{capture_id}' | "$civic" -store "$store" read_archive_image
```

`metadata_capture_id` pins a verified IIIF manifest or a saved Commons page containing the requested file exactly once. An existing ICGC or MDC `capture_archive` receipt works too. Without the pin the tool first fetches metadata. A dry run without the pin previews only the metadata request. A saved rights conflict blocks new downloads and imports even with an older pin. Historical receipts remain readable. An optional `sha256` checks the image against expected bytes.

For IIIF, `width` requests a 64–4096 pixel JPEG. Omit it for the full IIIF rendition. A rendition can differ from a master scan. The adapter accepts one canvas with one image bound to the exact approved IIIF service. For Commons omit `width` to retrieve the published JPEG original. The file name, byte count and publisher revision checksum must match. Source redirects and arbitrary URLs are refused.

`image.path` is a private path relative to the store. The receipt records the file URL, dimensions, byte count, access date and SHA-256. It also retains the metadata URL, access date and SHA-256. Offline replay verifies the stored bytes, parent metadata and decoded dimensions. Metadata is bounded to 2 MiB per response, images to 16 MiB, 24 megapixels and 12,000 pixels per side. The output contains links and receipts, never image bytes.

### Reuse a local copy

The full CLI can import one existing JPEG from a regular file. Send the same archive, identifier, pinned `metadata_capture_id`, expected image `sha256` and original `access_date` (ISO day), plus the requested width for a resized IIIF image. The importer checks rights, the digest and dimensions. For a resized IIIF image the operator attests the source of the supplied bytes. The receipt labels this path `operator_pinned_import`.

```sh
"$civic" -store "$store" import_archive_image -archive "$jpeg" < "$manifest"
```

## Interpret evidence

A conservative allowlist checks explicit Creative Commons URLs for CC0, CC BY and CC BY-SA. It also recognizes the [Public Domain Mark](https://creativecommons.org/publicdomain/mark/1.0/) in reviewed IIIF records. The mark describes a status and grants no new rights. Unknown or conflicting notices, restricted licenses, missing required credit and generic Commons public-domain labels require manual review. Preserve the author, attribution, work title, rights, record and source links. Check changes, share-alike requirements and local restrictions before publishing. Eligibility is a technical acquisition check.

Commons also has a narrow `commons-pdm/v1` check for historical JPEGs. A search result can trigger inspection but cannot supply this approval. The exact record must corroborate its source, named photographer, date statement (1800–1922), image identity and explicit public domain declarations for both the origin country and the US. The parser requires matching categories, metadata and revision text with a supported template and death year. Missing fields, conflicting statements or unsupported layouts leave the record for review. The date alone never establishes eligibility. Check the revision URL under `rights` and read the [example and limitations](source-packages.md#find-alternatives).

[Timeline search](timeline.md) reads exact saved ICGC and MDC manifests plus saved Commons descriptions. It can extract date mentions from a file title or caption. A Commons `source_date_statement` can describe a digitization or a prior upload. Neither this statement, `file_upload_time` nor the access date establishes when the depicted event took place.

### Source checks

Checked on 2026-12-26. The [ICGC catalog search](https://cartotecadigital.icgc.cat/digital/api/search/collection/vistes/searchterm/Exposicio!Barcelona!1888/field/all!coveraa!datea/mode/all!all!all/conn/and!and!and/maxRecords/10/page/1) returned ten records. The [Roman temple plate](https://cartotecadigital.icgc.cat/digital/collection/vistes/id/2104) yielded a 512 × 677 JPEG. The [MDC photograph](https://mdc.csuc.cat/digital/collection/afceccf/id/18787) carried restricted usage terms, so the reader retained the description only.

The [Commons search](https://commons.wikimedia.org/w/api.php?action=query&format=json&formatversion=2&generator=search&gsrlimit=5&gsrnamespace=6&gsrsearch=Barcelona+bombing+1938&iiprop=url%7Csize%7Ctimestamp%7Cextmetadata%7Cmime%7Csha1&prop=imageinfo) found the [17 March 1938 air raid](https://commons.wikimedia.org/wiki/File:Barcelona_bombing_%281938%29.jpg). Its metadata also mentions 2013 and 2018. The generic rights label triggered review. The [Ramblas 1960 record](https://commons.wikimedia.org/wiki/File:Ramblas_1960.jpg) supplied an eligible CC0 original and a matching revision checksum.
