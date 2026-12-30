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
| datos.gob.es | [Official SPARQL JSON](https://datos.gob.es/en/ejemplos-sparql) from `https://datos.gob.es/virtuoso/sparql`. One dataset per row. The HTTPS catalog record is metadata, not a file or a verified API. |
| OGC | Collections with advertised HTTPS items links. |
| OpenAPI | GET operations in JSON paths. Includes Swagger 2.0. No external reference resolution, authentication or parameter substitution. |

A document can be one page. Compare `entries` to `publisher_total` when available. Inspect the remaining pages separately. The [search tools](explore.md) also accept `directory_id`.

## Find Barcelona records through datos.gob.es

The [example query](../examples/datos-gob-es/barcelona.rq) requests Spanish titles for one publisher, not everything in Barcelona. Use one explicit operator GET, then search the local directory with the CLI or MCP. No publisher link is followed. Checked on 2026-12-30: 555 distinct records. The query has a 1,000-row cap; there is no guarantee of future completeness.

```sh
query=$(jq -Rs -r 'rtrimstr("\n") | @uri' examples/datos-gob-es/barcelona.rq)
url="https://datos.gob.es/virtuoso/sparql?query=$query&format=application%2Fsparql-results%2Bjson"
id=$(bin/civic-directory -store "$store" -online -url "$url" | jq -er .directory_id)
jq -n --arg id "$id" '{directory_id:$id,origin:"directory",query:"carriles bici",limit:5}' |
  bin/civic -store "$store" search
```

The projection requires `dataset` and `publisher` URIs with matching publisher codes and a nonempty `title` literal. Optional columns: `areas`, `identifier`, `modified`. Other projections, duplicate IDs, empty results and HTML are not directories. Use `discover_apis` with the directory ID to inspect a `catalogue_record`, then check availability and terms with the [publisher](https://opendata-ajuntament.barcelona.cat/data/dataset/carril-bici) separately. A failed request is not an empty catalog. Public reference links and the endpoint were checked on 2026-12-30.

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

## Use documentation as evidence

Pass saved directory IDs to the [semantic catalog](semantics.md). The internal directory reader verifies the receipt and source bytes, then extracts documentation from a fixed selection of metadata fields. Existing directory IDs and the output of `discover_apis` are unchanged. The reader never executes HTML, opens attachments or follows references.

The extraction separates descriptions for the dataset from descriptions for a specific column. It reads CKAN notes and translations, Socrata resource descriptions, OpenDataSoft default metadata, DCAT and OGC descriptions and OpenAPI GET operation descriptions. For columns, it recognizes Barcelona's numbered CKAN extras, OpenDataSoft field descriptions and Socrata description arrays paired with their exact field names. It excludes Socrata's automatically generated `:@computed_region_` columns. Duplicate names and mismatched arrays cannot support a column match. Field paths are relative to the selected record, with zero-based array positions.

To check a phrase, locate `source-directories/<directory_id>/source.json`, select the record by dataset ID and follow the field path. The [text reader](../internal/sourcedir/documentation.go) extracts text tokens, ignores markup and embedded scripts, and folds whitespace. Phrase offsets are UTF-8 byte positions in that normalized field. Use the field digest to check that the text is identical before applying the offsets.

Extraction keeps at most 256 fragments and 64 KiB of normalized text per record. The source field limit is 128 KiB. It skips whole oversized fragments, arrays of more than 16 translations, and column lists above 1,024 entries. The `limited` flag indicates omitted or ambiguous evidence. An absent hint leaves the method unresolved.

A CKAN record may link directly to a dataset on `analisi.transparenciacatalunya.cat`. The reader recognizes selected HTTPS dataset pages and resource URLs in `url` and in each resource's `original_url` and `url`. It retains the first field path for each of up to 16 distinct dataset IDs and discards query strings. The link can point to a filtered selection. Verify coverage and methodology before comparing observations.

## Interpret publisher revision fields

The [directory reader](../internal/sourcedir/revisions.go) extracts publisher timestamps only from verified metadata. The receipt's `access_date` identifies the capture day. Publisher fields can describe earlier processing events and can lack a timezone. The reader preserves the printed timestamp and exact field path. Unrecognized or missing fields leave the corresponding time unknown.

| Publisher field | What the reader records |
| --- | --- |
| CKAN `metadata_modified` | Package metadata timestamp |
| CKAN `resources[N].last_modified` | Resource timestamp tied to a single resource ID |
| Socrata `resource.data_updated_at` | Publisher's data update timestamp |
| Socrata `resource.metadata_updated_at` | Metadata update timestamp |
| Socrata `resource.updatedAt` | Update of unspecified scope |
| OpenDataSoft `metas.default.metadata_processed` | Metadata processing timestamp |
| OpenDataSoft `metas.default.data_processed`, `metas.default.modified` | Processing or modification timestamps with unknown effect on values |

CKAN resource indices are zero-based and relative to the selected dataset. Compare resource IDs across editions because order can change. IDs must be unique within the entry. The reader omits resource timestamps for arrays exceeding 1,024 entries. It never uses the newest sibling's timestamp to date another resource.

OpenDataSoft `metas.default.records_count` supplies the publisher's dataset row count when it is a nonnegative JSON integer. Missing counts remain unknown. The catalog's `total_count` counts datasets and has a different scope. Neither a changed processing time nor an unchanged record count determines whether values changed. Check [matched observations](sample-comparison.md) separately.
