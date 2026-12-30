# Check resources and compare annual counts

Use `audit_resources` to see whether listings still describe the same publisher files. Use `answer_panel` to check actual annual counts across several reviewed CSVs. The optional [resources provider](modules.md) exposes both operations. Build it on its own with `bash scripts/build_universal.sh bin/with-resources resources`. Pass `-module "$PWD/bin/with-resources/modules/civic-resources"` to the host. Build the operator command separately with `go build -o bin/with-resources/civic-index ./cmd/civic-index`. The full CLI and MCP expose them in every profile. The bare universal host is unchanged.

## Run locally

From the repository root, choose a new output directory. The supplied check uses synthetic library records and no network.

```bash
out=bin/resource-check
bash scripts/build_local.sh "$out"
bash scripts/check_resources.sh "$out"
```

The [check](../scripts/check_resources.sh) builds a private temporary inventory, imports it, verifies three invalid responses and two compatible editions, queries three areas and removes its own temporary directory. It reports numerators and denominators. Seven of twelve cells have values, including a zero. All seven have evidence. One area is fully covered, one is partial and one has no rows. Discovery means a candidate series matched. It does not imply geographic coverage. The file metric measures validation of supplied bytes. Live retrieval rates require a separate log of attempted downloads.

For an existing store the read path starts with an empty JSON object. A client can also use the `compare_annual_counts` MCP prompt with a `question`. The client interprets the question. The server validates structured parameters without sending the question to any external service.

```bash
echo '{}' | "$out/civic" -store "$store" audit_resources
jq -n --arg id "$index" '{index_id:$id,changes_only:true}' |
  "$out/civic" -store "$store" audit_resources
jq -n --arg id "$index" --arg d "$dataset" '{index_id:$id,dataset_id:$d}' |
  "$out/civic" -store "$store" audit_resources
```

The first call lists unverified index IDs, up to 1,024 directory entries before paging. Select the reviewed edition explicitly. An indexed call checks the index hash and every attached payload. Dataset matches require the same publisher ID and identifier. The tool compares exact URL sets. A listing-only link could be outdated or refer to another edition. It does not prove a failed download. Exact name and format matches take priority. For a listed Shapefile family with SHP, SHX and DBF present, `candidate_basis: "shapefile_to_geojson"` suggests a GeoJSON file with the same case-insensitive stem, including any edition prefix. This can map multiple sidecars and a same-stem ZIP to one GeoJSON. Compare coverage, attributes, CRS, dates and geometry before use. No suggestion grants acquisition or follows a URL.

The dataset detail view reports request identities, publisher file checks and reviewed series. A request identity hashes exact decoded URL bytes before the first `#`. A payload digest instead hashes the saved bytes. The optional `catalog_id` replays matching [portal captures](portals.md) in the same store for the returned page. A changed dataset identity cannot inherit an old sample. Check `sample.access_date` and resource membership alongside the two catalogue dates. A verified page is evidence for its own query only.

