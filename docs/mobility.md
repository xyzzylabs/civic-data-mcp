# Barcelona mobility inputs · April 2024

The figures below come from the 2026-12-24 check with Civic Data MCP 0.27.0. Version 0.28.0 adds evidence lookup and portable replay to these readers. These optional readers use separate subdirectories of an operator-selected store. None requires a live service, collector or Research Edition data.

| Tool | What is ready | Limits |
|---|---|---|
| [`read_mobility_flows`](mitms-flows.md) | [Basado en datos abiertos MITMA](https://movilidad-opendata.mitma.es/). Full 1 April archive verified. Ten Barcelona districts, 223,136 internal strata and 2,398 reported district-pair hours. | Two unreported cells. Departure hour only. Timezone unspecified. The previous prefix remains an incomplete test fixture. |
| [`read_traffic`](barcelona-traffic.md) | Full April archives from Open Data BCN. 930,169 ordinal TRAMS states, 23,951 closures and 137,174 usable ITINERARIS travel times. | Both have current reports in 581 of 720 hours assuming Europe/Madrid. TRAMS code interpretation is provisional. Five IDs lack reference lines. No verified itinerary-to-segment crosswalk. Forecasts excluded. |
| [`read_mobility_gauges`](barcelona-gauges.md) | Open Data BCN inventory and profiles. 838 gauge IDs at 821 positions. Of 4,190 April day-type cells, 3,700 have numeric indicators. | Infrastructure context only. Profiles lack date and hour. Keep the 490 unavailable entries separate from zero. |

The linked guides include source URLs, dates, terms checked, hashes, examples and import commands. [Complete ministry pins](../examples/flows/full-inputs.json) and [prefix pins](../examples/flows/inputs.json) were captured on 2026-12-24. [Traffic pins](../examples/traffic/pins.json) and [gauge pins](../examples/gauges/inputs.json) reference municipal files captured on 2026-12-18 and checked offline. Code is MIT licensed. Source terms remain separate.

## Read the prepared store

Run `doctor` with `{"month":"2024-04"}` to inspect installed releases and dependencies. Include `"road_clock":"Europe/Madrid"` only if you accept that clock assumption for unzoned road timestamps.

For the verified complete day, use the separate [full-day store and examples](mitms-flows.md#full-day-replay). The commands here keep the original three-source development store and its 4 MiB prefix reproducible. Set `STORE` to the parent of `flows`, `traffic` and `gauges`. No data downloads occur in these commands.

```sh
bin/civic -store "$STORE" read_mobility_flows < examples/flows/pair.json
bin/civic -store "$STORE" read_traffic < examples/traffic/trams.json
bin/civic -store "$STORE" read_traffic < examples/traffic/segment.json
bin/civic -store "$STORE" read_traffic < examples/traffic/itineraris.json
bin/civic -store "$STORE" read_mobility_gauges < examples/gauges/april-2024.json
bin/civic -store "$STORE" read_mobility_gauges < examples/gauges/circle.json
```

## Look up evidence and replay offline

Start `bin/civic-data-mcp -store "$STORE"` for MCP stdio. The three readers use the same arguments on CLI and MCP. Every answer retains its native `evidence` and adds an `evidence_id`. Send that ID to `get_evidence` in a fresh session to recheck the inputs and reconstruct the page. A different page, edition or selector gives a different ID. Keep IDs private because they contain an encoded request.

```sh
set -eo pipefail
bin/civic -store "$STORE" read_traffic < examples/traffic/segment.json |
  jq -e '{evidence_id}' | bin/civic -store "$STORE" get_evidence |
  jq '{result_sha256,snapshot_id,traffic:.traffic.summary}'
```

The receipt embeds the reader answer under `mobility_flows`, `traffic` or `mobility_gauges`. For these receipts the source details are inside that answer's `evidence`. The top-level `snapshot_id` identifies the flow index, monthly road data or gauge inventory. `result_sha256` hashes the complete native Go output before the service adds `evidence_id`. Native page hashes retain their original definitions.

Transfer a query with [`export_replay` and `import_replay`](replay.md#mobility-replay). The older `export_evidence` archive format is limited to root-level snapshots.

## Verify the pinned sample

After importing the three groups into one private store, the following commands rebuild the inputs in a temporary directory, independently compare the 2,400 flow cells using decimal arithmetic and run CLI and MCP checks. The first verification needs Python 3.10+ and the five Go binaries. The Python verifier compares each original and rebuilt CLI response byte for byte and prints its SHA-256, including the trailing newline. These full response digests change with the addition of `evidence_id`. The [Go parity test](../integration/mobility_test.go) checks the original seven native receipt pins in `evidence.output_sha256` for traffic and flows and `evidence.page_sha256` for gauges.

```sh
go build -trimpath -o bin/ ./cmd/civic ./cmd/civic-data-mcp ./cmd/civic-flows ./cmd/civic-traffic ./cmd/civic-gauges
python3 scripts/check_mobility.py "$STORE"
CIVIC_BIN="$PWD/bin" CIVIC_MOBILITY_STORE="$STORE" CIVIC_TRAFFIC_STORE="$STORE" \
  go test -count=1 -race ./internal/adapters/spain/flows ./internal/adapters/barcelona/traffic ./internal/adapters/barcelona/gauges ./integration
```

For April expansion, 26 more district archives have corresponding quality files in the ministry listings. The [release review](mitms-flows.md#which-april-files-exist) explains missing dates and storage. Resolve the publisher clock, road legend and historical geometry before assuming exact space-time correspondence.
