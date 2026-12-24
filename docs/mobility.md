# Barcelona mobility inputs · April 2024

Checked on 2026-12-24 with Civic Data MCP 0.26.0. These optional readers use separate subdirectories of an operator-selected store. None requires a live service, collector or Research Edition data.

| Tool | What is ready | Limits |
|---|---|---|
| [`read_mobility_flows`](mitms-flows.md) | [Basado en datos abiertos MITMA](https://movilidad-opendata.mitma.es/). A verified 4 MiB gzip prefix for 1 April. Ten Barcelona districts, 23,209 internal strata and 2,322 district-pair hours with some data. | Partial even where populated. No inference for the 78 empty cells. No arrival time, known timezone or point-level position. District files listed for 29 days, quality files for 27. |
| [`read_traffic`](barcelona-traffic.md) | Full April archives from Open Data BCN. 930,169 ordinal TRAMS states, 23,951 closures and 137,174 usable ITINERARIS travel times. | Both have current reports in 581 of 720 hours assuming Europe/Madrid. TRAMS code interpretation is provisional. Five IDs lack reference lines. No verified itinerary-to-segment crosswalk. Forecasts excluded. |
| [`read_mobility_gauges`](barcelona-gauges.md) | Open Data BCN inventory and profiles. 838 gauge IDs at 821 positions. Of 4,190 April day-type cells, 3,700 have numeric indicators. | Infrastructure context only. Profiles lack date and hour. Keep the 490 unavailable entries separate from zero. |

The linked guides include source URLs, dates, terms checked, hashes, examples and import commands. [Ministry pins](../examples/flows/inputs.json) were captured on 2026-12-24. [Traffic pins](../examples/traffic/pins.json) and [gauge pins](../examples/gauges/inputs.json) reference municipal files captured on 2026-12-18 and checked offline. Code is MIT licensed. Source terms remain separate.

## Read the prepared store

Set `STORE` to the parent of `flows`, `traffic` and `gauges`. No data downloads occur in these commands.

```sh
bin/civic -store "$STORE" read_mobility_flows < examples/flows/pair.json
bin/civic -store "$STORE" read_traffic < examples/traffic/trams.json
bin/civic -store "$STORE" read_traffic < examples/traffic/segment.json
bin/civic -store "$STORE" read_traffic < examples/traffic/itineraris.json
bin/civic -store "$STORE" read_mobility_gauges < examples/gauges/april-2024.json
bin/civic -store "$STORE" read_mobility_gauges < examples/gauges/circle.json
```

Start `bin/civic-data-mcp -store "$STORE"` for MCP stdio. Use the same tool names and JSON. Each result includes its own `evidence` with pinned inputs and result hashes. Replay the original requests directly. The generic `get_evidence` and `export_replay` protocols do not handle these receipts.

## Verify the pinned sample

After importing the three groups into one private store, the following commands rebuild the inputs in a temporary directory, independently compare the 2,400 flow cells using decimal arithmetic and run CLI and MCP checks. The first verification needs Python 3.10+ and the five Go binaries. It prints SHA-256 of the entire CLI output including the trailing newline. The Go tests also check the individual receipt hashes.

```sh
go build -trimpath -o bin/ ./cmd/civic ./cmd/civic-data-mcp ./cmd/civic-flows ./cmd/civic-traffic ./cmd/civic-gauges
python3 scripts/check_mobility.py "$STORE"
CIVIC_BIN="$PWD/bin" CIVIC_MOBILITY_STORE="$STORE" CIVIC_TRAFFIC_STORE="$STORE" \
  go test -count=1 -race ./internal/flows ./internal/traffic ./internal/gauges ./integration
```

The next data check is a complete, separately approved district file with its quality sidecar. The 1 April object alone is 188,391,631 compressed bytes. Verify all strata before using cell totals. Resolve the publisher clock, road legend and historical geometry before assuming exact space-time correspondence.
