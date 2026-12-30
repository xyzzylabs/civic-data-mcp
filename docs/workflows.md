# From a question to a verified result

Use [`find_source`](find-source.md) to discover candidates from a question and choose a source when the evidence permits. Use [search and previews](explore.md) to inspect individual editions. A [query plan](planner.md) selects one supported reader and its arguments. The reader checks local data at execution time. The CLI and MCP accept the same JSON for each tool.

## Get an answer

Use `answer_query` with the fields of `plan_query`. The two tools understand the same [topics and constraints](planner.md). The server uses deterministic matching and local templates. It runs no language model and sends no questions to a network service.

For a localized summary, set `answer_language` to `en`, `es`, `ca` or `ru`. The separate `language` field controls which source aliases the planner matches. This request uses Spanish matching and asks for a Catalan response. The planner needs an installed edition for the city to recognize its local aliases.

```json
{"question":"centros educativos en Sabadell","year":"2026","language":"es","answer_language":"ca"}
```

With the selected edition installed, the summary reports matching rows and the Markdown table shows the page size. Without the edition, check the suggested next steps and `plan.issues` for the precise reason and any available choices.

- Explicit `answer_language` flags synthetic sources in the plan and adds reader-specific qualifications where applicable. A blocked request gets up to three distinct suggestions based on recognized issue codes. Original plan details, warnings, source labels, errors and reader records keep their original language.
- Omit `answer_language` for the original English presentation. Changing only this setting leaves the plan ID, result digest and evidence ID unchanged for the same local inputs. Pass it only to `answer_query`. Leave it out of `plan_query` and the request inside `execute_plan`.

A completed response includes the underlying tool name, first result page, digest, an evidence ID when available, and both plain text and Markdown. Inspect `plan.sources` for dataset and snapshot IDs. Public editions also carry the input URL, access date and SHA-256 when recorded. `warnings` includes assumptions from the plan and interpretation rules from the reader. A shared reporting hour alone says nothing about the values measured or the completeness of sensor coverage.

For `status: "blocked"`, inspect `plan.issues` and any suggested choices. No reader ran. Add a missing period, location or edition to the request, or ask the operator to install the appropriate data or enable a reader. A read error, such as a file failing its digest check, remains an error.

## Review before execution

Set `store` to an existing installation. The [Vic request](../examples/vic-join.json) uses the Vic municipal releases described in the [Catalonia guide](catalonia.md). Run from the repository root with Bash and jq.

```bash
request=examples/vic-join.json
plan=$(bin/civic -store "$store" plan_query < "$request")
jq '{status,tool,sources,assumptions,issues,plan_id}' <<<"$plan"
```

Check the proposed reader, geography, time grain and dependency editions. After review, submit the original request and the returned ID.

```bash
id=$(jq -er '.plan_id' <<<"$plan") &&
  jq -n --arg id "$id" --slurpfile request "$request" \
    '{request:$request[0],plan_id:$id}' |
  bin/civic -store "$store" execute_plan
```

Only ready plans have a `plan_id`. It hashes the typed request and the plan before adding the ID. The host reruns the planner and requires the same digest. A changed plan or a new blocker returns `plan_changed`. The ID is a consistency check. It conveys no permissions and stores no state. The original request and ID together must fit the 4 KiB input limit.

The full distribution respects the chosen profile. The universal host adds `answer_query` and `execute_plan` when an enabled planner publishes the ID field. Execution can call only the planner's same-store readers. The supported targets are `query_data`, `join_sources`, `get_geojson`, `get_weather_coverage`, `read_traffic`, `read_mobility_flows` and `read_mobility_gauges`. For [statistics](analytics.md) and saved portal pages, call their dedicated tools.

## Export rows locally

Use `export_result` on either CLI with offline mode and a new file path. The command invokes an enabled reader directly and verifies inputs just as an ordinary tool call does. The MCP client has no file-writing tool. Keep private exports outside the checkout.

```bash
jq -e '.arguments' <<<"$plan" |
  bin/civic -store "$store" export_result -tool join_sources \
    -format csv -max-pages 10 -out "$store/vic-join.csv"
```

The receipt reports the number of rows and pages, the output SHA-256, hash of the submitted request bytes and a hash per reader response. Save the original query and reader response separately for provenance and analytical context. Export extracts the rows, groups, stations, intervals or features, depending on the reader. Summary statistics outside those records stay in the response.

- The default is one page. Set `-max-pages` between 1 and 100. Check `more` and continue with `next_request` when present. For `answer_query` and `execute_plan` only the nested first page is exported. To continue, use the direct reader with arguments from the plan. Some tools rescan all inputs per page.
- Readers cover local discovery results, native tables, measurements, mobility, Idescat, portal joins, [table analyses](analytics.md), [API metadata](sourcedir.md), [source history](source-history.md), [indicators](indicators.md), [factor results](factors.md) and [timetables](transportnet.md). Use GeoJSON for isochrones and destination maps. The universal host also exports `read_table`. Unsupported operations and empty results fail without creating the destination.
- [Source selection](source-selection.md) exports one row per candidate with the target period, decision, reasons, warnings and result digest. A missing `selected_source_id` means that no candidate was selected. Keep the JSON response for the full request and pairwise evidence.
- CSV uses quoted cells as needed. Empty strings and nulls both appear blank. Import untrusted publisher cells as text in spreadsheets to avoid evaluating formulas.
- Parquet uses nullable columns. It preserves strings such as district codes. Compatible numbers use INT64 or DOUBLE. Mixed types use text. Nested values such as pivot cells are encoded as JSON text in both tabular formats.
- GeoJSON preserves `get_geojson` features. For point data from other readers set `-lat-field` and `-lon-field` to top-level WGS84 fields. Missing, invalid and out-of-range coordinates stop the export. Verify the source CRS before choosing these fields.
- The total input budget is 32 MiB of reader responses and 50,000 rows. Tables accept up to 256 columns and one million cells. A successful export creates a new file using a hard link in the destination directory. Existing files are never replaced. For full CSV conversion use [`export_parquet`](scaling.md#read-and-write-parquet).
