# Measurement client rehearsal

`civic-rehearse` is a deterministic reader for a bounded [measurement window](research-window.md). It exercises a complete transfer with no model, scores, labels or calendar. Its receipt describes exactly what arrived through the selected transport. It makes no claim about the accuracy of the original measurements.

## Run as the operator

Use `scripts/research_trial.py` for the operator workflow. For an individual check, put the three compiled executables together in the same private directory. Use a fresh release from `civic-isolate`. Retain the expected digest independently and verify the private receipt before taking the digest from it.

```sh
GOFLAGS=-buildvcs=false CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/ ./cmd/civic-window ./cmd/civic-rehearse ./cmd/civic-pair
bin/civic-pair check
pin=$(jq -er .view_sha256 "$run/receipt.json")
bin/civic-pair "$run/view" "$pin"
```

The first command after the build checks the local sandbox profiles. The second invocation of `civic-pair` performs the check again, launches the reader and client separately and compares their two transfer receipts. A mismatch or failed process stops the run. The two-year P1 test view exceeds the rehearsal budget. The operator must explicitly select an allowed slice. No automatic truncation occurs.

## Wire contract

The operator starts a fresh client process with exactly one argument, `mcp` or `direct`. Both modes use preconnected pipes. File descriptor 0 receives replies, 1 sends requests and 3 returns a single compact JSON line after success. No file path, mode switch, credentials or application search tools are passed to this client. Failures produce no partial receipt and a generic diagnostic. The client timeout is five minutes.

- **MCP** uses the Go SDK's duplex IO transport with no client roots, sampling or elicitation. The handshake must identify the measurement reader. Exactly two read-only tools must be listed, with no pending page, resources, prompts or server instructions. A successful response must contain one text result whose parsed JSON equals the structured output.
- **Direct** sends one newline-delimited object with `tool` and `arguments` per request. It expects one newline-delimited output object with no JSON-RPC envelope. Both paths use the reader's fixed v1 compact JSON serialization for measurement pages. Omitted, duplicate or unrecognized fields fail the typed round trip.

Each traversal lists all areas, then requests every elapsed hour for each area in the listed order. Both tools use pages of 96 at most. The client checks every continuation, unique opaque identifiers, relative geometry, hourly continuity including the Sunday skip or repeat, clock identity across cells, count relationships, nullable values and the flag vocabulary. The limits are 4,000 cells, 18,000 hours and 2,000,000 cell-hours per run. A page is limited to 256 KiB and an MCP line to 1 MiB. Date-free clock checks cannot establish whether a clock transition occurred on the correct calendar date. The trusted operator verifies the UTC mapping separately.

## Receipt

The `civic-rehearsal/v1` document has identical semantics in both modes.

| Fields | Interpretation |
|---|---|
| `areas`, `hours`, `rows` | Complete rectangle size including all empty rows. |
| `empty` | Cell-hours with zero reporting instruments in both channels. |
| `noise_usable`, `bikes_usable`, `both_usable` | Cell-hours with a usable feature for the indicated channel or both in the same row. Valid numerical zeroes count. |
| `noise_masked`, `bikes_masked` | Cell-hours where the eligible denominator is unknown. A usable observation may still be present. |
| `first_area_id`, `last_area_id`, `first_hour_id`, `last_hour_id` | Opaque endpoints for private reconciliation. |
| `measurements_sha256` | SHA-256 over each typed `window.Cell` followed immediately by all its typed `window.Row` values, in order. Each object is encoded once with Go's default `json.Encoder.Encode`, including its final newline. |

The measurement digest includes the run-specific opaque keys. Compare transports on the same release. A new key changes the digest. Runtime, transport metadata and page boundaries are outside the digest. The receipt alone cannot establish client confinement, authenticity or blindness. Probe the actual executable environment and retain privileged mappings separately. A different client requires its own isolation tests.

Run the synthetic suite with `go test -race -count=1 ./cmd/civic-rehearse`. It includes two-page area and time scans, a repeated local hour, a skipped hour, nulls, real zeroes, malformed replies, divergent structured results, forbidden capability surfaces and request cancellation.
