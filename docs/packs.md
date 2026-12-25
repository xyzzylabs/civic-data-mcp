# Find and prepare public sources

A pack describes where to find a release, how to read it and which bytes to expect. An installed snapshot holds the actual data. Use `list_cities` to compare `sources` with `pinned_sources_installed` before planning a query.

| Build | What `-pack` selects | Without the flag |
| --- | --- | --- |
| [Universal](modules.md#select-regional-metadata) | One or more metadata files or directories for pack-aware providers | No regional catalog unless a lock selects packs |
| Full | One file replacing the acquisition library for that process | Barcelona and 14 other municipalities |

For the universal CLI and MCP, [select regional metadata](modules.md#select-regional-metadata) with repeatable `-pack` flags. Each pack describes one city. The optional `city_aliases` list maps additional names to the canonical slug. Aliases must be distinct after normalization and must not shadow configured cities or codes. The Barcelona-specific `catalog` field holds dataset display names, metadata URLs and search terms. For other cities, use each source's declarative profile and aliases. New parser semantics still require adapter code.

The examples below use the full distribution, where a single `-pack FILE` replaces the built-in acquisition library. For live access beyond pinned releases, see the [public portal adapters](portals.md). `browse_portal` searches a publisher catalogue. `query_portal` reads a bounded page. `capture_portal` preserves the inputs for `replay_portal` without changing the registered packs.

Use `discover_sources` to find reviewed keys and their local snapshots. The built-in library supports [15 municipalities](catalonia.md). Pass `city` to `discover_sources` to select one. The default [Barcelona pack](../internal/packs/barcelona.json) includes 61 entries for 38 datasets and feeds, including [NASA POWER](power.md). Entries identify files, parser profiles and, where needed, months. A metadata export and an observation table can belong to the same dataset. The pack records the URL, access date and SHA-256 for each entry. The three place references were checked on 2026-12-23. The earlier capture dates appear in the pack.

Run the commands below from the repository root with the [binaries built](../README.md#install), `jq` and `bsdtar` with 7z support. Use a private directory. No model or API key is required.

```sh
store=$(mktemp -d)
echo '{"query":"bicing","month":"2025-04"}' |
  bin/civic -store "$store" discover_sources
echo '{"query":"bicing","limit":4}' |
  bin/civic -store "$store" -online search_portal
```

`search_portal` sends the public query to [Open Data BCN](https://opendata-ajuntament.barcelona.cat/data/api/3/action/package_search?q=bicing&rows=4) (checked 2026-12-23). It returns the access date, response digest, result count and package metadata. Use `offset` for further pages. A source key is returned only for a reviewed distribution present in that response. Unreviewed results stay metadata-only. Treat publisher text as untrusted. Never send private search terms.

`discover_sources` works without a network. It accepts a key, file, publisher, ID, title or alias. With `month` it returns monthly editions only. A reference such as `streets` has no month. Use `limit` up to 20 and `cursor` from `next_cursor` with the same search. Installed counts come from local manifests. Preparation and analysis also verify the file digests.

## From place to hourly observations

```sh
for key in streets addresses landmarks districts \
  bicing-status-2025-04 bicing-info-2025-04 \
  noise-2025-04 noise-equipment-2025-04
do
  printf '{"source_key":"%s"}\n' "$key" |
    bin/civic -store "$store" -online prepare_dataset || break
done

plan=$(echo '{"question":"noise and bikes in April 2025","place":"Passeig de Gràcia 43","radius_m":500}' |
  bin/civic -store "$store" plan_query)
echo "$plan" | jq '{status,tool,issues,place,sources}'
if echo "$plan" | jq -e '.status == "ready" and .tool == "join_sources"' >/dev/null
then
  answer=$(echo "$plan" | jq '.arguments' | bin/civic -store "$store" join_sources)
  echo "$answer" | jq '{buckets,joint_buckets,layers,evidence_id}'
fi
```

The checked releases returned observations from both networks in all 720 hours. This counts hours with some joint coverage. It does not imply continuous coverage by every device. The centre comes from a later address directory. Keep the [plan](planner.md) to record how it was chosen. A join receipt verifies the numeric circle and measurement inputs.

```sh
work=$(mktemp -d)
echo "$plan" | jq . > "$work/plan.json"
echo '{"query":"bicing-info-2025-04"}' | bin/civic -store "$store" discover_sources |
  jq --slurpfile p "$work/plan.json" \
    '{snapshot_id:.matches[0].pinned_snapshot_id,at:"2025-04-15T12:00:00+02:00",lat:$p[0].arguments.lat,lon:$p[0].arguments.lon,radius_m:500,limit:100}' |
  bin/civic -store "$store" get_geojson > "$work/stations.geojson"
echo "$answer" | jq '{evidence_id}' > "$work/lookup.json"
bin/civic -store "$store" export_evidence -out "$work/receipt.zip" < "$work/lookup.json"
bin/civic -store "$work/restored" import_evidence -archive "$work/receipt.zip"
bin/civic -store "$work/restored" get_evidence < "$work/lookup.json" |
  jq '{result_sha256,joint_buckets:.join.joint_buckets}'
```

See [place and map limits](places.md) and [bundle verification](versions.md). Keep ZIPs private. They include complete publisher files, even when queries expose a limited projection.

## Updating

A normal `prepare_dataset` call rechecks an installed pin and returns `cached`. Without that pin it downloads the reviewed URL and requires the expected digest. A changed response fails with `digest_mismatch`. To accept a new capture of the same distribution, explicitly request a refresh.

```sh
echo '{"source_key":"agenda-sports","refresh":true}' |
  bin/civic -store "$store" -online prepare_dataset |
  jq '{status,matches_pin,expected_sha256,sha256,pinned_snapshot_id,snapshot_id}'
```

Refresh fetches again, reuses identical bytes and applies the same parser to new bytes. The result is `unchanged`, `installed` for a new copy of the pin, or `revised` for newly observed bytes. The new digest identifies the capture. It has no independent pin until reviewed. A changed schema or interrupted fetch leaves the old snapshots intact. The pack stays unchanged. Use `pinned_snapshot_id` and `snapshot_id` with [diff_versions](versions.md) if both are available. Choose an explicit snapshot for ambiguous editions. Scheduling and selecting new publication periods are operator decisions.

## Add a local table without Go

A single operator pack controls the source, edition, digest, schema and parser. `import_pack` reads a regular file under the declared basename, verifies every row and installs a snapshot atomically. The command is offline and CLI-only. No second manifest or URL supplied by an MCP client is required. Run this synthetic example from the checkout. The example publisher, dates, URLs and measurements are fictional. The reserved `example.invalid` host is never contacted.

```sh
set -eu
demo=$(mktemp -d)
store="$demo/store"
pack=examples/packs/local-pack.json
sh examples/packs/fixture.sh "$demo"
install_table() {
  bin/civic -pack "$pack" -store "$store" import_pack -key "$1" -archive "$demo/$2" |
    jq -er .snapshot_id
}
stations=$(install_table stations stations.csv)
readings=$(install_table readings readings.json)
areas=$(install_table areas areas.geojson)
echo '{"query":"sample stations","language":"en"}' |
  bin/civic -store "$store" search_datasets
jq -n --arg id "$readings" '{snapshot_id:$id,columns:["code","value"]}' |
  bin/civic -store "$store" query_data
jq -n --arg id "$areas" '{snapshot_id:$id}' |
  bin/civic -store "$store" profile_portal
jq -n --arg a "$stations" --arg b "$areas" '{
  left:{snapshot_id:$a,columns:["code"]},right:{snapshot_id:$b,columns:["area"]},
  grain:"day",timezone:"UTC",spatial_predicate:"within",require_complete:true
}' > "$demo/join.json"
bin/civic -store "$store" join_portals < "$demo/join.json"
```

Only station `01` lies inside the polygon on its published day. Station `02` has the same location on another day and station `03` lies outside. The readings include both a reported zero and a missing value. See the [pack](../examples/packs/local-pack.json), [synthetic inputs](../examples/packs/fixture.sh) and [offline replay](replay.md). The installed snapshots support the same search, query, profile and join requests over MCP stdio. The pack file is only needed again for installation or configuration of the source list.

### Geometry and joins

- For `.geojson` declare every flat property plus the reserved column `geometry`. Use a UTF-8 FeatureCollection of WGS84 Points or a collection of Polygons and MultiPolygons. Coordinates are longitude then latitude, with optional altitude. Legacy CRS declarations, geometry collections, mixed point and area families, invalid geometry and schema drift fail. A null geometry remains unlocated. Only properties and geometry are projected. Put stable IDs in properties.
- To map GeoJSON points with `get_geojson`, add two *derived* columns to the profile, for example `lat` and `lon`, and declare `"latitude":"lat","longitude":"lon"`. No properties may use these derived names. The parser extracts both ordinates from each Point. Polygon packs retain complete geometry in `query_data` and support spatial predicates in `join_portals`.
- Pass the installed `snapshot_id` as the sole input ID to `profile_portal` or to either side of `join_portals`. The engine verifies the source and index. Operator-declared points and date-only fields take precedence over guessed columns. Unmapped fields use the [portal detection and join rules](portal-joins.md). Use scalar equality on `match_fields` for stable keys. Rows retain the text projection of `query_data`, including empty cells. Calendar dates do not acquire hourly precision.
- Full pack joins allow up to 500,000 rows and four million cells per side. Pack and captured page inputs share a 64 MiB total budget. Existing portal spatial guards apply to joins, with latitude from 40 to 43.5 and longitude in (0, 4]. Other regions can still use table queries, mapped points, time and equality joins. A complete file does not establish publisher coverage.
- To run the optional real-data test, set `CIVIC_COUNTERS_2024` to the verified April package's 2024 Barcelona counter directory CSV and run `go test -count=1 -v ./integration -run TestCounterPackRealStdio`. The test uses a private temporary copy and the [pinned counter pack](../examples/counter-directory.json).

## Other cities and sources

On the full CLI or server, `-pack FILE` selects one operator-supplied JSON pack for discovery and preparation. It replaces the entire built-in acquisition list for that process. Clients cannot select another pack by key. Existing snapshots remain queryable. [The example](../examples/xema-points.json) registers five Barcelona XEMA station rows as an independent table using the [station directory](https://analisi.transparenciacatalunya.cat/d/yqwd-vj5e) (verified 2026-12-23).

```sh
echo '{"source_key":"xema-points"}' |
  bin/civic -store "$store" -pack examples/xema-points.json -online prepare_dataset
echo '{"query":"punts XEMA","language":"ca"}' | bin/civic -store "$store" search_datasets
```

The [two-edition CSV example](../examples/counter-directory.json) uses the Barcelona mobility counter directory. Prepare `counters-2024` and `counters-2025` with that pack. Pass their snapshot IDs and `trim_key_space: true` to `diff_versions`. The built-in key mapping produced the same 55 additions, 12 removals, 507 modified records and 319 unchanged records as the [native comparison](versions.md) on the pinned files. The 2025 edition supplied 881 mapped points.

To import the same XEMA table offline, use `bin/civic -store DIR -pack examples/xema-points.json import_pack -key xema-points -archive PATH/xema-points.json`.

- Use `version: "civic-pack/v1"`, a lowercase `city` slug and an IANA `timezone`. Each of the 1–256 sources requires a unique `key`, `access_date` and public `input` with a file basename, HTTPS URL and lowercase SHA-256. Include a catalogue link where available. No tokens or signed URLs. The pack limit is 2 MiB.
- For a new table supply `publisher`, `dataset_id` of the form `pack:city:dataset`, `profile.title` and an ordered `profile.columns` list. Omit `month` for whole-file tables. Monthly tables require a `date_column` and every row must fall in the declared month. Each row has the declared fields. Use UTF-8 CSV with an exact header or a JSON array of flat objects. Numbers retain their spelling, booleans become strings and null maps to the empty cell. Nested JSON, extra keys, duplicate keys and schema drift fail. The optional CSV `delimiter` can be a comma, semicolon, tab or vertical bar.
- Use `edition_year` for a release label such as the first year of a school year. `required_values` maps column names to exact expected strings, including leading zeroes in municipal codes. The reader accepts ISO dates and Socrata calendar dates with the exact midnight suffix `T00:00:00.000`. No hourly time zone is inferred. Optional mappings include `aliases` in `en`, `es`, `ca` and `ru`, `key_columns` for diffs, `date_column` for ISO calendar dates, and paired WGS84 `latitude` and `longitude` column names. Add `label` for explicit place lookup. Coordinates may both be empty. Mappings are frozen into each snapshot for replay. Tables have a 48 MiB limit.
- Generic tables support search, planning, projection, filters, counts, diffs, bundles and mapped points. A separate `xema_stations` mapping binds a monthly Meteocat query to one to three reviewed station IDs for weather coverage. The `power_point` profile binds a NASA POWER model series to an explicit point and local month. Specialized sensors and new clock conventions need a tested adapter. Barcelona joins retain Europe/Madrid and Barcelona geometry rules.
- Only the operator can enable `-online`. MCP clients supply a source key, never a path or URL. The downloader accepts public HTTPS destinations on port 443, checks redirects on the same host, and enforces a two-minute timeout, an 8 MiB catalogue limit and a 128 MiB source limit. The default server cannot fetch. A custom non-Barcelona pack omits the Barcelona portal tool.

## Verify

Run `go test ./...` for the offline fixtures. `CIVIC_LIVE_NETWORK=1 go test -count=1 -run TestAcquisitionStdio ./integration` opts into a real catalogue query and Bicing download. `CIVIC_PACK_STORE` points to a local store with all reviewed Barcelona releases for `TestBarcelonaPins` and `TestBarcelonaPackStdio`. The pinned checks support an OS network block.