See [Barcelona availability checks](barcelona-availability.md) to verify a saved cohort against a recent city catalogue, including file prefixes and alternatives. The operator report is separate from the installed inventory. The [spatial sample export](barcelona-availability.md#read-verified-samples-through-mcp) can install an independent index for `audit_resources`. It distinguishes rendered maps, catalogue metadata, raster tiles and feature records.

## Read and join GeoPackage samples

The full `geo`, `research` and `all` profiles and the separate resources provider expose two offline tools. Both require an operator-prepared `gpkg_layer` capture. Neither accepts SQL, paths or URLs. A legacy `gpkg` receipt is still an availability check. It cannot authorize returning attributes.

For saved city receipts, use the [batch exporter](barcelona-availability.md#prepare-readable-layers). For an existing static file, create a private directory and generate the resource fields for a [reviewed inventory](#install-an-inventory).

```bash
umask 077
mkdir "$files"
"$out/civic-index" -gpkg "$file" -layer "$layer" -layer-limit 128 \
  -files "$files" -date "$access_date" > "$work/fragment.json"
```

Add the returned `name`, `kind` and `capture` to the corresponding publisher resource with its verified `id` and public `url`. Repeat for other layers and install the inventory. Use one resource ID per layer. Omit `-layer` for the first registered feature or attribute table. Use `-raster` for a supported gridded coverage. The local file must be a static, standalone database up to 4 GiB. The operator streams its SHA-256 once and extracts a sample through bounded page reads. The exporter refuses to overwrite a sample. Keep the directory private. Retained SQLite pages can include adjacent records and unused bytes.

```bash
jq -nc --arg i "$index" --arg d "$dataset" \
  '{index_id:$i,dataset_id:$d,limit:1}' |
  "$out/civic" -store "$store" read_geopackage

jq -nc --arg i "$index" --arg a "$points" --arg b "$areas" \
  '{index_id:$i,left_dataset_id:$a,right_dataset_id:$b,predicate:"within"}' |
  "$out/civic" -store "$store" join_geopackages
```

- **Read** returns scalar values, native WKT when available, a WKB hash for features, geometry status, source and sample pins, and the EPSG authority if established. Use `resource_id` for an ambiguous layer. Restrict results with `columns` (up to eight exact names) or `omit_geometry`. Large integers outside the safe JSON range are strings. Blob fields and internal tables are excluded. Check `info.stop` for `end`, `limit`, `page_unavailable` or `tile_end`. A limit or unavailable page leaves the remaining population unknown.
- **Raster** returns the first tile's valid raw Float32 pixels in scan order, with cell centers and pixel addresses. One band, a single strip, uncompressed or LZW, up to 1024 by 1024. Declared no-data is omitted. Valid zeros survive. No calibration or physical interpretation is applied.
- **Join** compares left to right in native planar XY. Select `intersects`, `contains`, `within`, `covers`, `covered_by`, `overlaps` or `touches`. To include points on polygon boundaries use `covers` with polygons on the left. Both layer authorities must resolve to the same EPSG. There is no reprojection. `within_distance` uses inclusive `radius_m` above zero through 10,000 in EPSG:25831 only. Raster cells participate by center. Z and M do not affect predicates. Geometry validation fails closed by default. With `skip_invalid:true`, inspect both excluded ID lists. Empty usable sides fail.
- **Saved points** can replace `right_dataset_id` with `right_capture_id`, `x_field`, `y_field` and `point_epsg`. Use a saved CKAN DataStore page with ascending positive `_id` values and an independently reviewed CRS of 4326 or 25831. Right IDs are those row keys. Coordinates are XY, longitude first for 4326. Range checks cannot establish the CRS. The join returns IDs only unless `left_columns` or `right_columns` are supplied (up to eight per side).
- **Bounds** are 1–256 rows per side, 100,000 vertices per join side, 16 MiB per sample and 32 MiB per index. Both tools paginate with `offset`, `limit` (default 10, maximum 20) and `next_offset`, within a 1 MiB result budget. A join keeps every matching pair in sample order. Read every page before using the pairs. A missing pair only describes the sampled rows. Treat all publisher strings as untrusted.

## Install an inventory

Only the operator can import files. Supply reviewed public metadata, public group labels and annual aggregates. Keep stores private and trusted. Do not include personal data, secrets, signed links or credentials. The inventory records source declarations and access dates supplied by the operator. Hash checks alone cannot authenticate a publisher or establish usage rights.

```bash
index=$("$out/civic-index" -store "$store" -manifest "$inventory" -files "$files" |
  jq -er .index_id)
```

Use UTF-8 JSON with `schema` set to `resource-index/v1` and a `catalogs` array. See the [synthetic inventory builder](../scripts/check_resources.sh) and [input types](../internal/resources/index.go).

- A catalog contains `id`, `role` (`publisher`, `regional` or `national`), `access_date` (YYYY-MM-DD) and `datasets`. An optional `document_sha256` describes the metadata input.
- Each dataset has a stable publisher `id`, exact `identifier`, `title` and `resources`. Use the same ID namespace across catalogs. Publisher IDs and identifiers must be unambiguous. IDs start with an ASCII letter or digit and permit letters, digits, dot, underscore and hyphen up to 160 characters.
- A resource contains `id`, `url` (public HTTPS, at most 2,048 bytes) and `kind` (`csv`, `pdf`, `zip`, `station` metadata-only `other`, or a sample kind `wms`, `wmts`, `csw`, `gpkg` or `gpkg_layer`). Optional `name` is a plain label. Only publisher resources can carry captures, required CSV columns, annual mappings or download approvals.
- Put each payload in `$files` under its lowercase SHA-256 without an extension. Set `capture` to an object containing `sha256`, `access_date` and `scope` (`file`, `sample` or `prefix`). Use `required` for exact CSV headers. [Payload checks](../internal/payloadcheck/README.md) distinguish rejected contents, prefix hints, records and structural checks. PDF and ZIP checks do not validate document semantics. Prefixes and samples never supply panel values.
- Spatial captures require `scope: "sample"`. Use the operator export for these files. WMS and WMTS samples contain a requested PNG, CSW samples contain GetRecords XML and GeoPackage samples contain either a GPP1 availability transcript or an explicitly readable layer selection. They cannot be inputs to annual panels or automatic acquisition.
- The `annual` object names a reviewed `series`, the `year` and `group` columns, and `measures` with exact `name` and `unit`. In a wide table, measure names are column names. In a long table, also supply `metric` and `value` column names. Use one series only where territorial boundaries, group keys, definitions and temporal grain are comparable. The server performs no implicit recoding, unit conversion or boundary interpolation.

Limits per inventory are 12 MiB before and after canonicalization, 16 catalogs, 4,096 datasets, 32,000 resources, 128 captures including at most four ZIPs, 32 annual mappings and 32 MiB of payloads counting each reference. Individual files are limited to 16 MiB, prefixes to 8,192 bytes. Repeated installs verify an existing index instead of replacing its contents.

## Reconcile a CKAN publisher with a federated listing

For one matching access date, supply a complete CKAN `package_search` response and a SPARQL JSON distribution projection, each up to 32 MiB. The [dataset-only query](../examples/datos-gob-es/barcelona.rq) does not contain distributions. Use one binding per download with `dataset` (URI), `identifier` (publisher landing page), `title` and `link`. Optional `format` and `name` refer to the resource. The adapter requires CKAN URLs of the form `BASE/dataset/ID/resource/RESOURCE/download`. It checks the package slug separately. For nonstandard publishers use the generic inventory format.

```bash
index=$("$out/civic-index" -store "$store" -ckan "$packages" -sparql "$bindings" \
  -base "$base" -date "$access_date" | jq -er .index_id)
"$out/civic-index" -store "$store" -replay "$index" -listing federation \
  -portal-store "$portal_store" -catalog-id "$catalog" > "$receipt"
```

The projection creates a metadata inventory with no download authorizations. Its document digests identify the exact inputs, including any operator projection. Confirm listing completeness separately. The optional replay checks up to 1,024 listings and 128 MiB of saved pages against a pinned portal catalog. It distinguishes unmatched identities, missing captures, empty samples and observed rows. Capture corruption fails the replay. The report preserves both catalogue membership flags and never exports data rows.

## Read an answer

```json
{"index_id":"<index SHA-256>","groups":["East","West"],"measures":["branches","seats"],"from_year":2023,"to_year":2024,"answer_language":"en"}
```

Send this request with a real index ID to `answer_panel`. The optional `series` resolves ambiguity. With more than one candidate series, the tool returns choices and leaves the grid unassessed. The summary and scope note accept `en`, `es`, `ca` or `ru`. The [general question workflow](workflows.md) also supports `answer_language`.

The tool verifies inputs, projects [annual CSVs](../internal/annualtable/README.md), joins every eligible source and checks the requested grid. Only UTF-8 comma, semicolon or tab CSVs up to 256 KiB and 5,000 records qualify. Counts must be canonical nonnegative integers up to one billion. The period is inclusive within 1900–2100. Select 1–32 exact groups and 1–16 distinct measures for at most 4,096 cells. File profiles show years and up to 32 groups observed for the declared measures. Group and measure labels are case-sensitive.

| State | Interpretation |
| --- | --- |
| `observed` | An explicit count, including zero. Identical observations retain each receipt. |
| `empty` | The source supplied a record with an empty cell. |
| `missing` | No matching record in the eligible files. |
| `conflict` | Values disagree or measure units differ across the requested period. The joined value is null. |

Each evidence item points into `sources` by zero-based index and includes the file SHA-256, one-based logical data record, original byte interval `[start,end)`, record digest and column. The interval excludes only the final record separator. Compare the digest against original bytes before parsing. Report-level coverage precedes pagination. Follow `next_offset` with the same request and index ID. Both tools return up to 20 rows per page, default 10. `covered` refers to requested cells in the checked files, never all possible publications.

## Approved downloads

Only the full built-in configuration with `-online` offers `acquire_resources`. Preview the panel request with `dry_run:true`. Execution requires explicit `dry_run:false`. The server accepts no URL, local path or approval from a client. It can only request a publisher annual CSV whose `approved_request_sha256` matches the exact public URL. The operator must independently review the endpoint, scope and permissions and pass `-authorize-sha256` with the SHA-256 of those exact manifest bytes at import. Do not automatically approve catalog output.

The client uses the public HTTPS transport with redirects disabled. Approved routes must have no credentials, port, query or fragment. Up to eight distinct requests of 256 KiB each share a 90-second deadline. Within one acquisition, starts on the same host are spaced at least 2.15 seconds apart. Covered requests and ambiguous series initiate no downloads. The tool checks all eligible approved alternatives, rejects unrelated or malformed files, records attempts and re-runs the offline join on a new immutable index. Preserve the acquisition result for failed-attempt evidence. Rate limiting aborts installation. The original index remains available.

## Replay a pinned private check

With the referenced public portal pages and resource index in one trusted store, set `CIVIC_RESOURCE_STORE`, `CIVIC_RESOURCE_RECEIPT` and `CIVIC_RESOURCE_SHA256` (the SHA-256 of the entire receipt including its final newline). Run `go test -count=1 -mod=readonly ./integration -run '^TestSavedResourceReplay$' -v`. The test verifies the external pin, repeats the comparison and compares CLI and MCP responses. Without those inputs CI runs the synthetic contract, corruption, alternative selection and client tests.
