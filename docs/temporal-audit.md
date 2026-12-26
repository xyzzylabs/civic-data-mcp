# Audit snapshot coverage offline

Use `civic-temporal-audit` when a row has a snapshot time and a separate device time. Supply the roster explicitly. Run once per fixed roster and window. The command only reads a local roster file and standard input. It never opens a Civic store or downloads data.

## Replay the synthetic test

From the repository root with Go 1.25 or later installed, run the following in a shell with pipeline error checking.

```sh
set -o pipefail
data=cmd/civic-temporal-audit/testdata
GOPROXY=off GOTOOLCHAIN=local go run ./cmd/civic-temporal-audit \
  -roster "$data/roster.txt" -start 10000 -end 12700 \
  -bin-seconds 900 -max-age-seconds 900 < "$data/rows.txt" |
  cmp - "$data/expected.json"
```

A silent exit with status 0 confirms an exact match. The [expected JSON](../cmd/civic-temporal-audit/testdata/expected.json) includes a fully absent final bin. Omit the pipe to inspect the output. The same command is built by `scripts/build_local.sh` as a standalone operator CLI. It adds no MCP tools or server file access.

## Prepare the inputs

Both inputs are comma-separated CSV with exact headers. The [roster](../cmd/civic-temporal-audit/testdata/roster.txt) has one `id` column. Use unique, nonempty UTF-8 strings up to 256 bytes without surrounding whitespace. Matching is exact, so `01` and `1` are different IDs.

The [rows](../cmd/civic-temporal-audit/testdata/rows.txt) header is `id,snapshot_unix,device_unix,in_service`. Times are unsigned decimal Unix seconds through year 9999. Convert local clocks and source-specific missing values before running.

- A missing or malformed snapshot fails the audit. It cannot safely establish absence in any bin.
- An empty or zero device time denotes a missing clock. Other malformed device times count as invalid. A device time after its snapshot counts as future.
- The service field accepts `true` or `1` for an explicit flag, `false` or `0` for a negative flag and an empty field for unknown. Only an explicit positive flag qualifies. Other tokens fail the audit.

All flags are required. The window is `[start, end)`. Bins begin at `start`, include their left edge and exclude their right edge. The final bin ends at `end` even when shorter. Use a positive bin width and a nonnegative age threshold. A header-only rows file is valid. An empty roster is rejected. Limits are 100,000 IDs, 100,000 bins and 16 million ID-bin pairs.

## Read the counts

Within each bin, count every roster ID once. Assign rows by snapshot time, even when the device timestamp belongs to an earlier bin. Never carry evidence forward.

| Field | Rule for one ID in one bin |
| --- | --- |
| `no_row` | No matching snapshot |
| `recent` | Any valid device time with `0 ≤ snapshot − device ≤ max_age_seconds` |
| `stale_only` | Every row has a valid age above the cutoff and at least one row exists |
| `uncertain` | At least one row exists and neither age rule applies |
| `recent_in_service` | Subset of `recent` with a positive flag on a qualifying row |

`listed = recent + stale_only + uncertain` and `roster_size = no_row + listed`. The four counts in `uncertain_by_reason` partition uncertain IDs. `mixed` includes a stale row alongside a missing, invalid or future clock, or several kinds of clock problem. Any recent row takes precedence. Service flags from other rows never transfer.

`rows_read` counts input records. `outside_window` is counted first, then `outside_roster` for in-window records. Reordering or duplicating records preserves the bin counts. The two SHA-256 values bind the original CSV bytes, including headers and line endings. A changed input can therefore produce the same counts with a different digest.

This audit describes evidence in the supplied rows. The caller chooses the roster, clock conventions, thresholds and interpretation. Neither a flag nor a missing row establishes service availability, trips or an outage.

See the [offline consumer example](../examples/audit-consumer/README.md) to verify clock and coverage reports from the same observations and distinguish interior gaps from absence at a window edge.
