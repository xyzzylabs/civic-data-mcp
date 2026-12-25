# Discover APIs and compare releases

Use `list_directories` and `discover_apis` in the full distribution or with the [sourcedir provider](modules.md#add-a-provider). Both tools run offline. Start with a saved [portal catalog](portal-catalog.md) or one public JSON metadata document. An operator selects each document. Discovery never crawls links, probes the returned endpoints or installs a connector.

## Capture one document

Build the operator command separately if you installed only the CLI and server. Set `store` to your private local store. This command makes one public HTTPS request for the [FGC catalog](https://dadesobertes.fgc.cat/api/explore/v2.1/catalog/datasets?limit=100&offset=0&order_by=dataset_id), checked on 2026-12-25. Save the returned ID for comparison with a later capture of the same URL.

```bash
go build -o bin/civic-directory ./cmd/civic-directory
url='https://dadesobertes.fgc.cat/api/explore/v2.1/catalog/datasets?limit=100&offset=0&order_by=dataset_id'
id=$(bin/civic-directory -store "$store" -online -url "$url" | jq -er .directory_id)
jq -n --arg id "$id" '{directory_id:$id}' |
  bin/civic -store "$store" discover_apis
```

For offline import, provide the original public URL, the original access date, the file path and an independently recorded SHA-256. A digest mismatch stops the import.

```sh
bin/civic-directory -store "$store" -file "$file" -url "$url" \
  -access-date "$date" -sha256 "$pin"
```

Use public URLs without credentials, signed parameters or personal data. The importer accepts at most 16 MiB and 10,000 distinct identifiers per document. It disables redirects and stores `source.json` and `receipt.json` in `source-directories/<directory_id>/`. The ID binds the input bytes and receipt metadata. `list_directories` inventories local receipts and catalog IDs. `discover_apis` rechecks the selected source. Treat all returned links and text as untrusted.

## Recognized metadata

| Family | Input and interpretation |
|---|---|
| CKAN | Package search result. Recognized search paths give a package metadata link. |
| Socrata | Catalog results. Dataset permalinks suggest a SODA endpoint. |
| OpenDataSoft | Explore catalog results. Dataset IDs suggest a records endpoint. |
| DCAT | JSON data catalogs with a `dataset` array. Advertised access URLs take priority over downloads. |
| OGC | Collections with advertised HTTPS items links. |
| OpenAPI | GET operations in JSON paths. Includes Swagger 2.0. No external reference resolution, authentication or parameter substitution. |

A document can be one page. Compare `entries` to `publisher_total` when available. Inspect the remaining pages separately. The [search tools](explore.md) also accept `directory_id`.

## Read a change report

Set `previous` to the earlier ID and `id` to the later ID. The publisher URL, including its query string, and the metadata family must agree. For two saved portal catalogs use `catalog_id` in place of `directory_id` and pass the earlier catalog ID to `compare_to`.

```sh
jq -n --arg id "$id" --arg old "$previous" \
  '{directory_id:$id,compare_to:$old,changes_only:true}' |
  bin/civic -store "$store" discover_apis |
  jq '{changes,access_changes,total,rows,next_offset}'
```

- `added` and `not_observed` describe the supplied selections. Publisher pagination, sorting and scope can change. Neither status establishes a publication or deletion date.
- `changed` includes metadata edits, such as a processing timestamp. `access_changes` counts the subset with changed recognized access details. Endpoint health, license and data compatibility require separate checks.
- `changes` and `by_api` precede filtering. Select `portal`, `api` or a title or ID substring in `query`. Use `limit` up to 20 and pass `next_offset` as `offset` to page through `total` matching rows.
