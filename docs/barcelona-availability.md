# Check Barcelona dataset availability

`civic-bcn-check` is an operator command for a fixed cohort. The cohort comes from a saved [resource replay](resources.md). The publisher input is a complete [Open Data BCN package search](https://opendata-ajuntament.barcelona.cat/data/api/3/action/package_search?rows=1000&sort=name%20asc) (checked 2026-12-30). A fresh search can contain additional datasets. The report follows only the replay IDs, in order.

## Run and repeat

Use a private working directory and trusted public inputs. Review the catalogue and its access requirements before using `-online`. Supply `packages`, `replay` and a new private `work` directory. Keep all outputs out of version control.

```bash
umask 077
mkdir "$work"
go build -mod=readonly -o "$work/check" ./cmd/civic-bcn-check
check=("$work/check" -catalog "$packages" -replay "$replay" -out "$work/receipts")
"${check[@]}" -online > "$work/report.json"
"${check[@]}" | cmp - "$work/report.json"
jq '{counts,previously_unsampled}' "$work/report.json"
```

Omitting `-online` forbids network access. Use one process per directory. Reusing the directory resumes missing requests and rechecks existing receipts against the exact route, byte length and SHA-256. A changed input, missing payload or digest mismatch fails verification. Start with a new directory for a fresh observation. Pin the completed report separately. The cache and its operator remain trusted. Checksums alone cannot authenticate a response.

Two options extend the original file checks. For map services and larger files see [spatial checks](#check-map-services-and-larger-geopackages).

- `-small-files` allows an additional complete read of a structural GeoPackage or 7z sample when the advertised size is at most 2 MiB. The bytes must start with the verified prefix. For 7z this uses the existing `bsdtar` reader for a single regular CSV member with an exact name or the same explicit `YYYY_MM_` prefix, streams at most 128 MiB of expanded content, and samples the leading 128 KiB. No archive member is written to disk.
- `-cartobcn` allows a public SHP resource to redirect once to the HTTPS CartoBCN product service on `w20.bcn.cat`, path `/CartoBCN/getFile.ashx`. Only a single `prod` parameter of the form `digits.BARCELONA.digits` is accepted. A different receipt key isolates these checks from default SHP probes. No plaintext HTTP, user information, free-form host, token or further redirect is allowed.

## Check nontechnical fields

The availability report keeps `row_keys` unchanged. Use a separate `bcn-field-audit/v1` to examine substantive columns. Reuse the same `check` command, inputs, receipts and availability flags as the original run. Set `catalog_date` to the actual UTC date the package search was retrieved.

```bash
refresh=(-refresh-dir "$work/fields" -catalog-date "$catalog_date")
"${check[@]}" "${refresh[@]}" -online > "$work/fields.json"
"${check[@]}" "${refresh[@]}" | cmp - "$work/fields.json"
jq '{requested,profiled,rows,field_count,nonempty_fields,issues}' "$work/fields.json"
id=$(jq -er '.items[0].capture_id' "$work/fields.json")
jq -nc --arg id "$id" '{capture_ids:[$id],include_field_profile:true}' |
  "$out/civic" -store "$work/fields/store" profile_portal
```

The original availability receipts are replayed offline even during refresh. Each eligible public DataStore resource gets a separate five-row request sorted by `_id`, at most 512 KiB per response, within the 96 MiB session budget. The new directory holds private raw responses, timestamps, hashes and native portal captures. A repeat without `-online` verifies the saved captures and never installs a missing one. For an earlier saved replay, use `-field-store "$old_store"` alone. Compare access dates, first keys, resource IDs, totals and issues. Equal totals or row keys cannot establish unchanged values.

Counts exclude `_id` and `_full_text` and sum fields per dataset. Empty means a present null or blank string. Missing means the key was absent from the row. Nonempty includes zeros and possible marker strings such as `..` or `N/A`, flagged separately. The field summary reports observed JSON types separately from declared types and contains no cell values. This is a leading sample, with no inference about the rest of the table, units, accuracy or representativeness.

## Prepare readable layers

Replay verified receipts offline. Use the same availability flags as the original run. Review access and reuse before making the resulting index available to a client. Use a new private export directory. The store below co-locates saved point pages and the layer index for optional joins.

```bash
"${check[@]}" -layer-dir "$work/layers" -layer-limit 128 | cmp - "$work/report.json"
store="$work/fields/store"
index=$("$out/civic-index" -store "$store" -files "$work/layers" \
  -manifest "$work/layers/manifest.json" | jq -er .index_id)
```

The exporter pins the exact retained source bytes (which may be a prefix), declared database length and the compact selection separately. It records the first selected layer per verified GeoPackage. It never pads missing pages. The [layer tools](resources.md#read-and-join-geopackage-samples) verify the selected blocks on each read. A compact sample alone cannot prove membership of a block in an unseen file. Keep the original receipts and source for that check. Legacy `-sample-dir` indexes retain their original scope.

## Read the report

`bcn-availability/v1` records both input hashes and the selected options. Each dataset includes its prior status, attempts, selected resource ID when applicable, and a result. Each attempt retains the route, UTC request timestamp, HTTP status, size, range, digest and parser outcome when available. `complete` describes the bytes of that HTTP response or resource. A complete DataStore page can still be only two keys.

| Result | What was verified |
| --- | --- |
| `row_keys` | The same DataStore resource returned one or two ordered technical `_id` values. Business columns were not requested. |
| `rows` | A file or prefix contained one or more complete records. Counts are limited to what the parser inspected. GeoPackage stops at the first qualifying record. A ZIP may contribute just one member. |
| `structure` | A recognizable container, document, service description or text was present. A data record was not established. |
| `empty` | The checked resource had an explicitly empty collection, archive or header-only table. Other releases may contain records. |
| `review` | A request or content check did not establish a usable sample. Inspect the reason and status. A refused redirect is inconclusive about the destination. |
| `restricted`, `unsupported`, `not_listed` | No eligible public route, no supported format, or the ID was absent from the publisher snapshot. |

The checker prefers the previous resource, then DataStore, then supported file formats and smaller public files. It initially tries at most two resources per dataset. After a refused ZIP alias it prefers the first other eligible publisher-listed ZIP over an adjacent size. An earlier release or a different layer remains a separate observation. Inspect `selected_resource_id` and `previous_resource_id` before using it. A historical archive cannot establish live feed availability. The check does not infer schema stability, equivalent geometry, usable schedules, full coverage or rights. It does not install portal pages or alter earlier snapshots.

## Default limits

The catalogue is limited to 32 MiB and 1,000 datasets, the replay to 4 MiB and 1,000 IDs. Dataset and resource UUIDs must agree with the exact city download route. Inactive and token-marked resources are excluded. Static aliases require the same publisher, an approved directory and the advertised filename. Prefixes stop at 128 KiB, or 512 KiB for GeoPackage, ZIP and the optional SHP checks. DataStore responses stop at 32 KiB. A server ignoring a range cannot remove the local cap.

One worker starts requests at least 2.15 seconds apart. Each request has a 15-second deadline. HTTP 429 or 503 adds at least 20 seconds of cooldown and honors longer Retry-After delays. Repeated throttling, a long cooldown or three consecutive transport failures stop further reads. Each invocation allows at most 1,500 requests and 96 MiB of response bodies including size probes. Prefixes can contain public source fields. Keep them private and remove them when no longer needed.

## Check map services and larger GeoPackages

Use the same pinned inputs and private receipts as above. Copy an older receipt directory into a new workspace to leave the original intact. Both options are opt-in. The first command below can contact the publisher for missing receipts. Omit `-online` to require existing receipts.

```bash
geo=("${check[@]}" -small-files -cartobcn -services -large-gpkg)
"${geo[@]}" -online > "$work/geo.json"
"${geo[@]}" -sample-dir "$work/samples" | cmp - "$work/geo.json"
jq '{counts,previously_unsampled}' "$work/geo.json"
```

With either option the report uses `bcn-availability/v2`. Original attempts remain visible. Inspect the selected resource and the last attempt to distinguish a different edition, a working endpoint, and an observed record. Without the new options the v1 report layout is unchanged.

### Map services

`-services` uses [reviewed bindings](../cmd/civic-bcn-check/services.go) for public municipal resources whose ordinary checks ended only in refused redirects. The CKAN resource UUID, dataset slug and format must match. These routes come from the [Barcelona Geoportal service catalogue](https://www.barcelona.cat/geoportal/en/applications/main-applications/service-catalog) and [municipal catalogue service](https://www.barcelona.cat/geoportal/es/aplicaciones/aplicaciones-principales/catalogo-de-servicios) checked on 2026-12-30. Neither XML links nor redirect targets supply a destination. Only fixed HTTPS services on `w133.bcn.cat` and `geo.bcn.cat` are queried. A changed binding needs review.

The checker parses a complete GetCapabilities response, confirms the operation and checks a real sample. Service responses are capped at 2 MiB apiece. An exception document, a missing layer, a partial response or a uniformly colored or transparent image cannot establish a map sample.

| Service | Probe | Positive result |
| --- | --- | --- |
| WMS 1.3.0 | GetMap for a named layer, EPSG:25831, 512 × 512 pixels. Try 100 m and 600 m central windows, then a 1 km waterfront window, continuing only on blank images. | `map` for one nonuniform image |
| WMTS 1.0.0 | GetTile at 2.17° E, 41.39° N on the advertised Web Mercator matrix closest to 1:35,000 within the supported range. Check tile limits and dimensions. | `map` for one nonuniform tile |
| CSW 2.0.2 | GetRecords with an explicit namespace, up to two brief records. Validate the returned identifiers and counts. | `catalogue` for metadata records |

A capabilities document alone is `structure`. A successful map checks one view. It establishes neither vector access nor completeness, positional accuracy or subject matter. The city plan uses a named map proxy layer. The base guide uses WMTS. The topographic probe uses the 1:1,000 WMS and says nothing about the historical series or the separate download.

### GeoPackage samples

For one immutable local database use `"$work/check" -gpkg "$file"` with no other flags. The result is a `gpkg-sample/v1` classification. The reader uses 64-bit offsets and reads at most 16 MiB of SQLite pages. It checks the header against the exact file length and walks the relevant table and overflow pages without executing SQL. Do not pass an incomplete prefix as a complete file or a database with unmerged sidecar changes.

`-large-gpkg` applies to a public city download larger than 2 MiB and at most 192 MiB, when the initial 512 KiB did not contain a required page. First try the extended reader on that prefix. If necessary, request a single identity-encoded response from the original endpoint. Require the declared length, verify the prefix and spool only through the furthest requested byte. A distant page can require nearly the entire file even when very few pages are parsed. The additional budget is 12 requests and 320 MiB per invocation with a 90-second deadline per stream. The original request pacing, cooldown and global request limit still apply. New stream receipts hash exactly the retained bytes. Check `complete` before using a digest as a whole-file pin.

A verified feature or attribute record contributes `rows`. A tile contributes `tile`. Raster checks cover PNG and JPEG framing and a narrow single-band, single-strip float32 TIFF profile for gridded coverage with uncompressed or LZW data. This checks one supported record. It does not validate the topology of a whole layer, derive pixel values, extract all features or establish that a failed sample represents an empty table.

### Read verified samples through MCP

`-sample-dir` works offline and requires a new private directory. It projects only successful extended attempts into a separate publisher index. The index date is the latest included observation date, and its document digest covers the exact v2 report with LF. Each resource has its own capture date. Keep the report and receipts for the complete history. The sample index contains no network approvals.

```bash
index=$("$out/civic-index" -store "$store" -files "$work/samples" \
  -manifest "$work/samples/manifest.json" | jq -er .index_id)
jq -n --arg i "$index" '{index_id:$i,limit:20}' |
  "$out/civic" -store "$store" audit_resources
jq -n --arg i "$index" --arg d "$dataset" '{index_id:$i,dataset_id:$d}' |
  "$out/civic" -store "$store" audit_resources
```

Use a [local build](resources.md) for `out`, a private store for `store` and an exact returned dataset ID for `dataset`. The same JSON works in the MCP tool `audit_resources`. Read `file.check.level` and `file.check.reasons` alongside `file.state`. Images and raster tiles have zero data rows. CSW rows count catalogue records. A capture hash identifies the exact retained sample. Service samples contain the final response bytes and use the exact sample URL. The capabilities, matrix selection, failed attempts and original municipal links remain in the operator report. GeoPackage samples retain only the checked pages and their offsets in a GPP1 transcript. Reopening an index verifies each sample hash and replays its content checks. This cannot authenticate the publisher, prove a page belonged to an unseen file revision or confer usage rights.

The sample index is capped at 128 resources and 32 MiB in total with 16 MiB per sample. GPP1 binds the exact read sequence, so changing that sequence requires a new format version. Keep even small samples private.
