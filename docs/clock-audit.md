# Check paired UTC and local timestamps offline

Use `civic-clock-audit` to check timestamp pairs supplied by a publisher. The command also checks the spacing of recorded UTC snapshots and the delay between a snapshot and a device report. It reads a single CSV stream from standard input. It never opens a store, requests a URL or exposes a file reader over MCP.

Use [`civic-temporal-audit`](temporal-audit.md) for a different question about presence and age on an explicit roster in half-open bins. That command retains its own input contract and exact `civic-temporal-audit/v1` output.

## Replay the examples

Run from the repository root with Go 1.25 or later. This command uses only the standard library.

```bash
data=cmd/civic-clock-audit/testdata
GOTOOLCHAIN=local GOPROXY=off go run ./cmd/civic-clock-audit \
  -zone Europe/Madrid -cadence-seconds 3600 -max-delay-seconds 30 \
  < "$data/positive.txt"
```

The [positive input](../cmd/civic-clock-audit/testdata/positive.txt) crosses both 2024 clock changes. The spring clock jumps from 01:00 to 03:00 in one elapsed hour. The two autumn snapshots labelled 02:00 resolve to distinct UTC instants. [All four pairs match](../cmd/civic-clock-audit/testdata/positive.json), including both repeated labels. There are no gaps or duplicate records.

With [`negative.txt`](../cmd/civic-clock-audit/testdata/negative.txt), [the report](../cmd/civic-clock-audit/testdata/negative.json) counts two matches, two mismatches and five uncheckable pairs. The first two records repeat a nonexistent local label. The third conflicts with that same UTC key. One three-hour interval contains two missing hourly slots. A separate irregular interval adds no inferred slots. These examples use synthetic data and exercise the limits of the rules.

For an exact replay of both examples and the original roster example, pass the output directory from `scripts/build_local.sh` to `bash scripts/check_clock_audits.sh bin/0.57.0`. A silent exit with status 0 means all three JSON files matched byte for byte.

## Input contract

Supply all three flags. `-zone` accepts `UTC` or an installed IANA area/location such as `Australia/Lord_Howe`, without consulting the machine's default zone. Go uses the available local zone database with embedded tzdata as a fallback. For reproducible historical work keep the Go toolchain and time-zone database fixed. `-cadence-seconds` must be positive. `-max-delay-seconds` must be nonnegative. Values in the examples are testing parameters.

The exact header is `id,snapshot_utc,snapshot_local,device_utc,value`. Supply fields on a single line, using standard CSV quoting for commas. Use UTF-8, LF or CRLF and no byte order mark. Blank lines and embedded newlines are rejected.

| Field | Meaning |
| --- | --- |
| `id` | Nonempty, case-sensitive series ID up to 128 bytes, without surrounding whitespace. Leading zeroes matter. |
| `snapshot_utc` | Explicit UTC instant, `YYYY-MM-DDTHH:MM:SSZ`. |
| `snapshot_local` | Civil label of the same snapshot, `YYYY-MM-DDTHH:MM:SS`, without an offset. |
| `device_utc` | Device observation in the same UTC format. Leave the field empty if unavailable. |
| `value` | Opaque comparison field. Leave it empty to compare only the clocks. |

Use whole seconds in years 0001 through 9999. Empty timestamps count as missing. Invalid dates, numeric offsets, leap-second labels and fractional seconds count as invalid. The command never guesses a UTC instant from a local label.

Limits are 16 MiB including the header, 100,000 data records and 4,096 bytes per line before its line ending. A header alone is valid. Invalid configuration, malformed CSV, invalid IDs, read errors and exceeded limits fail with a nonzero exit and no report. Clock findings are successful diagnostics and return exit 0.

## Read `civic-clock-audit/v1`

`input_sha256` covers the exact input bytes. `config` records the supplied rules. `example_records` gives up to three one-based data record numbers per finding. Record 1 follows the header. Reports omit IDs, values and raw timestamps. Keep them private.

**Pairs.** `matched + mismatched + uncheckable = rows`. Each row is checked independently. A valid UTC instant must render as the supplied civil label in the named zone. A repeated label counts in `ambiguous_local` even when UTC resolves it. `ambiguous_matched` counts successful resolutions. Nonexistent labels, missing timestamps and invalid timestamps make a pair uncheckable. The reason counts can overlap.

**Device.** Each row falls into one of `missing`, `invalid`, `uncheckable`, `future`, `within_limit` or `delayed`. A valid device time needs a valid snapshot UTC to measure delay. Use snapshot UTC minus device UTC in seconds, independently of local-label quality. Zero and the exact limit are within range. A negative delay counts as future. `max_observed_delay_seconds` is null when there is no nonnegative delay.

**Timeline.** Every valid snapshot UTC contributes a key `(id, UTC)`, including conflicting keys and rows with unreliable local labels. Within a key, a variant is the exact decoded triple of local label, device time and value. Each repeat of a variant adds one duplicate row. Two or more variants add one conflict key. Both can occur at the same key. No variant is selected as correct.

Sort distinct UTC instants separately per ID. An interval of `n` exact cadence steps, with `n > 1`, contributes one gap and `n − 1` missing slots. Nonintegral steps count as irregular, without rounding. The example for an interval is the first record at its later endpoint. No leading or trailing slots are inferred. Sorting or repeating rows can change the input digest, example positions and row counts. Distinct UTC keys determine spacing.

These checks describe the supplied records only. They cannot establish why data is missing or whether a device or service was operating.

See the [offline consumer example](../examples/audit-consumer/README.md) to verify clock and coverage reports from the same observations and distinguish interior gaps from absence at a window edge.
